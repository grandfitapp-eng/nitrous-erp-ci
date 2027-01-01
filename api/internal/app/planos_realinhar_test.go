package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// SAAS-01B: levar quem mantém condições anteriores às condições atuais do plano, e o registro do que cada empresa tinha.
func TestCatalogoRealinharCondicoes(t *testing.T) {
	h := setupConsole(t)
	limpaCatalogo(t, h)
	dono := donoComDuasEtapas(t, h)
	motivo := "condições do plano no teste"
	// auditado conta os registros da ação sobre o alvo que guardam as condições anteriores da empresa
	auditado := func(acao, alvo string, empresa uuid.UUID) (n int) {
		t.Helper()
		if err := h.db.Sys.QueryRow(context.Background(), `SELECT count(*) FROM plataforma_auditoria WHERE acao = $1 AND (alvo_nome = $2 OR empresa_id::text = $2)
			AND dados -> 'contratos' @> jsonb_build_array(jsonb_build_object('empresa_id', $3::text))`, acao, alvo, empresa).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	contratos := func(id uuid.UUID) (n int) {
		t.Helper()
		if err := h.db.Sys.QueryRow(context.Background(), `SELECT count(*) FROM plataforma_contratos WHERE empresa_id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	put := func(cod string, corpo map[string]any) {
		t.Helper()
		expect(t, dono.do("PUT", "/v1/plataforma/planos/"+cod, corpo), 200)
	}
	var previa struct {
		Total            int    `json:"total"`
		ExigeConfirmacao bool   `json:"exige_confirmacao"`
		Versao           string `json:"versao"`
	}
	prever := func(cod string) {
		t.Helper()
		r := dono.do("POST", "/v1/plataforma/planos/"+cod+"/previa", map[string]any{"acao": "realinhar"})
		expect(t, r, 200)
		previa.Total, previa.ExigeConfirmacao, previa.Versao = 0, false, ""
		r.JSON(&previa)
	}
	realinhar := func(cod string, extra map[string]any) resp {
		corpo := map[string]any{"motivo": motivo}
		for k, v := range extra {
			corpo[k] = v
		}
		return dono.do("POST", "/v1/plataforma/planos/"+cod+"/realinhar", corpo)
	}

	// o preço informado depois de a empresa entrar deixa o contrato dela sem preço
	put("junto", planoCorpo("Junto", motivo, 9, "", nil))
	_, id := empresaNoPlano(t, h, "Empresa Sem Preco", "junto")
	expect(t, realinhar("junto", nil), 409) // ninguém com condições anteriores
	put("junto", planoCorpo("Junto", motivo, 9, "150", nil))
	if contratos(id) != 1 {
		t.Fatalf("contrato: %d", contratos(id))
	}
	var margem struct {
		Planos []struct {
			Plano    string `json:"plano"`
			Antigos  int    `json:"contratos_antigos"`
			SemPreco int    `json:"ativas_sem_preco"`
		} `json:"planos"`
	}
	dono.do("GET", "/v1/plataforma/custos", nil).JSON(&margem)
	achou := false
	for _, p := range margem.Planos {
		if p.Plano == "junto" {
			achou = p.Antigos == 1 && p.SemPreco == 1
		}
	}
	if !achou {
		t.Fatalf("custos não explica a receita: %+v", margem.Planos)
	}

	// passar a ter preço é piora: exige a prévia e a confirmação
	prever("junto")
	if previa.Total != 1 || !previa.ExigeConfirmacao || previa.Versao == "" {
		t.Fatalf("prévia: %+v", previa)
	}
	r := realinhar("junto", nil)
	expect(t, r, 422)
	if !strings.Contains(string(r.Body), "aceitar_reducao") {
		t.Fatalf("campo: %s", r.Body)
	}
	expect(t, realinhar("junto", map[string]any{"aceitar_reducao": true}), 409)
	expect(t, realinhar("junto", map[string]any{"aceitar_reducao": true, "versao": "antiga"}), 409)
	expect(t, dono.do("POST", "/v1/plataforma/planos/junto/realinhar", map[string]any{"motivo": "curto"}), 422)
	if contratos(id) != 1 {
		t.Fatal("recusa não pode apagar")
	}
	expect(t, realinhar("junto", map[string]any{"aceitar_reducao": true, "versao": previa.Versao}), 200)
	if contratos(id) != 0 || auditado("plano.realinhar", "junto", id) != 1 {
		t.Fatalf("contrato %d, auditoria %d", contratos(id), auditado("plano.realinhar", "junto", id))
	}

	// «todos» registra o que apagou
	put("junto", planoCorpo("Junto", motivo, 9, "180", nil))
	r = dono.do("POST", "/v1/plataforma/planos/junto/previa", map[string]any{"acao": "salvar", "max_usuarios": 9, "max_lojas": 5,
		"comercial": map[string]any{"preco_mensal": "200", "destaque": false, "visivel_cadastro": true, "todos_servicos": true}})
	expect(t, r, 200)
	r.JSON(&previa)
	todos := planoCorpo("Junto", motivo, 9, "200", nil)
	todos["aplicar"], todos["aceitar_reducao"], todos["versao"] = "todos", true, previa.Versao
	put("junto", todos)
	if contratos(id) != 0 || auditado("plano.salvar", "junto", id) != 1 {
		t.Fatalf("todos: contrato %d, auditoria %d", contratos(id), auditado("plano.salvar", "junto", id))
	}

	// trocar a empresa de plano também registra
	put("junto", planoCorpo("Junto", motivo, 9, "220", nil))
	expect(t, dono.do("POST", "/v1/plataforma/empresas/"+id.String()+"/acoes", map[string]any{"acao": "mudar_plano", "plano": "pro", "motivo": motivo}), 200)
	if contratos(id) != 0 || auditado("empresa.mudar_plano", id.String(), id) != 1 {
		t.Fatalf("mudar_plano: contrato %d, auditoria %d", contratos(id), auditado("empresa.mudar_plano", id.String(), id))
	}
}
