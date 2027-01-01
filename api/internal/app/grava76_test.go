package app_test

import (
	"context"
	"testing"
)

// GRAVA-76: o toque repetido ou a resposta perdida não gravam duas vezes (perda, resgate de pontos e regra de conciliação), e a
// linha da compra tem identidade, para cada uma manter o próprio custo (FATOR-61C).

func contar76(t *testing.T, h *harness, sql string, args ...any) (n int) {
	t.Helper()
	if err := h.db.Sys.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPerdaDeEstoqueRepetidaNaoBaixaDuasVezes(t *testing.T) {
	h := setup(t)
	c, _ := h.empresa("Perda Repetida")
	b := carregarBase(t, c)
	r := c.do("POST", "/v1/produtos", produto(b, "Leite", nil)) // saldo 8
	expect(t, r, 201)
	leite := r.M()["id"].(string)
	var ms []map[string]any
	c.do("GET", "/v1/motivos-perda-estoque", nil).JSON(&ms)
	motivo := ms[0]["id"].(string)
	corpo := func(qtd string) map[string]any {
		return map[string]any{"motivo_id": motivo, "itens": []map[string]any{{"item_id": leite, "quantidade": qtd}}}
	}

	r1 := c.doChave("POST", "/v1/ajustes-estoque/perdas", "perda-0001", corpo("3"))
	repetida(t, r1, c.doChave("POST", "/v1/ajustes-estoque/perdas", "perda-0001", corpo("3")))
	expect(t, c.doChave("POST", "/v1/ajustes-estoque/perdas", "perda-0001", corpo("2")), 422)
	if s := saldo(t, c, b.loja, leite); s != "5" {
		t.Fatalf("a perda repetida ou recusada mexeu no saldo: %s", s)
	}

	s := h.sessaoMCP(t, c, "mcp:read", "mcp:write")
	regrasMCP(t, c, true, map[string]string{"estoque": "liberar"})
	args := corpo("1")
	args["idempotency_key"] = "perda-mcp-0001"
	for range 2 {
		if res, recusou := chamarOuRecusa(s, "registrar_perda_estoque", args); recusou {
			t.Fatalf("registrar_perda_estoque: %s", textoMCP(res))
		}
	}
	if s := saldo(t, c, b.loja, leite); s != "4" {
		t.Fatalf("a perda repetida pelo MCP baixou de novo: %s", s)
	}
	args["itens"] = corpo("2")["itens"]
	if res, recusou := chamarOuRecusa(s, "registrar_perda_estoque", args); !recusou {
		t.Fatalf("a mesma chave com outro conteúdo é recusada: %s", textoMCP(res))
	}
}

func TestResgateDePontosRepetidoEmiteUmVale(t *testing.T) {
	h := setup(t)
	c, _ := h.empresa("Resgate Repetido")
	x := montarVendas(t, c)
	ligarFidelidade(t, c, x.b.loja, map[string]any{"pontos_por_real": "10"})
	vendaPontos(t, c, x, "10", map[string]any{}) // 1560 pontos
	rota := "/v1/clientes/" + x.cliente + "/fidelidade/resgatar"
	corpo := func(pontos int) map[string]any { return map[string]any{"loja_id": x.b.loja, "pontos": pontos} }
	vales := func() int {
		return contar76(t, h, `SELECT count(*) FROM vales_compra WHERE origem = 'fidelidade' AND cliente_id = $1`, x.cliente)
	}

	r1 := c.doChave("POST", rota, "resgate-0001", corpo(100))
	repetida(t, r1, c.doChave("POST", rota, "resgate-0001", corpo(100)))
	expect(t, c.doChave("POST", rota, "resgate-0001", corpo(200)), 422)
	if vales() != 1 || saldoPontos(t, c, x.cliente) != 1460 {
		t.Fatalf("o resgate repetido emitiu outro vale: %d vales, saldo %d", vales(), saldoPontos(t, c, x.cliente))
	}

	// MCP: o agente pede, a pessoa aprova; os dois pedidos com a mesma chave emitem um vale só
	ag, _ := novoAgente(t, h, c, "Agente resgate repetido")
	args := map[string]any{"cliente_id": x.cliente, "loja_id": x.b.loja, "pontos": 100, "idempotency_key": "resgate-mcp-0001"}
	primeiro := pendenteDe(t, ag.chama("resgatar_pontos_fidelidade", args))
	segundo := pendenteDe(t, ag.chama("resgatar_pontos_fidelidade", args))
	aprovarPedidoMCP(t, c, primeiro)
	if segundo != primeiro {
		aprovarPedidoMCP(t, c, segundo)
	}
	if vales() != 2 || saldoPontos(t, c, x.cliente) != 1360 {
		t.Fatalf("a mesma chave pelo MCP emitiu outro vale: %d vales, saldo %d", vales(), saldoPontos(t, c, x.cliente))
	}
	conferirLivro(t, h, c, x.cliente)
}

func TestRegraDeConciliacaoRepetidaNaoDuplica(t *testing.T) {
	h := setup(t)
	c, _ := h.empresa("Regra Repetida")
	corpo := func(nome string) map[string]any {
		return map[string]any{"nome": nome, "acao": "baixar", "texto": "pix", "sentido": "entrada"}
	}
	regras := func() int { return len(lista(t, c, "/v1/financeiro/conciliacao/regras")) }

	r1 := c.doChave("POST", "/v1/financeiro/conciliacao/regras", "regra-0001", corpo("Pix"))
	repetida(t, r1, c.doChave("POST", "/v1/financeiro/conciliacao/regras", "regra-0001", corpo("Pix")))
	expect(t, c.doChave("POST", "/v1/financeiro/conciliacao/regras", "regra-0001", corpo("Outra")), 422)
	if n := regras(); n != 1 {
		t.Fatalf("a regra repetida foi duplicada: %d", n)
	}

	s := h.sessaoMCP(t, c, "mcp:read", "mcp:write")
	regrasMCP(t, c, true, map[string]string{"financeiro": "liberar"})
	args := corpo("Boleto")
	args["idempotency_key"] = "regra-mcp-0001"
	for range 2 {
		if res, recusou := chamarOuRecusa(s, "salvar_regra_conciliacao", args); recusou {
			t.Fatalf("salvar_regra_conciliacao: %s", textoMCP(res))
		}
	}
	if n := regras(); n != 2 {
		t.Fatalf("a regra repetida pelo MCP foi duplicada: %d", n)
	}
	args["nome"] = "Boleto 2"
	if res, recusou := chamarOuRecusa(s, "salvar_regra_conciliacao", args); !recusou {
		t.Fatalf("a mesma chave com outro conteúdo é recusada: %s", textoMCP(res))
	}
}

// FATOR-61C: 2 caixas a R$ 30,00 e 5 a R$ 15,00, gravadas 5 e 7 por quem não vê o custo. Com o linha_id cada linha fica com o seu:
// 5 × 30,00 + 7 × 15,00 = 255,00 (antes, 285,00).
func TestCompraLinhaMantemOCustoComQuantidadesTrocadas(t *testing.T) {
	s := montar58(t, "Linha Identificada")
	x := montarFator(t, s.x.admin, s.b, s.forn, "Pote Identificado", true)
	s.verCusto(t)
	id := x.criar(t)
	expect(t, s.x.admin.do("PUT", "/v1/compras-produtos/"+id, x.corpo("", x.linha("2", "30,00"), x.linha("5", "15,00"))), 200)
	ids := func() (out []string, custos []string) {
		r := s.x.admin.do("GET", "/v1/compras-produtos/"+id, nil)
		expect(t, r, 200)
		for _, l := range r.M()["itens"].([]any) {
			m := l.(map[string]any)
			out = append(out, m["linha_id"].(string))
			custos = append(custos, m["custo_unit"].(string))
		}
		return out, custos
	}
	linhas, _ := ids()
	if len(linhas) != 2 || linhas[0] == linhas[1] {
		t.Fatalf("cada linha tem a sua identidade: %v", linhas)
	}
	oculto := func(l ...map[string]any) map[string]any {
		m := x.corpo("", l...)
		m["parcelas"] = []map[string]any{{"vencimento": diaRelogio(0), "valor": ""}}
		return m
	}

	s.ocultarCusto(t)
	expect(t, s.x.admin.do("PUT", "/v1/compras-produtos/"+id, oculto(x.linha("5", "", "fator", "12", "linha_id", linhas[0]), x.linha("7", "", "fator", "12", "linha_id", linhas[1]))), 200)
	s.verCusto(t)
	x.confere(t, "5 e 7", id, "255.00", "144", "12", "12")
	if depois, custos := ids(); depois[0] != linhas[0] || depois[1] != linhas[1] || custos[0] != "30.00" || custos[1] != "15.00" {
		t.Fatalf("identidade e custo de cada linha: %v %v", depois, custos)
	}

	// fora de ordem e com as duas quantidades mudadas, também sem o fator (integração): o linha_id basta
	s.ocultarCusto(t)
	expect(t, s.x.admin.do("PUT", "/v1/compras-produtos/"+id, oculto(x.linha("3", "", "linha_id", linhas[1]), x.linha("4", "", "linha_id", linhas[0]))), 200)
	s.verCusto(t)
	x.confere(t, "fora de ordem", id, "165.00", "84", "12", "12")
	if depois, custos := ids(); depois[0] != linhas[1] || custos[0] != "15.00" || custos[1] != "30.00" {
		t.Fatalf("fora de ordem: %v %v", depois, custos)
	}

	// a identidade repetida (linha dividida) vale para uma linha só; a outra nasce com identidade nova
	expect(t, s.x.admin.do("PUT", "/v1/compras-produtos/"+id, x.corpo("", x.linha("1", "15,00", "linha_id", linhas[1]), x.linha("2", "15,00", "linha_id", linhas[1]))), 200)
	if depois, _ := ids(); depois[0] != linhas[1] || depois[1] == linhas[1] {
		t.Fatalf("linha dividida: %v", depois)
	}
}
