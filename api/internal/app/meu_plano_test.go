package app_test

// SAAS-07: «Meu plano» por HTTP e por MCP, com o Asaas falso e o relógio fixo.

import (
	"strings"
	"testing"
)

const rotaAssinatura = "/v1/conta/assinatura"

func pedidoMensal(plano string) map[string]any {
	return map[string]any{"ciclo": "mensal", "plano": plano, "termos_versao": 1}
}

// comTesteAberto devolve a empresa ao teste em curso só para criar o que a somente consulta recusa (usuário, chave de API).
func (x *cobranca) comTesteAberto(preparar func()) {
	x.t.Helper()
	execSys(x.t, x.h, `UPDATE tenants SET teste_ate = '2099-01-01' WHERE id = $1`, x.tenant)
	preparar()
	execSys(x.t, x.h, `UPDATE tenants SET teste_ate = $2 WHERE id = $1`, x.tenant, inicioDaCobranca.AddDate(0, 0, -2))
	x.h.app.Plataforma.InvalidarAcesso()
}

func TestMeuPlanoDesligadoNaoMudaNada(t *testing.T) {
	h := setup(t)
	admin, _ := h.empresa("Loja Sem Cobrança")
	r := admin.do("GET", rotaAssinatura, nil)
	expect(t, r, 200)
	if m := r.M(); m["ligada"] != false || m["situacao"] != "desligada" || m["fatura_aberta"] != nil {
		t.Fatalf("desligada: %s", r.Body)
	}
	expect(t, admin.do("GET", rotaAssinatura+"/faturas", nil), 200)
	expect(t, admin.do("POST", rotaAssinatura, pedidoMensal("essencial")), 409)
	expect(t, admin.do("POST", rotaAssinatura+"/simular", pedidoMensal("essencial")), 409)
	nada, _ := usuarioNoGrupo(t, h, admin, "Sem nada assinatura", []string{})
	expect(t, nada.do("POST", rotaAssinatura, pedidoMensal("essencial")), 403)
	v, err := chamarMCP(h.sessaoMCP(t, admin, "mcp:read"), "ver_plano_da_empresa", nil)
	if err != nil {
		t.Fatal(err)
	}
	if m := normalizaJSON(v).(map[string]any); m["plano"] == nil || m["assinatura"] != nil {
		t.Fatalf("MCP desligado: %v", m)
	}
}

func TestMeuPlanoContratarPagarAlterarECancelar(t *testing.T) {
	x := setupCobranca(t)
	var nada *client
	x.comTesteAberto(func() { nada, _ = usuarioNoGrupo(t, x.h, x.c, "Sem empresa assinatura", []string{}) })
	expect(t, x.gravacao(), 409) // teste vencido: só consulta

	// sem config.empresa: vê a situação, sem fatura; não lista nem muda
	r := nada.do("GET", rotaAssinatura, nil)
	expect(t, r, 200)
	expect(t, nada.do("GET", rotaAssinatura+"/faturas", nil), 403)
	for _, rota := range [][2]string{{"POST", ""}, {"PUT", ""}, {"POST", "/simular"}, {"POST", "/retomar"}} {
		expect(t, nada.do(rota[0], rotaAssinatura+rota[1], pedidoMensal("essencial")), 403)
	}
	expect(t, nada.do("POST", rotaAssinatura+"/cancelar", map[string]any{"motivo": "sem uso"}), 403)

	// simular não grava; contratar em somente consulta vale, e a mesma chave não cobra de novo
	r = x.c.do("POST", rotaAssinatura+"/simular", pedidoMensal("essencial"))
	expect(t, r, 200)
	if r.M()["valor_agora"] != "100.00" || len(x.falso.Cobrancas()) != 0 {
		t.Fatalf("simulação: %s", r.Body)
	}
	um := x.c.doChave("POST", rotaAssinatura, "assina-0001", pedidoMensal("essencial"))
	expect(t, um, 200)
	dois := x.c.doChave("POST", rotaAssinatura, "assina-0001", pedidoMensal("essencial"))
	expect(t, dois, 200)
	if dois.Header.Get("Idempotent-Replayed") != "true" || string(um.Body) != string(dois.Body) || len(x.falso.Cobrancas()) != 1 {
		t.Fatalf("repetição: %s | %s | %d cobranças", um.Body, dois.Body, len(x.falso.Cobrancas()))
	}
	expect(t, x.c.doChave("POST", rotaAssinatura, "assina-0001", pedidoMensal("pro")), 422)
	fatura, _ := um.M()["fatura_aberta"].(map[string]any)
	if fatura == nil || !strings.HasPrefix(fatura["link"].(string), "https://sandbox.asaas.com/") {
		t.Fatalf("fatura em aberto: %s", um.Body)
	}
	if r = nada.do("GET", rotaAssinatura, nil); r.M()["fatura_aberta"] != nil || r.M()["situacao"] != "aguardando_pagamento" {
		t.Fatalf("sem config.empresa não há fatura: %s", r.Body)
	}

	// outra empresa não enxerga nada desta
	outra, _, _ := x.empresa("Loja Vizinha")
	if r = outra.do("GET", rotaAssinatura, nil); r.M()["situacao"] != "sem_assinatura" || r.M()["fatura_aberta"] != nil {
		t.Fatalf("isolamento: %s", r.Body)
	}
	if r = outra.do("GET", rotaAssinatura+"/faturas", nil); r.M()["total"].(float64) != 0 {
		t.Fatalf("isolamento das faturas: %s", r.Body)
	}
	expect(t, outra.do("POST", rotaAssinatura+"/cancelar", map[string]any{"motivo": "não é minha"}), 409)

	x.pagar(x.unica().ID)
	r = x.c.do("GET", rotaAssinatura+"/faturas?sort=valor&order=desc", nil)
	expect(t, r, 200)
	if r.M()["total"].(float64) != 1 || r.M()["items"].([]any)[0].(map[string]any)["estado"] != "paga" {
		t.Fatalf("faturas: %s", r.Body)
	}
	expect(t, x.c.do("GET", rotaAssinatura+"/faturas?sort=nome", nil), 422)

	// MCP: a situação junto do plano; faturas só com config.empresa, que a chave de API não tem
	s := x.h.sessaoMCP(t, x.c, "mcp:read")
	v, err := chamarMCP(s, "ver_plano_da_empresa", nil)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := normalizaJSON(v).(map[string]any)["assinatura"].(map[string]any)
	if a == nil || a["situacao"] != "em_dia" || a["fatura_aberta"] != nil {
		t.Fatalf("MCP: %v", v)
	}
	if _, err := chamarMCP(s, "listar_faturas_assinatura", nil); err == nil {
		t.Fatal("chave de API não lista as faturas da assinatura")
	}

	r = x.c.do("PUT", rotaAssinatura, map[string]any{"ciclo": "mensal", "plano": "pro"})
	expect(t, r, 200)
	if r.M()["plano"] != "pro" {
		t.Fatalf("ampliação: %s", r.Body)
	}
	r = x.c.doChave("POST", rotaAssinatura+"/cancelar", "cancela-0001", map[string]any{"motivo": "sem uso"})
	expect(t, r, 200)
	if r.M()["situacao"] != "cancelamento_agendado" {
		t.Fatalf("cancelamento: %s", r.Body)
	}
	expect(t, x.c.doChave("POST", rotaAssinatura+"/cancelar", "cancela-0001", map[string]any{"motivo": "sem uso"}), 200)
	r = x.c.do("POST", rotaAssinatura+"/retomar", nil)
	expect(t, r, 200)
	if r.M()["cancela_em"] != nil {
		t.Fatalf("retomada: %s", r.Body)
	}
}

func TestMeuPlanoSuporteNaoContrataNemCancela(t *testing.T) {
	x := setupCobranca(t, consoleCfg)
	execSys(t, x.h, `TRUNCATE plataforma_recursos, plataforma_suporte_sessoes, plataforma_suporte_leituras, plataforma_auditoria, plataforma_sessoes`)
	c := cenarioSuporte{h: x.h, dono: donoComDuasEtapas(t, x.h), admin: x.c, empresa: x.tenant.String()}
	c.ligar(t, "liberado")
	x.comTesteAberto(func() { c.permitir(t, true) })
	sup := c.entrar(t)
	recusadoPeloSuporte(t, sup.do("GET", rotaAssinatura, nil))
	recusadoPeloSuporte(t, sup.do("GET", rotaAssinatura+"/faturas", nil))
	recusadoPeloSuporte(t, sup.do("POST", rotaAssinatura, pedidoMensal("essencial")))
	recusadoPeloSuporte(t, sup.do("PUT", rotaAssinatura, pedidoMensal("pro")))
	recusadoPeloSuporte(t, sup.do("POST", rotaAssinatura+"/cancelar", map[string]any{"motivo": "sem uso"}))
	recusadoPeloSuporte(t, sup.do("POST", rotaAssinatura+"/retomar", nil))
	if len(x.falso.Cobrancas()) != 0 {
		t.Fatal("o suporte não gera cobrança")
	}
}
