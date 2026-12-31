package app_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nitrous/api/internal/plataforma"
	"nitrous/api/internal/platform/config"
)

// CD-24: atualizações disponíveis. Os registros públicos são um servidor falso: nada sai para a rede.

type registroFalso struct {
	mu      sync.Mutex
	pedidos []string // método, caminho e corpo de cada chamada
	npm429  bool
}

func (r *registroFalso) chamadas(prefixo string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.pedidos {
		if strings.HasPrefix(p, prefixo) {
			n++
		}
	}
	return n
}

func (r *registroFalso) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	corpo, _ := io.ReadAll(io.LimitReader(req.Body, 1<<20))
	caminho := req.URL.Path
	r.mu.Lock()
	r.pedidos = append(r.pedidos, caminho+" "+req.Method+" "+string(corpo)+req.URL.RawQuery)
	npm429 := r.npm429
	r.mu.Unlock()
	responder := func(v string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, v)
	}
	switch {
	case caminho == "/go/github.com/exemplo/lib/@latest":
		responder(`{"Version":"v1.2.4"}`)
	case caminho == "/go/golang.org/x/net/@latest":
		responder(`{"Version":"v0.40.0"}`)
	case strings.HasPrefix(caminho, "/npm/"):
		if npm429 {
			w.Header().Set("Retry-After", "7200")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		switch caminho {
		case "/npm/react/latest":
			responder(`{"version":"20.0.0"}`)
		case "/npm/@exemplo/ui/latest":
			responder(`{"version":"3.0.0-beta.1"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	case caminho == "/golang":
		responder(`[{"version":"go1.999.0","stable":true},{"version":"go1.1000rc1","stable":false}]`)
	case caminho == "/postgres":
		responder(`[{"major":"99","latestMinor":"1","current":true,"supported":true}]`)
	case caminho == "/osv/v1/querybatch":
		var in struct {
			Queries []struct {
				Package struct{ Name string } `json:"package"`
			} `json:"queries"`
		}
		_ = json.Unmarshal(corpo, &in)
		out := make([]string, len(in.Queries))
		for i, q := range in.Queries {
			out[i] = `{}`
			if q.Package.Name == "golang.org/x/net" {
				out[i] = `{"vulns":[{"id":"GO-2030-0001"},{"id":"GHSA-aaaa-bbbb-cccc"}]}`
			}
		}
		responder(`{"results":[` + strings.Join(out, ",") + `]}`)
	case caminho == "/osv/v1/vulns/GHSA-aaaa-bbbb-cccc":
		responder(`{"id":"GHSA-aaaa-bbbb-cccc","aliases":["CVE-2030-0001"],"database_specific":{"severity":"MODERATE"}}`)
	case caminho == "/osv/v1/vulns/GO-2030-0001":
		responder(`{"id":"GO-2030-0001","aliases":["CVE-2030-0001"]}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// issuesFalsas imita a abertura de issue: a mesma chave devolve o mesmo número.
type issuesFalsas struct {
	mu      sync.Mutex
	numeros map[string]int
	corpos  []string
}

func (f *issuesFalsas) AbrirIssue(_ context.Context, origem, chave, titulo, corpo string, etiquetas []string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := origem + " " + chave
	if n := f.numeros[k]; n > 0 {
		return n, nil
	}
	f.numeros[k] = 40 + len(f.numeros) + 1
	f.corpos = append(f.corpos, titulo+"\n"+corpo+"\n"+strings.Join(etiquetas, ","))
	return f.numeros[k], nil
}

func setupVersoes(t *testing.T, ligada bool) (*harness, *registroFalso) {
	t.Helper()
	dir := t.TempDir()
	// o inventário fica AO LADO da pasta servida, como na imagem
	if err := os.WriteFile(filepath.Join(dir, "inventario.json"), []byte(`{"componentes":[
		{"ecossistema":"go","nome":"github.com/exemplo/lib","versao":"v1.2.3"},
		{"ecossistema":"go","nome":"golang.org/x/net","versao":"v0.39.0"},
		{"ecossistema":"npm","nome":"react","versao":"19.0.0"},
		{"ecossistema":"npm","nome":"@exemplo/ui","versao":"2.0.0"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := setupCfg(t, func(c *config.Config) {
		consoleCfg(c)
		c.Console.Dir = filepath.Join(dir, "console")
		c.Console.Versoes = ligada
	})
	if _, err := h.db.Sys.Exec(context.Background(), `TRUNCATE plataforma_auditoria, plataforma_sessoes, plataforma_atualizacoes`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Sys.Exec(context.Background(), `DELETE FROM plataforma_config WHERE chave LIKE 'versoes\_%'`); err != nil {
		t.Fatal(err)
	}
	reg := &registroFalso{}
	srv := httptest.NewServer(reg)
	t.Cleanup(srv.Close)
	h.app.Plataforma.ComFontesDeVersoes(plataforma.FontesDeVersoes{ModulosGo: srv.URL + "/go", NPM: srv.URL + "/npm",
		Go: srv.URL + "/golang", Postgres: srv.URL + "/postgres", OSV: srv.URL + "/osv"})
	return h, reg
}

func lerAtualizacoes(t *testing.T, c *client, query string) plataforma.AtualizacoesPagina {
	t.Helper()
	r := c.do("GET", "/v1/plataforma/atualizacoes"+query, nil)
	expect(t, r, 200)
	var out plataforma.AtualizacoesPagina
	r.JSON(&out)
	return out
}

func componente(p plataforma.AtualizacoesPagina, nome string) *plataforma.AtualizacaoComponente {
	for i := range p.Itens {
		if p.Itens[i].Nome == nome {
			return &p.Itens[i]
		}
	}
	return nil
}

func TestPlataformaAtualizacoesDesligadaPorPadrao(t *testing.T) {
	h, reg := setupVersoes(t, false)
	dono := donoComDuasEtapas(t, h)
	if err := h.app.Plataforma.ConferirVersoes(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := lerAtualizacoes(t, dono, "")
	if p.Ativo || len(p.Itens) != 0 || reg.chamadas("/") != 0 {
		t.Fatalf("desligada não consulta nada: %+v (%d chamadas)", p, reg.chamadas("/"))
	}
	expect(t, dono.do("POST", "/v1/plataforma/atualizacoes/pedidos", map[string]any{"ecossistema": "npm", "nome": "react", "versao": "20.0.0", "motivo": "incluir no próximo lote"}), 409)
}

func TestPlataformaAtualizacoesConferenciaEPedido(t *testing.T) {
	h, reg := setupVersoes(t, true)
	outro, _ := h.empresa("Empresa Sigilosa")
	dono := donoComDuasEtapas(t, h)
	svc := h.app.Plataforma
	ctx := context.Background()

	pedido := map[string]any{"ecossistema": "go", "nome": "golang.org/x/net", "versao": "v0.40.0", "motivo": "corrigir a falha no próximo lote"}
	expect(t, h.anon().do("GET", "/v1/plataforma/atualizacoes", nil), 401)
	expect(t, outro.do("GET", "/v1/plataforma/atualizacoes", nil), 404)
	expect(t, outro.do("POST", "/v1/plataforma/atualizacoes/pedidos", pedido), 404)

	if err := svc.ConferirVersoes(ctx); err != nil {
		t.Fatal(err)
	}
	// só nome e versão saem do servidor
	reg.mu.Lock()
	enviado := strings.Join(reg.pedidos, "\n")
	reg.mu.Unlock()
	if strings.Contains(enviado, "Sigilosa") || strings.Contains(enviado, "nitrous.test") || strings.Contains(enviado, "nitrous/api") {
		t.Fatalf("dado indevido nas consultas: %s", enviado)
	}

	p := lerAtualizacoes(t, dono, "")
	r := p.Resumo
	// x/net com falha; lib só correção; react, Go e PostgreSQL sem urgência; @exemplo/ui só tem prévia: em dia
	if !p.Ativo || r.Total != 6 || r.FalhasSeguranca != 1 || r.PiorGravidade != "moderada" || r.Recomendadas != 1 || r.SemUrgencia != 3 || r.EmDia != 1 || p.Total != 5 {
		t.Fatalf("resumo: %+v total %d", r, p.Total)
	}
	if p.Itens[0].Nome != "golang.org/x/net" {
		t.Fatalf("a falha vem primeiro: %+v", p.Itens[0])
	}
	x := componente(p, "golang.org/x/net")
	if x.Motivo != "seguranca" || x.Risco != "medio" || x.Gravidade != "moderada" || len(x.Falhas) != 1 || x.Falhas[0] != "GHSA-aaaa-bbbb-cccc" {
		t.Fatalf("x/net: %+v", x)
	}
	if c := componente(p, "react"); c == nil || c.Nova != "20.0.0" || c.Risco != "alto" || c.Motivo != "maior" || c.Area != "interface" {
		t.Fatalf("react: %+v", c)
	}
	if componente(p, "@exemplo/ui") != nil {
		t.Fatal("versão prévia não é oferecida")
	}
	for _, f := range p.Fontes {
		if !f.Disponivel || f.AtualizadoEm == nil {
			t.Fatalf("fonte %+v", f)
		}
	}
	if q := lerAtualizacoes(t, dono, "?filtro=seguranca"); q.Total != 1 || q.Resumo.Total != 6 {
		t.Fatalf("filtro segurança: %+v", q)
	}
	if q := lerAtualizacoes(t, dono, "?filtro=interface"); q.Total != 1 || q.Itens[0].Nome != "react" {
		t.Fatalf("filtro interface: %+v", q)
	}
	if q := lerAtualizacoes(t, dono, "?filtro=servidor&por_pagina=2&pagina=2"); q.Total != 4 || len(q.Itens) != 2 || q.Pagina != 2 {
		t.Fatalf("filtro servidor paginado: %+v", q)
	}

	// sem a integração de issues o pedido é recusado e nada é registrado
	expect(t, dono.do("POST", "/v1/plataforma/atualizacoes/pedidos", pedido), 409)
	issues := &issuesFalsas{numeros: map[string]int{}}
	svc.ComAbridorDeIssue(issues)
	curto := map[string]any{"ecossistema": "go", "nome": "golang.org/x/net", "versao": "v0.40.0", "motivo": "curto"}
	expect(t, dono.do("POST", "/v1/plataforma/atualizacoes/pedidos", curto), 422)
	velho := map[string]any{"ecossistema": "go", "nome": "golang.org/x/net", "versao": "v0.39.1", "motivo": "corrigir a falha no próximo lote"}
	expect(t, dono.do("POST", "/v1/plataforma/atualizacoes/pedidos", velho), 409)
	for range 2 { // clique duplo: uma issue e um registro
		res := dono.do("POST", "/v1/plataforma/atualizacoes/pedidos", pedido)
		expect(t, res, 201)
		if res.M()["issue"].(float64) != 41 {
			t.Fatalf("%s", res.Body)
		}
	}
	if len(issues.corpos) != 1 || !strings.Contains(issues.corpos[0], "Atualizar golang.org/x/net de v0.39.0 para v0.40.0") || !strings.HasSuffix(issues.corpos[0], "dependencies") {
		t.Fatalf("issues: %q", issues.corpos)
	}
	var registros int
	if err := h.db.Sys.QueryRow(ctx, `SELECT count(*) FROM plataforma_auditoria WHERE acao = 'atualizacao.pedir'`).Scan(&registros); err != nil || registros != 1 {
		t.Fatalf("auditoria: %d %v", registros, err)
	}
	if x := componente(lerAtualizacoes(t, dono, ""), "golang.org/x/net"); x.Issue != 41 {
		t.Fatalf("a linha mostra a issue: %+v", x)
	}
}

func TestPlataformaAtualizacoesUmaVezPorDiaEFonteFora(t *testing.T) {
	h, reg := setupVersoes(t, true)
	dono := donoComDuasEtapas(t, h)
	svc := h.app.Plataforma
	ctx := context.Background()
	// a virada do ano: o relógio do serviço é o do teste
	agora := time.Date(2030, 12, 31, 23, 0, 0, 0, time.UTC)
	svc.Now = func() time.Time { return agora }
	defer func() { svc.Now = time.Now }()
	conferir := func() {
		t.Helper()
		if err := svc.ConferirVersoes(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// a leitura da tela usa o relógio real para a sessão do console
	ler := func() plataforma.AtualizacoesPagina {
		svc.Now = time.Now
		defer func() { svc.Now = func() time.Time { return agora } }()
		return lerAtualizacoes(t, dono, "")
	}

	conferir()
	antes := reg.chamadas("/")
	conferir() // outra réplica, ou a hora seguinte
	agora = agora.Add(2 * time.Hour)
	conferir()
	if reg.chamadas("/") != antes {
		t.Fatalf("uma conferência por dia: %d chamadas depois de %d", reg.chamadas("/"), antes)
	}
	primeira := componente(ler(), "react")

	reg.mu.Lock()
	reg.npm429 = true
	reg.mu.Unlock()
	agora = agora.Add(24 * time.Hour)
	conferir()
	if reg.chamadas("/") == antes {
		t.Fatal("no dia seguinte a conferência roda de novo")
	}
	p := ler()
	c := componente(p, "react")
	if c == nil || c.Nova != "20.0.0" || !c.ConferidoEm.Equal(*primeira.ConferidoEm) {
		t.Fatalf("a linha boa fica, com a data dela: %+v (antes %+v)", c, primeira)
	}
	fonte := func(chave string) plataforma.FonteDeVersoes {
		for _, f := range p.Fontes {
			if f.Chave == chave {
				return f
			}
		}
		t.Fatalf("sem a fonte %s", chave)
		return plataforma.FonteDeVersoes{}
	}
	if f := fonte("npm"); f.Disponivel || !f.AtualizadoEm.Equal(*primeira.ConferidoEm) {
		t.Fatalf("npm: %+v", f)
	}
	if !fonte("modulos_go").Disponivel {
		t.Fatal("uma fonte fora não derruba as outras")
	}

	// dentro do prazo pedido pelo registro (Retry-After) ele não é consultado
	npm := reg.chamadas("/npm/")
	if _, err := h.db.Sys.Exec(ctx, `DELETE FROM plataforma_config WHERE chave = 'versoes_rodada'`); err != nil {
		t.Fatal(err)
	}
	agora = agora.Add(time.Hour)
	conferir()
	if reg.chamadas("/npm/") != npm {
		t.Fatalf("Retry-After ignorado: %d → %d", npm, reg.chamadas("/npm/"))
	}
}
