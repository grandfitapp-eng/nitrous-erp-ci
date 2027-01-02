package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"nitrous/api/internal/correio"
	"nitrous/api/internal/platform/config"
)

// CD-35 (73A): e-mail da empresa. O «Worker falso» abaixo faz o que deploy/cloudflare-correio-worker faz: assina o envelope e o
// conteúdo bruto e chama POST /v1/entrada/correio.

const segredoCorreio = "segredo-de-teste-do-correio-0123456789-abcdef"

type correioCenario struct {
	h     *harness
	pasta string // onde o armazenamento de teste grava
}

func setupCorreio(t *testing.T) correioCenario {
	t.Helper()
	var pasta string
	h := setupCfg(t, func(c *config.Config) {
		c.CorreioSegredo, c.CorreioDominio = segredoCorreio, "nitrous.test"
		pasta = c.UploadDir
	})
	if _, err := h.db.Sys.Exec(context.Background(), `TRUNCATE plataforma_correio_conversas, plataforma_correio_bloqueios CASCADE`); err != nil {
		t.Fatal(err)
	}
	return correioCenario{h, pasta}
}

type entregaCorreio struct {
	para, de, tipo string
	corpo          []byte

	carimbo, assinatura string            // vazios = os corretos
	depois              func(http.Header) // adultera os cabeçalhos depois de assinar
}

func (x correioCenario) entregar(t *testing.T, e entregaCorreio) resp {
	t.Helper()
	if e.tipo == "" {
		e.tipo = correio.TipoCompleta
	}
	if e.carimbo == "" {
		e.carimbo = strconv.FormatInt(time.Now().Unix(), 10)
	}
	para, de := url.PathEscape(e.para), url.PathEscape(e.de)
	if e.assinatura == "" {
		e.assinatura = correio.Assinar([]byte(segredoCorreio), e.carimbo, e.tipo, para, de, e.corpo)
	}
	req, _ := http.NewRequest(http.MethodPost, x.h.srv.URL+"/v1/entrada/correio", bytes.NewReader(e.corpo))
	req.Header.Set("Content-Type", "message/rfc822")
	for k, v := range map[string]string{"X-Nitrous-Timestamp": e.carimbo, "X-Nitrous-Signature": e.assinatura,
		correio.CabecalhoTipo: e.tipo, correio.CabecalhoPara: para, correio.CabecalhoDe: de} {
		req.Header.Set(k, v)
	}
	if e.depois != nil {
		e.depois(req.Header)
	}
	return x.h.anon().send(req)
}

// receber entrega e espera o resultado.
func (x correioCenario) receber(t *testing.T, para, de string, corpo []byte, quer string) {
	t.Helper()
	r := x.entregar(t, entregaCorreio{para: para, de: de, corpo: corpo})
	expect(t, r, 200)
	if r.M()["resultado"] != quer {
		t.Fatalf("resultado %s, esperado %s", r.Body, quer)
	}
}

func (x correioCenario) conversas(t *testing.T, f correio.Filtro) []correio.CorreioConversa {
	t.Helper()
	p, err := x.h.app.Correio.Conversas(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return p.Items
}

func (x correioCenario) arquivos(t *testing.T) int {
	t.Helper()
	n := 0
	err := filepath.Walk(filepath.Join(x.pasta, "correio"), func(_ string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func email(cabecalhos []string, corpo ...string) []byte {
	return []byte(strings.Join(cabecalhos, "\r\n") + "\r\n\r\n" + strings.Join(corpo, "\r\n"))
}

const dmarcOK = "Authentication-Results: mx.cloudflare.net; dkim=pass; dmarc=pass; spf=pass"

func comAnexo(id, assunto string) []byte {
	return email([]string{dmarcOK, "From: Maria <maria@cliente.test>", "To: contato@nitrous.test", "Subject: " + assunto, "Message-ID: <" + id + "@cliente.test>",
		`Content-Type: multipart/mixed; boundary="x"`},
		"--x", "Content-Type: text/plain; charset=utf-8", "", "Segue o comprovante.",
		"--x", "Content-Type: application/pdf", `Content-Disposition: attachment; filename="../../comprovante.pdf"`, "Content-Transfer-Encoding: base64", "",
		base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 teste")), "--x--", "")
}

func TestCorreioDesligadoResponde404(t *testing.T) {
	h := setup(t)
	x := correioCenario{h: h}
	r := x.entregar(t, entregaCorreio{para: "contato@nitrous.test", de: "a@cliente.test", corpo: []byte("x")})
	expect(t, r, 404)
	var n int
	if err := h.db.Sys.QueryRow(context.Background(), `SELECT count(*) FROM plataforma_correio_mensagens WHERE envelope_de = 'a@cliente.test'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("desligado não guarda: %d %v", n, err)
	}
}

func TestCorreioAssinaturaCarimboEEnvelope(t *testing.T) {
	x := setupCorreio(t)
	base := entregaCorreio{para: "contato@nitrous.test", de: "maria@cliente.test", corpo: comAnexo("a1", "Oi")}
	casos := map[string]func(*entregaCorreio){
		"assinatura de outro segredo": func(e *entregaCorreio) {
			e.carimbo = strconv.FormatInt(time.Now().Unix(), 10)
			e.assinatura = correio.Assinar([]byte("outro-segredo-com-mais-de-32-caracteres"), e.carimbo, correio.TipoCompleta, url.PathEscape(e.para), url.PathEscape(e.de), e.corpo)
		},
		"carimbo velho":  func(e *entregaCorreio) { e.carimbo = strconv.FormatInt(time.Now().Add(-6*time.Minute).Unix(), 10) },
		"carimbo futuro": func(e *entregaCorreio) { e.carimbo = strconv.FormatInt(time.Now().Add(3*time.Minute).Unix(), 10) },
		"destinatário trocado": func(e *entregaCorreio) {
			e.depois = func(h http.Header) { h.Set(correio.CabecalhoPara, "suporte%40nitrous.test") }
		},
		"remetente trocado": func(e *entregaCorreio) {
			e.depois = func(h http.Header) { h.Set(correio.CabecalhoDe, "golpe%40cliente.test") }
		},
		"tipo trocado": func(e *entregaCorreio) {
			e.depois = func(h http.Header) { h.Set(correio.CabecalhoTipo, correio.TipoResumo) }
		},
	}
	for nome, mudar := range casos {
		e := base
		mudar(&e)
		if r := x.entregar(t, e); r.Status != 401 {
			t.Errorf("%s: %d %s", nome, r.Status, r.Body)
		}
	}
	grande := base
	grande.corpo = bytes.Repeat([]byte("a"), 11<<20+1)
	expect(t, x.entregar(t, grande), 413)
	if n := len(x.conversas(t, correio.Filtro{})); n != 0 {
		t.Fatalf("nada deveria ter entrado: %d", n)
	}
}

func TestCorreioReceberGuardarEJuntar(t *testing.T) {
	x := setupCorreio(t)
	ctx := context.Background()
	var logs bytes.Buffer
	antes := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(antes) })

	x.receber(t, "contato@nitrous.test", "maria@cliente.test", comAnexo("a1", "Comprovante"), correio.Guardada)
	x.receber(t, "contato@nitrous.test", "maria@cliente.test", comAnexo("a1", "Comprovante"), correio.Repetida)
	// o mesmo e-mail para outro endereço nosso entra também na outra caixa
	x.receber(t, "suporte@nitrous.test", "maria@cliente.test", comAnexo("a1", "Comprovante"), correio.Guardada)
	// resposta por In-Reply-To (de outra pessoa da empresa) e por participante e assunto: a mesma conversa
	x.receber(t, "contato@nitrous.test", "jose@cliente.test", email([]string{"From: jose@cliente.test", "Subject: outro assunto", "Message-ID: <a2@cliente.test>",
		"In-Reply-To: <a1@cliente.test>"}, "vi também"), correio.Guardada)
	x.receber(t, "contato+x@nitrous.test", "maria@cliente.test", email([]string{"From: maria@cliente.test", "Subject: Re: Comprovante", "Message-ID: <a3@cliente.test>"}, "de novo"), correio.Guardada)
	x.receber(t, "ninguem@nitrous.test", "maria@cliente.test", email([]string{"From: maria@cliente.test", "Subject: perdido", "Message-ID: <a4@cliente.test>"}, "?"), correio.Guardada)

	contato := x.conversas(t, correio.Filtro{Caixa: "contato"})
	if len(contato) != 1 || contato[0].Mensagens != 3 || contato[0].Anexos != 1 || contato[0].Estado != correio.Nova || contato[0].Participante != "maria@cliente.test" {
		t.Fatalf("contato: %+v", contato)
	}
	if len(x.conversas(t, correio.Filtro{Caixa: "suporte"})) != 1 || len(x.conversas(t, correio.Filtro{Caixa: correio.CaixaOutros})) != 1 {
		t.Fatalf("caixas: %+v", x.conversas(t, correio.Filtro{}))
	}
	if achou := x.conversas(t, correio.Filtro{Q: "comprovante", Caixa: "contato"}); len(achou) != 1 {
		t.Fatalf("busca: %+v", achou)
	}
	d, err := x.h.app.Correio.Conversa(ctx, contato[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	m := d.Itens[0]
	if m.Texto != "Segue o comprovante." || m.DMARC != "pass" || m.Leitura != correio.LeituraCompleta || len(m.Anexos) != 1 || m.Anexos[0].Nome != "comprovante.pdf" || m.Anexos[0].Tipo != "application/pdf" {
		t.Fatalf("mensagem: %+v", m)
	}
	_, dados, err := x.h.app.Correio.Anexo(ctx, m.Anexos[0].ID)
	if err != nil || string(dados) != "%PDF-1.4 teste" {
		t.Fatalf("anexo: %q %v", dados, err)
	}
	// corpo e endereços não vão aos registros
	for _, proibido := range []string{"cliente.test", "Comprovante", "comprovante", "Segue o"} {
		if strings.Contains(logs.String(), proibido) {
			t.Errorf("%q apareceu no registro", proibido)
		}
	}
}

func TestCorreioBloqueadoGrandeESemEspaco(t *testing.T) {
	x := setupCorreio(t)
	ctx := context.Background()
	c := x.h.app.Correio
	if err := x.h.api.SysTx(ctx, func(tx pgx.Tx) error {
		if err := c.Bloquear(ctx, tx, "sem-arroba", ""); err == nil {
			t.Error("bloqueio inválido deveria recusar")
		}
		return c.Bloquear(ctx, tx, "@Golpe.test", "spam")
	}); err != nil {
		t.Fatal(err)
	}
	x.receber(t, "contato@nitrous.test", "x@golpe.test", email([]string{"From: a@cliente.test", "Message-ID: <g1@x>"}, "x"), correio.Bloqueada)
	x.receber(t, "contato@nitrous.test", "a@cliente.test", email([]string{"From: y@golpe.test", "Message-ID: <g2@x>"}, "x"), correio.Bloqueada)
	b, err := c.Bloqueios(ctx)
	if err != nil || len(b) != 1 || b[0].Recusadas != 2 || x.arquivos(t) != 0 {
		t.Fatalf("bloqueio: %+v %v", b, err)
	}

	resumo, _ := json.Marshal(map[string]any{"de": "Maria <maria@cliente.test>", "assunto": "=?utf-8?Q?V=C3=ADdeo?=", "message_id": "<v1@cliente.test>", "tamanho": 20 << 20})
	expect(t, x.entregar(t, entregaCorreio{para: "financeiro@nitrous.test", de: "maria@cliente.test", tipo: correio.TipoResumo, corpo: resumo}), 200)
	fin := x.conversas(t, correio.Filtro{Caixa: "financeiro"})
	if len(fin) != 1 || fin[0].Assunto != "Vídeo" {
		t.Fatalf("grande: %+v", fin)
	}
	d, err := c.Conversa(ctx, fin[0].ID)
	if err != nil || d.Itens[0].Leitura != correio.LeituraGrandeDemais || d.Itens[0].Tamanho != 20<<20 || x.arquivos(t) != 0 {
		t.Fatalf("grande: %+v %v", d.Itens, err)
	}

	c.ComTeto(10)
	x.receber(t, "contato@nitrous.test", "maria@cliente.test", comAnexo("s1", "Cheio"), correio.Guardada)
	cheio := x.conversas(t, correio.Filtro{Caixa: "contato"})
	d, err = c.Conversa(ctx, cheio[0].ID)
	if err != nil || d.Itens[0].Leitura != correio.LeituraSemEspaco || d.Itens[0].Texto != "" || len(d.Itens[0].Anexos) != 0 || x.arquivos(t) != 0 || d.Conversa.Assunto != "Cheio" {
		t.Fatalf("sem espaço: %+v %v", d, err)
	}
}

func TestCorreioRetencao(t *testing.T) {
	x := setupCorreio(t)
	ctx := context.Background()
	c := x.h.app.Correio
	agora := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	c.Agora(func() time.Time { return agora })
	// a assinatura também usa o relógio do serviço
	receber := func(id, assunto string) uuid.UUID {
		t.Helper()
		expect(t, x.entregar(t, entregaCorreio{para: "contato@nitrous.test", de: "maria@cliente.test", corpo: comAnexo(id, assunto),
			carimbo: strconv.FormatInt(agora.Unix(), 10)}), 200)
		for _, v := range x.conversas(t, correio.Filtro{}) {
			if v.Assunto == assunto {
				return v.ID
			}
		}
		t.Fatalf("conversa %s não entrou", assunto)
		return uuid.Nil
	}
	descartada, arquivada, comChamado, viva := receber("r1", "Um"), receber("r2", "Dois"), receber("r3", "Tres"), receber("r4", "Quatro")
	if err := x.h.api.SysTx(ctx, func(tx pgx.Tx) error {
		if err := c.DefinirEstado(ctx, tx, descartada, correio.Descartada); err != nil {
			return err
		}
		if err := c.DefinirEstado(ctx, tx, arquivada, correio.Arquivada); err != nil {
			return err
		}
		if err := c.DefinirEstado(ctx, tx, comChamado, correio.Arquivada); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE plataforma_correio_conversas SET chamado_id = $2 WHERE id = $1`, comChamado, uuid.New())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	passar := func(d time.Time, arquivos int, conversas int) {
		t.Helper()
		agora = d
		if _, err := c.Purgar(ctx); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := x.h.db.Sys.QueryRow(ctx, `SELECT count(*) FROM plataforma_correio_conversas`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if x.arquivos(t) != arquivos || n != conversas {
			t.Fatalf("em %s: %d arquivos e %d conversas, esperado %d e %d", d.Format(time.DateOnly), x.arquivos(t), n, arquivos, conversas)
		}
	}
	base := agora
	passar(base.AddDate(0, 0, 29), 8, 4)
	passar(base.AddDate(0, 0, 31), 6, 3)  // descartada sai inteira
	passar(base.AddDate(0, 0, 91), 3, 3)  // conteúdo bruto
	passar(base.AddDate(0, 0, 366), 0, 3) // anexos
	passar(base.AddDate(2, 0, 1), 0, 2)   // arquivada sem chamado
	if r := x.conversas(t, correio.Filtro{}); len(r) != 2 || (r[0].ID != viva && r[1].ID != viva) {
		t.Fatalf("restaram: %+v", r)
	}
}
