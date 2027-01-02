package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nitrous/api/internal/platform/totp"
)

const (
	tokenFalso = "token-falso-de-teste"
	conversa   = "conversa-do-ensaio"
)

type banca struct {
	t        *testing.T
	fila     *FilaFalsa
	t3       *T3Falso
	ponte    *Ponte
	registro *bytes.Buffer
	segredo  string
	agora    time.Time
	urlFila  string
	urlT3    string
}

func montar(t *testing.T) *banca {
	t.Helper()
	b := &banca{t: t, fila: NovaFilaFalsa(), t3: NovoT3Falso(tokenFalso), registro: &bytes.Buffer{},
		agora: time.Date(2027, 1, 2, 12, 0, 10, 0, time.UTC)}
	fs := httptest.NewServer(b.fila.Handler())
	t.Cleanup(fs.Close)
	ts := httptest.NewServer(b.t3.Handler())
	t.Cleanup(ts.Close)
	b.urlFila, b.urlT3 = fs.URL, ts.URL
	cofre := Cofre{Pasta: filepath.Join(t.TempDir(), "ponte")}
	segredo, err := cofre.Cadastrar(false)
	if err != nil {
		t.Fatal(err)
	}
	b.segredo = segredo
	cliente, err := NovaFila(b.urlFila)
	if err != nil {
		t.Fatal(err)
	}
	b.ponte = &Ponte{Fila: cliente, Cofre: cofre, Conectar: ConectarConversa(b.urlT3, tokenFalso, conversa),
		Registro: b.registro, Agora: func() time.Time { return b.agora }, Espera: 0, Intervalo: time.Millisecond}
	return b
}

// codigo é o código do autenticador no instante dado.
func (b *banca) codigo(em time.Time) string {
	b.t.Helper()
	c, err := totp.Codigo(b.segredo, totp.PassoDe(em))
	if err != nil {
		b.t.Fatal(err)
	}
	return c
}

func (b *banca) errado(em time.Time) string {
	for _, c := range []string{"000000", "111111", "222222", "333333", "444444"} {
		if _, ok := totp.Conferir(b.segredo, c, em); !ok {
			return c
		}
	}
	return "555555"
}

func (b *banca) ordem(id string, em time.Time) Ordem {
	o := Ordem{ID: id, Texto: "texto secreto da ordem " + id, Codigo: b.codigo(em), CriadaEm: em}
	b.fila.Incluir(o)
	return o
}

func (b *banca) rodar() {
	b.t.Helper()
	if err := b.ponte.Rodar(context.Background()); err != nil {
		b.t.Fatal(err)
	}
}

func (b *banca) ultima(id string) Situacao {
	s := b.fila.Situacoes(id)
	if len(s) == 0 {
		return Situacao{}
	}
	return s[len(s)-1]
}

func (b *banca) envios() (n int) {
	b.t3.Ajustar(func(f *T3Falso) { n = f.Envios })
	return n
}

func TestCodigoCertoEntregaEDevolveResposta(t *testing.T) {
	b := montar(t)
	b.ordem("a1", b.agora)
	b.rodar()
	s := b.fila.Situacoes("a1")
	if len(s) != 2 || s[0].Estado != SituacaoEntregue || s[1].Estado != SituacaoRespondida || s[1].Texto != "resposta de exemplo de run:1" {
		t.Fatalf("situações = %+v", s)
	}
	itens := b.t3.Itens(conversa)
	if len(itens) != 2 || !strings.HasPrefix(itens[0].Text, "[ponte:a1] ") || !strings.Contains(itens[0].Text, "texto secreto da ordem a1") {
		t.Fatalf("itens = %+v", itens)
	}
}

func TestOrdemRecusadaNaoChegaAoT3(t *testing.T) {
	casos := map[string]struct {
		mudar  func(b *banca, o *Ordem)
		estado string
		erros  int
	}{
		"código errado":           {func(b *banca, o *Ordem) { o.Codigo = b.errado(o.CriadaEm) }, SituacaoRecusada, 1},
		"código de outro horário": {func(b *banca, o *Ordem) { o.Codigo = b.codigo(o.CriadaEm.Add(-time.Hour)) }, SituacaoRecusada, 1},
		"mais de 12 horas": {func(b *banca, o *Ordem) {
			o.CriadaEm = b.agora.Add(-12*time.Hour - time.Second)
			o.Codigo = b.codigo(o.CriadaEm)
		}, SituacaoExpirada, 0},
		"criada no futuro": {func(b *banca, o *Ordem) {
			o.CriadaEm = b.agora.Add(5 * time.Minute)
			o.Codigo = b.codigo(o.CriadaEm)
		}, SituacaoRecusada, 0},
		"sem data":          {func(_ *banca, o *Ordem) { o.CriadaEm = time.Time{} }, SituacaoRecusada, 0},
		"texto grande":      {func(_ *banca, o *Ordem) { o.Texto = strings.Repeat("á", 2001) }, SituacaoRecusada, 0},
		"texto vazio":       {func(_ *banca, o *Ordem) { o.Texto = "  " }, SituacaoRecusada, 0},
		"direção invertida": {func(_ *banca, o *Ordem) { o.Texto = "abc\u202edef" }, SituacaoRecusada, 0},
		"com anexo":         {func(_ *banca, o *Ordem) { o.Anexos = []byte(`[{"nome":"x"}]`) }, SituacaoRecusada, 0},
	}
	for nome, c := range casos {
		t.Run(nome, func(t *testing.T) {
			b := montar(t)
			o := Ordem{ID: "x1", Texto: "texto", Codigo: b.codigo(b.agora), CriadaEm: b.agora}
			c.mudar(b, &o)
			b.fila.Incluir(o)
			b.rodar()
			b.rodar() // a segunda passagem não conta o erro outra vez
			if got := b.ultima("x1").Estado; got != c.estado {
				t.Fatalf("estado = %q, quero %q", got, c.estado)
			}
			e, err := b.ponte.Cofre.Carregar()
			if err != nil {
				t.Fatal(err)
			}
			if b.envios() != 0 || e.Erros != c.erros {
				t.Fatalf("envios = %d, erros = %d", b.envios(), e.Erros)
			}
		})
	}
}

func TestTextoNoLimiteComQuebraDeLinhaPassa(t *testing.T) {
	b := montar(t)
	b.fila.Incluir(Ordem{ID: "l1", Texto: strings.Repeat("á", 1999) + "\n", Codigo: b.codigo(b.agora), CriadaEm: b.agora})
	b.rodar()
	if b.ultima("l1").Estado != SituacaoRespondida {
		t.Fatalf("%+v", b.ultima("l1"))
	}
}

func TestCodigoValeUmaVezEPassoSempreCresce(t *testing.T) {
	b := montar(t)
	b.ordem("a1", b.agora)
	b.ordem("a2", b.agora)                   // mesmo código
	b.ordem("a3", b.agora.Add(-time.Minute)) // código mais antigo que o já usado
	b.rodar()
	// a mais antiga (a3) entra primeiro; depois a1 com passo maior; a2 repete o de a1
	if b.ultima("a3").Estado != SituacaoRespondida || b.ultima("a1").Estado != SituacaoRespondida || b.ultima("a2").Estado != SituacaoRecusada {
		t.Fatalf("a1=%+v a2=%+v a3=%+v", b.ultima("a1"), b.ultima("a2"), b.ultima("a3"))
	}
	b.ordem("a4", b.agora.Add(-time.Minute))
	b.rodar()
	if b.ultima("a4").Estado != SituacaoRecusada || b.envios() != 2 {
		t.Fatalf("a4=%+v envios=%d", b.ultima("a4"), b.envios())
	}
}

func TestCincoErrosBloqueiamAteDesbloquearNoComputador(t *testing.T) {
	b := montar(t)
	for _, id := range []string{"e1", "e2", "e3", "e4", "e5"} {
		b.fila.Incluir(Ordem{ID: id, Texto: "t", Codigo: b.errado(b.agora), CriadaEm: b.agora})
	}
	b.rodar()
	b.ordem("certa", b.agora)
	b.rodar()
	if b.ultima("certa").Estado != SituacaoRecusada || b.envios() != 0 {
		t.Fatalf("bloqueada entregou: %+v", b.ultima("certa"))
	}
	if err := executar(context.Background(), []string{"desbloquear", "--pasta", b.ponte.Cofre.Pasta}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	b.agora = b.agora.Add(time.Minute)
	b.ordem("depois", b.agora)
	b.rodar()
	if b.ultima("depois").Estado != SituacaoRespondida || b.ultima("certa").Estado != SituacaoRecusada {
		t.Fatalf("depois=%+v certa=%+v", b.ultima("depois"), b.ultima("certa"))
	}
}

func TestOrdemRepetidaNaoEEntregueDeNovo(t *testing.T) {
	b := montar(t)
	o := b.ordem("r1", b.agora)
	b.rodar()
	// o servidor devolve o mesmo id de novo, com outro código e outro texto
	b.agora = b.agora.Add(time.Minute)
	nova := NovaFilaFalsa()
	o.Texto, o.Codigo, o.CriadaEm = "outro texto", b.codigo(b.agora), b.agora
	nova.Incluir(o)
	s := httptest.NewServer(nova.Handler())
	defer s.Close()
	cliente, err := NovaFila(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	b.ponte.Fila = cliente
	b.rodar()
	if b.envios() != 1 {
		t.Fatalf("envios = %d", b.envios())
	}
}

func TestConversaImpostaPelaFilaEIgnorada(t *testing.T) {
	b := montar(t)
	o := Ordem{ID: "c1", Texto: "t", Codigo: b.codigo(b.agora), CriadaEm: b.agora}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"ordens":[{"id":"c1","texto":"t","codigo":"`+o.Codigo+`","criada_em":"`+
				o.CriadaEm.Format(time.RFC3339)+`","conversa":"orquestrador","threadId":"orquestrador","mode":"restart"}]}`)
		}
	}))
	defer s.Close()
	cliente, err := NovaFila(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	b.ponte.Fila = cliente
	b.rodar()
	if len(b.t3.Itens("orquestrador")) != 0 || len(b.t3.Itens(conversa)) != 2 {
		t.Fatal("a fila escolheu a conversa")
	}
}

func TestT3ForaDoArDeixaPendente(t *testing.T) {
	b := montar(t)
	certo := b.ponte.Conectar
	b.ponte.Conectar = ConectarConversa("http://127.0.0.1:1/mcp", tokenFalso, conversa)
	b.ordem("p1", b.agora)
	b.rodar()
	if len(b.fila.Situacoes("p1")) != 0 {
		t.Fatalf("%+v", b.fila.Situacoes("p1"))
	}
	e, err := b.ponte.Cofre.Carregar()
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Ordens) != 0 || e.UltimoPasso != 0 {
		t.Fatalf("a ordem pendente consumiu o código: %+v", e)
	}
	b.ponte.Conectar = ConectarConversa(b.urlT3, "token-errado", conversa)
	b.rodar()
	b.ponte.Conectar = certo
	b.rodar()
	if b.ultima("p1").Estado != SituacaoRespondida || b.envios() != 1 {
		t.Fatalf("%+v envios=%d", b.ultima("p1"), b.envios())
	}
}

func TestQuedaDepoisDeEntregarNaoDuplica(t *testing.T) {
	b := montar(t)
	b.t3.Ajustar(func(f *T3Falso) { f.CaiDepos = true }) // a mensagem entra e a confirmação se perde
	b.ordem("q1", b.agora)
	b.rodar()
	b.rodar()
	if b.envios() != 1 || len(b.t3.Itens(conversa)) != 2 || b.ultima("q1").Estado != SituacaoRespondida {
		t.Fatalf("envios=%d itens=%d %+v", b.envios(), len(b.t3.Itens(conversa)), b.ultima("q1"))
	}
}

func TestEnvioSemConfirmacaoENaoEncontradoFicaIncerto(t *testing.T) {
	b := montar(t)
	b.t3.Ajustar(func(f *T3Falso) { f.Recusa = true })
	b.ordem("i1", b.agora)
	b.rodar()
	b.t3.Ajustar(func(f *T3Falso) { f.Recusa = false })
	b.rodar()
	if b.envios() != 1 || b.ultima("i1").Estado != SituacaoIncerta {
		t.Fatalf("envios=%d %+v", b.envios(), b.ultima("i1"))
	}
}

// Reinício entre gravar «enviando» e saber o resultado: nunca reenvia.
func TestReinicioEmEnviandoNaoReenvia(t *testing.T) {
	b := montar(t)
	o := b.ordem("k1", b.agora)
	e, err := b.ponte.Cofre.Carregar()
	if err != nil {
		t.Fatal(err)
	}
	e.Ordens[o.ID] = &Registro{Fase: faseEnviando, Desde: -1}
	if err := b.ponte.Cofre.Salvar(e); err != nil {
		t.Fatal(err)
	}
	b.rodar()
	if b.envios() != 0 || b.ultima("k1").Estado != SituacaoIncerta {
		t.Fatalf("envios=%d %+v", b.envios(), b.ultima("k1"))
	}
}

func TestRespostaDemoradaERetomadaDepois(t *testing.T) {
	b := montar(t)
	b.t3.Ajustar(func(f *T3Falso) { f.Ocupado = true })
	b.ordem("d1", b.agora)
	b.rodar()
	if b.ultima("d1").Estado != SituacaoEntregue {
		t.Fatalf("%+v", b.ultima("d1"))
	}
	b.t3.Ajustar(func(f *T3Falso) { f.Ocupado = false })
	b.rodar()
	if b.ultima("d1").Estado != SituacaoRespondida || b.envios() != 1 {
		t.Fatalf("%+v envios=%d", b.ultima("d1"), b.envios())
	}
}

func TestRegistroEArquivosSemSegredo(t *testing.T) {
	b := montar(t)
	o := b.ordem("s1", b.agora)
	b.fila.Incluir(Ordem{ID: "../x", Texto: "texto secreto inválido", Codigo: b.codigo(b.agora), CriadaEm: b.agora})
	b.rodar()
	estado, err := os.ReadFile(filepath.Join(b.ponte.Cofre.Pasta, arquivoEstado))
	if err != nil {
		t.Fatal(err)
	}
	for _, proibido := range []string{o.Codigo, b.segredo, tokenFalso, "texto secreto", "resposta de exemplo", b.urlT3} {
		if strings.Contains(b.registro.String(), proibido) {
			t.Errorf("o registro contém %q", proibido)
		}
		if proibido != o.Codigo && strings.Contains(string(estado), proibido) {
			t.Errorf("o estado contém %q", proibido)
		}
	}
	for _, nome := range []string{arquivoEstado, arquivoTOTP} {
		info, err := os.Stat(filepath.Join(b.ponte.Cofre.Pasta, nome))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s com permissão %o", nome, info.Mode().Perm())
		}
	}
}

func TestSemEstadoOuSegredoAbertoNadaEEntregue(t *testing.T) {
	b := montar(t)
	b.ordem("n1", b.agora)
	segredo := filepath.Join(b.ponte.Cofre.Pasta, arquivoTOTP)
	if err := os.Chmod(segredo, 0o644); err != nil {
		t.Fatal(err)
	}
	if b.ponte.Rodar(context.Background()) == nil {
		t.Fatal("aceitou segredo legível por outros")
	}
	if err := os.Chmod(segredo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(b.ponte.Cofre.Pasta, arquivoEstado)); err != nil {
		t.Fatal(err)
	}
	if b.ponte.Rodar(context.Background()) == nil || b.envios() != 0 {
		t.Fatal("entregou sem o arquivo de estado")
	}
}

func TestSomenteHTTPSForaDoComputador(t *testing.T) {
	for _, ok := range []string{"https://fila.exemplo.test/ponte", "http://127.0.0.1:8790"} {
		if _, err := conferirEndereco(ok); err != nil {
			t.Errorf("%s recusado", ok)
		}
	}
	for _, ruim := range []string{"http://fila.exemplo.test", "http://127.0.0.1.exemplo.test", "http://localhost:1",
		"https://u:p@fila.exemplo.test", "ftp://127.0.0.1", "", "127.0.0.1:80"} {
		if _, err := conferirEndereco(ruim); err == nil {
			t.Errorf("%q aceito", ruim)
		}
	}
}

func TestCadastroNaoSubstituiSemPedir(t *testing.T) {
	b := montar(t)
	if _, err := b.ponte.Cofre.Cadastrar(false); err == nil {
		t.Fatal("trocou o código sem --substituir")
	}
}
