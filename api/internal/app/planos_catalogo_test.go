package app_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// SAAS-01A: catálogo de planos (preço, limites, serviços), ciclo de vida, contrato congelado e a passagem das empresas existentes.

// planoLido é o que app_plano_empresa() devolve para uma empresa, direto do banco.
func planoLido(t *testing.T, banco *sql.DB, id uuid.UUID) string {
	t.Helper()
	ctx := context.Background()
	tx, err := banco.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.tenant_id', $1, true)`, id.String()); err != nil {
		t.Fatal(err)
	}
	var s string
	if err := tx.QueryRowContext(ctx, `SELECT concat_ws('|', p.situacao, p.plano, p.plano_nome, coalesce(p.teste_ate::text, '-'), coalesce(p.max_usuarios::text, '-'),
		coalesce(p.max_lojas::text, '-'), p.modulos::text, p.cobranca_status, t.sem_limites::text) FROM app_plano_empresa() p, tenants t WHERE t.id = app_tenant()`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCatalogoMigracaoMantemAsEmpresas(t *testing.T) {
	ctx := context.Background()
	banco, provedor := bancoNaVersao(t, "saas01a", 2609)
	isenta, normal, emTeste := uuid.New(), uuid.New(), uuid.New()
	executar := func(q string, args ...any) {
		t.Helper()
		if _, err := banco.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	executar(`INSERT INTO plataforma_planos (codigo, nome, max_lojas, modulos) VALUES ('sob_medida', 'Sob medida', 2, '{vendas,estoque}')`)
	executar(`INSERT INTO tenants (id, nome, situacao, plano, sem_limites) VALUES ($1, 'Isenta', 'ativa', 'essencial', true)`, isenta)
	executar(`INSERT INTO tenants (id, nome, situacao, plano) VALUES ($1, 'Normal', 'ativa', 'pro')`, normal)
	executar(`INSERT INTO tenants (id, nome, situacao, plano, teste_ate) VALUES ($1, 'Em teste', 'teste', 'sob_medida', now() + interval '10 days')`, emTeste)
	executar(`INSERT INTO plataforma_config (chave, valor) VALUES ('custos', '{"fixos":[],"usd_brl":5,"gb_brl":0,"mensagem_brl":0,"planos_brl":{"essencial":99.9,"pro":150,"plus":0,"sumido":7}}')
		ON CONFLICT (chave) DO UPDATE SET valor = EXCLUDED.valor`)
	antes := map[uuid.UUID]string{}
	for _, id := range []uuid.UUID{isenta, normal, emTeste} {
		antes[id] = planoLido(t, banco, id)
	}

	if _, err := provedor.Up(ctx); err != nil {
		t.Fatal(err)
	}

	for id, a := range antes {
		if d := planoLido(t, banco, id); d != a {
			t.Fatalf("a migration mudou o plano da empresa:\n antes  %s\n depois %s", a, d)
		}
	}
	var precos, servicos string
	if err := banco.QueryRowContext(ctx, `SELECT string_agg(codigo || '=' || coalesce(preco_mensal::text, '-') || ':' || todos_servicos::text, ' ' ORDER BY codigo) FROM plataforma_planos`).Scan(&precos); err != nil {
		t.Fatal(err)
	}
	if precos != "essencial=99.9:true plus=-:true pro=150:true sob_medida=-:false" {
		t.Fatalf("preços e serviços migrados: %s", precos)
	}
	if err := banco.QueryRowContext(ctx, `SELECT count(*)::text || ':' || count(preco_mensal)::text || ':' || (SELECT count(*) FROM plataforma_contratos)::text FROM plataforma_servicos`).Scan(&servicos); err != nil {
		t.Fatal(err)
	}
	if servicos != "8:0:0" {
		t.Fatalf("serviços sem preço e nenhum contrato: %s", servicos)
	}
}

func TestCatalogoMigracaoComCustosMalFormados(t *testing.T) {
	ctx := context.Background()
	for _, valor := range []string{`isto não é json`, `{"planos_brl":[1,2]}`, `{"planos_brl":{"essencial":"cem","pro":-1,"plus":1e30}}`, `[]`} {
		banco, provedor := bancoNaVersao(t, "saas01b", 2609)
		if _, err := banco.ExecContext(ctx, `INSERT INTO plataforma_config (chave, valor) VALUES ('custos', $1) ON CONFLICT (chave) DO UPDATE SET valor = EXCLUDED.valor`, valor); err != nil {
			t.Fatal(err)
		}
		if _, err := provedor.Up(ctx); err != nil {
			t.Fatalf("%s: %v", valor, err)
		}
		var n int
		if err := banco.QueryRowContext(ctx, `SELECT count(preco_mensal)::int FROM plataforma_planos`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: %d preços %v", valor, n, err)
		}
	}
}

// limpaCatalogo devolve planos, serviços e contratos ao estado de fábrica (o banco de teste é compartilhado).
func limpaCatalogo(t *testing.T, h *harness) {
	t.Helper()
	restaurar := func() {
		for _, q := range []string{
			`DELETE FROM plataforma_contratos`,
			`UPDATE tenants SET plano = 'essencial' WHERE plano NOT IN ('essencial', 'pro', 'plus')`,
			`DELETE FROM plataforma_planos WHERE codigo NOT IN ('essencial', 'pro', 'plus')`,
			`UPDATE plataforma_planos SET nome = initcap(codigo), ativo = true, preco_mensal = NULL, preco_anual = NULL, todos_servicos = true, modulos = '{}', destaque = false,
				max_usuarios = CASE codigo WHEN 'essencial' THEN 3 WHEN 'pro' THEN 10 END, max_lojas = CASE codigo WHEN 'essencial' THEN 1 WHEN 'pro' THEN 3 END,
				max_notas_mes = NULL, max_mensagens_mes = NULL, max_ia_brl_mes = NULL, max_armazenamento_bytes = NULL`,
			`DELETE FROM plataforma_servicos WHERE codigo LIKE 'teste_%'`,
			`UPDATE plataforma_servicos SET ativo = true, preco_mensal = NULL`,
		} {
			execSys(t, h, q)
		}
	}
	restaurar()
	t.Cleanup(restaurar)
}

// donoDoCatalogo é o dono com o segredo do autenticador e o relógio do iam, para gerar códigos novos (cada um vale uma vez).
func donoDoCatalogo(t *testing.T, h *harness) (*client, func() string) {
	t.Helper()
	avancar := relogioDe(h)
	dono := cadastroComEmail(t, h, "Empresa do Dono", emailDono)
	segredo, _ := ligarDuasEtapas(t, h, dono)
	return dono, func() string {
		avancar(1)
		return codigoAgora(t, h, segredo)
	}
}

type catalogoLido struct {
	Itens []struct {
		Codigo        string   `json:"codigo"`
		Nome          string   `json:"nome"`
		PrecoMensal   *string  `json:"preco_mensal"`
		MaxUsuarios   *int     `json:"max_usuarios"`
		MaxNotasMes   *int     `json:"max_notas_mes"`
		Modulos       []string `json:"modulos"`
		TodosServicos bool     `json:"todos_servicos"`
		Ativo         bool     `json:"ativo"`
		Empresas      int      `json:"empresas"`
		Contratos     int      `json:"contratos_antigos"`
	} `json:"itens"`
}

func planoCorpo(nome, motivo string, usuarios int, preco string, extra map[string]any) map[string]any {
	comercial := map[string]any{"preco_mensal": preco, "destaque": false, "visivel_cadastro": true, "todos_servicos": true}
	for k, v := range extra {
		comercial[k] = v
	}
	m := map[string]any{"nome": nome, "max_usuarios": usuarios, "max_lojas": 5, "ativo": true, "motivo": motivo, "comercial": comercial}
	if todos, ok := extra["modulos"]; ok {
		delete(comercial, "modulos")
		m["modulos"], comercial["todos_servicos"] = todos, false
	}
	return m
}

func TestCatalogoCicloDoPlanoETransferencia(t *testing.T) {
	h := setupConsole(t)
	limpaCatalogo(t, h)
	dono, codigo := donoDoCatalogo(t, h)
	motivo := "ajuste do catálogo para o teste"
	m := map[string]any{"motivo": motivo}
	put := func(cod string, corpo map[string]any) resp {
		return dono.do("PUT", "/v1/plataforma/planos/"+cod, corpo)
	}

	expect(t, put("rede", planoCorpo("Rede", motivo, 20, "199,90", nil)), 200)
	expect(t, put("rede2", planoCorpo("REDE", motivo, 20, "1", nil)), 422) // nome repetido
	expect(t, put("rede", planoCorpo("Rede", motivo, 20, "-1", nil)), 422)
	expect(t, put("rede", planoCorpo("Rede", motivo, 20, "1,999", nil)), 422)
	// SPED depende do Fiscal
	r := put("rede", planoCorpo("Rede", motivo, 20, "199,90", map[string]any{"modulos": []string{"contabilidade_sped"}}))
	expect(t, r, 422)
	if !strings.Contains(string(r.Body), "Fiscal") {
		t.Fatalf("dependência não explicada: %s", r.Body)
	}
	expect(t, put("rede", planoCorpo("Rede", motivo, 20, "199,90", map[string]any{"modulos": []string{"inexistente"}})), 422)
	expect(t, put("rede", planoCorpo("Rede", motivo, 20, "199,90", map[string]any{"modulos": []string{"fiscal", "contabilidade_sped"}, "max_notas_mes": 500})), 200)

	// duplicar: mesmos limites e serviços, sem empresas
	expect(t, dono.do("POST", "/v1/plataforma/planos/rede/duplicar", map[string]any{"codigo": "rede", "nome": "Outra", "motivo": motivo}), 422)
	expect(t, dono.do("POST", "/v1/plataforma/planos/rede/duplicar", map[string]any{"codigo": "rede_b", "nome": "rede", "motivo": motivo}), 422)
	var cat catalogoLido
	r = dono.do("POST", "/v1/plataforma/planos/rede/duplicar", map[string]any{"codigo": "rede_b", "nome": "Rede B", "motivo": motivo})
	expect(t, r, 200)
	r.JSON(&cat)
	for _, p := range cat.Itens {
		if p.Codigo == "rede_b" && (p.PrecoMensal == nil || *p.PrecoMensal != "199.90" || p.MaxNotasMes == nil || *p.MaxNotasMes != 500 || p.TodosServicos ||
			!slices.Equal(p.Modulos, []string{"fiscal", "contabilidade_sped"}) || p.Empresas != 0) {
			t.Fatalf("cópia: %+v", p)
		}
	}

	// arquivar e reativar; o plano dos cadastros novos não sai
	expect(t, dono.do("POST", "/v1/plataforma/planos/rede_b/arquivar", m), 200)
	expect(t, dono.do("POST", "/v1/plataforma/planos/rede_b/arquivar", m), 409)
	expect(t, dono.do("POST", "/v1/plataforma/planos/rede_b/reativar", m), 200)
	expect(t, dono.do("POST", "/v1/plataforma/planos/essencial/arquivar", m), 409)
	expect(t, dono.do("POST", "/v1/plataforma/planos/essencial/excluir", map[string]any{"codigo": "000000", "motivo": motivo}), 409)

	// excluir sem empresas
	expect(t, dono.do("POST", "/v1/plataforma/planos/rede_b/excluir", map[string]any{"codigo": codigo(), "motivo": motivo}), 200)

	// excluir com empresas: destino obrigatório, redução confirmada, código certo e de uso único
	c, _ := h.empresa("Empresa Na Rede")
	h.empresa("Empresa Isenta Na Rede")
	tid, tidIsenta := tenantPorNome(t, h, "Empresa Na Rede"), tenantPorNome(t, h, "Empresa Isenta Na Rede")
	seTenant(t, h, tid, `UPDATE tenants SET plano = 'rede', situacao = 'ativa' WHERE id = $1`)
	seTenant(t, h, tidIsenta, `UPDATE tenants SET plano = 'rede', sem_limites = true WHERE id = $1`)
	var testeAte string
	if err := h.db.Sys.QueryRow(context.Background(), `SELECT teste_ate::text FROM tenants WHERE id = $1`, tidIsenta).Scan(&testeAte); err != nil {
		t.Fatal(err)
	}

	var previa struct {
		Total      int `json:"total"`
		ComReducao int `json:"com_reducao"`
		Empresas   []struct {
			Nome          string   `json:"nome"`
			Isenta        bool     `json:"isenta"`
			PerdeLimites  []string `json:"perde_limites"`
			PerdeServicos []string `json:"perde_servicos"`
		} `json:"empresas"`
	}
	r = dono.do("POST", "/v1/plataforma/planos/rede/previa", map[string]any{"acao": "excluir", "destino": "essencial"})
	expect(t, r, 200)
	r.JSON(&previa)
	if previa.Total != 2 || previa.ComReducao != 1 {
		t.Fatalf("prévia: %s", r.Body)
	}
	for _, e := range previa.Empresas {
		if e.Isenta && len(e.PerdeLimites) != 0 || !e.Isenta && !slices.Contains(e.PerdeLimites, "usuarios") {
			t.Fatalf("prévia por empresa: %s", r.Body)
		}
	}

	excluir := func(extra map[string]any) resp {
		corpo := map[string]any{"codigo": "000000", "motivo": motivo}
		for k, v := range extra {
			corpo[k] = v
		}
		return dono.do("POST", "/v1/plataforma/planos/rede/excluir", corpo)
	}
	expect(t, excluir(nil), 422)                                                             // sem destino
	expect(t, excluir(map[string]any{"destino": "rede"}), 422)                               // o próprio
	expect(t, excluir(map[string]any{"destino": "essencial"}), 422)                          // reduz limites
	expect(t, excluir(map[string]any{"destino": "essencial", "aceitar_reducao": true}), 422) // código errado
	bom := codigo()
	expect(t, excluir(map[string]any{"destino": "essencial", "aceitar_reducao": true, "codigo": bom}), 200)

	var plano, situacao, depois string
	var sem bool
	if err := h.db.Sys.QueryRow(context.Background(), `SELECT plano, situacao, teste_ate::text, sem_limites FROM tenants WHERE id = $1`, tidIsenta).Scan(&plano, &situacao, &depois, &sem); err != nil {
		t.Fatal(err)
	}
	if plano != "essencial" || situacao != "teste" || depois != testeAte || !sem {
		t.Fatalf("a transferência muda só o plano: %s %s %s %v", plano, situacao, depois, sem)
	}
	var e struct {
		Plano       string `json:"plano"`
		MaxUsuarios *int   `json:"max_usuarios"`
	}
	c.do("GET", "/v1/conta/plano", nil).JSON(&e)
	if e.Plano != "essencial" || e.MaxUsuarios == nil || *e.MaxUsuarios != 3 {
		t.Fatalf("empresa transferida: %+v", e)
	}
	// o código já usado não exclui de novo
	expect(t, put("outro", planoCorpo("Outro", motivo, 2, "5", nil)), 200)
	r = dono.do("POST", "/v1/plataforma/planos/outro/excluir", map[string]any{"codigo": bom, "motivo": motivo})
	expect(t, r, 422)

	var n int
	if err := h.db.Sys.QueryRow(context.Background(), `SELECT count(*) FROM plataforma_auditoria WHERE (acao = 'plano.excluir' AND alvo_nome = 'rede') OR (acao = 'empresa.mudar_plano' AND empresa_id IN ($1, $2))`, tid, tidIsenta).Scan(&n); err != nil || n != 3 {
		t.Fatalf("auditoria da exclusão: %d %v", n, err)
	}
}

func TestCatalogoSomenteNovosContratos(t *testing.T) {
	h := setupConsole(t)
	limpaCatalogo(t, h)
	dono := donoComDuasEtapas(t, h)
	motivo := "mudança de preço e de limite"
	expect(t, dono.do("PUT", "/v1/plataforma/planos/rede", planoCorpo("Rede", motivo, 20, "100", nil)), 200)
	antiga, _ := h.empresa("Empresa Antiga Contrato")
	tAntiga := tenantPorNome(t, h, "Empresa Antiga Contrato")
	seTenant(t, h, tAntiga, `UPDATE tenants SET plano = 'rede', situacao = 'ativa' WHERE id = $1`)

	corpo := planoCorpo("Rede", motivo, 5, "300", map[string]any{"modulos": []string{"fiscal"}})
	corpo["aplicar"] = "novos"
	expect(t, dono.do("PUT", "/v1/plataforma/planos/rede", corpo), 200)
	nova, _ := h.empresa("Empresa Nova Contrato")
	tNova := tenantPorNome(t, h, "Empresa Nova Contrato")
	seTenant(t, h, tNova, `UPDATE tenants SET plano = 'rede', situacao = 'ativa' WHERE id = $1`)

	var e struct {
		MaxUsuarios *int     `json:"max_usuarios"`
		Modulos     []string `json:"modulos"`
	}
	ler := func(c *client) (int, []string) {
		t.Helper()
		e.MaxUsuarios, e.Modulos = nil, nil
		c.do("GET", "/v1/conta/plano", nil).JSON(&e)
		if e.MaxUsuarios == nil {
			t.Fatal("sem limite de usuários")
		}
		return *e.MaxUsuarios, e.Modulos
	}
	if n, m := ler(antiga); n != 20 || len(m) != 0 {
		t.Fatalf("a antiga mantém: %d %v", n, m)
	}
	if n, m := ler(nova); n != 5 || !slices.Equal(m, []string{"fiscal"}) {
		t.Fatalf("a nova recebe o atual: %d %v", n, m)
	}
	// a receita da empresa antiga segue o preço que ela mantém
	var custos struct {
		Empresas []struct {
			Empresa    string  `json:"empresa"`
			ReceitaBRL float64 `json:"receita_brl"`
		} `json:"empresas"`
	}
	r := dono.do("GET", "/v1/plataforma/custos", nil)
	expect(t, r, 200)
	r.JSON(&custos)
	achadas := 0
	for _, x := range custos.Empresas {
		quer := map[string]float64{"Empresa Antiga Contrato": 100, "Empresa Nova Contrato": 300}[x.Empresa]
		if quer != 0 {
			achadas++
			if x.ReceitaBRL != quer {
				t.Fatalf("receita de %s: %v", x.Empresa, x.ReceitaBRL)
			}
		}
	}
	if achadas != 2 {
		t.Fatalf("custos: %s", r.Body)
	}

	// salvar sem dizer a quem aplicar não desfaz o que a antiga mantém
	legado := map[string]any{"nome": "Rede renomeada", "max_usuarios": 5, "max_lojas": 5, "modulos": []string{"fiscal"}, "ativo": true, "motivo": motivo}
	expect(t, dono.do("PUT", "/v1/plataforma/planos/rede", legado), 200)
	if n, _ := ler(antiga); n != 20 {
		t.Fatalf("condições anteriores perdidas: %d", n)
	}
	var cat catalogoLido
	dono.do("GET", "/v1/plataforma/planos", nil).JSON(&cat)
	for _, p := range cat.Itens {
		if p.Codigo == "rede" && (p.Contratos != 1 || p.Empresas != 2 || p.PrecoMensal == nil || *p.PrecoMensal != "300.00" || p.TodosServicos) {
			t.Fatalf("o salvar antigo mantém preço e serviços: %+v", p)
		}
	}
	// «todos» alcança também quem mantinha
	corpo["aplicar"] = "todos"
	expect(t, dono.do("PUT", "/v1/plataforma/planos/rede", corpo), 200)
	if n, _ := ler(antiga); n != 5 {
		t.Fatalf("«todos» não alcançou: %d", n)
	}
	// mudar o plano da empresa esquece as condições anteriores
	corpo = planoCorpo("Rede", motivo, 7, "300", nil)
	corpo["aplicar"] = "novos"
	expect(t, dono.do("PUT", "/v1/plataforma/planos/rede", corpo), 200)
	expect(t, dono.do("POST", "/v1/plataforma/empresas/"+tAntiga.String()+"/acoes", map[string]any{"acao": "mudar_plano", "plano": "pro", "motivo": motivo}), 200)
	var n int
	if err := h.db.Sys.QueryRow(context.Background(), `SELECT count(*) FROM plataforma_contratos WHERE empresa_id = $1`, tAntiga).Scan(&n); err != nil || n != 0 {
		t.Fatalf("contrato da empresa que mudou de plano: %d %v", n, err)
	}
}

func TestCatalogoServicosESoDoDono(t *testing.T) {
	h := setupConsole(t)
	limpaCatalogo(t, h)
	dono := donoComDuasEtapas(t, h)
	comum, _ := h.empresa("Empresa Sem Console Catalogo")
	motivo := "serviços do catálogo no teste"
	servico := func(nome string, depende ...string) map[string]any {
		return map[string]any{"nome": nome, "ativo": true, "preco_mensal": "29,90", "depende": depende, "motivo": motivo}
	}
	for _, x := range []struct {
		metodo, rota string
		corpo        map[string]any
	}{
		{"GET", "/v1/plataforma/servicos", nil},
		{"PUT", "/v1/plataforma/servicos/teste_a", servico("Teste A")},
		{"POST", "/v1/plataforma/planos/pro/previa", map[string]any{"acao": "salvar"}},
		{"POST", "/v1/plataforma/planos/pro/duplicar", map[string]any{"codigo": "copia", "nome": "Cópia", "motivo": motivo}},
		{"POST", "/v1/plataforma/planos/pro/arquivar", map[string]any{"motivo": motivo}},
		{"POST", "/v1/plataforma/planos/pro/reativar", map[string]any{"motivo": motivo}},
		{"POST", "/v1/plataforma/planos/pro/excluir", map[string]any{"codigo": "000000", "motivo": motivo}},
	} {
		expect(t, comum.do(x.metodo, x.rota, x.corpo), 404)
	}

	expect(t, dono.do("PUT", "/v1/plataforma/servicos/teste_a", servico("Teste A")), 200)
	expect(t, dono.do("PUT", "/v1/plataforma/servicos/teste_b", servico("Teste B", "teste_a")), 200)
	expect(t, dono.do("PUT", "/v1/plataforma/servicos/teste_a", servico("Teste A", "teste_b")), 422) // ciclo
	expect(t, dono.do("PUT", "/v1/plataforma/servicos/teste_b", servico("teste a", "teste_a")), 422) // nome repetido
	expect(t, dono.do("PUT", "/v1/plataforma/servicos/teste_b", servico("Teste B", "nao_existe")), 422)
	arquivar := servico("Teste A")
	arquivar["ativo"] = false
	expect(t, dono.do("PUT", "/v1/plataforma/servicos/teste_a", arquivar), 409) // teste_b depende dele
	// um plano com lista própria não pode ficar sem a dependência nova
	expect(t, dono.do("PUT", "/v1/plataforma/planos/rede", planoCorpo("Rede", motivo, 5, "1", map[string]any{"modulos": []string{"marketing"}})), 200)
	expect(t, dono.do("PUT", "/v1/plataforma/servicos/marketing", servico("Marketing", "whatsapp")), 409)

	var cat struct {
		Itens []struct {
			Codigo      string   `json:"codigo"`
			PrecoMensal *string  `json:"preco_mensal"`
			Planos      []string `json:"planos"`
		} `json:"itens"`
	}
	r := dono.do("GET", "/v1/plataforma/servicos", nil)
	expect(t, r, 200)
	r.JSON(&cat)
	for _, s := range cat.Itens {
		if s.Codigo == "marketing" && !slices.Contains(s.Planos, "rede") || s.Codigo == "fiscal" && slices.Contains(s.Planos, "rede") ||
			s.Codigo == "teste_a" && (s.PrecoMensal == nil || *s.PrecoMensal != "29.90") {
			t.Fatalf("serviços: %s", r.Body)
		}
	}
	var n int
	if err := h.db.Sys.QueryRow(context.Background(), `SELECT count(*) FROM plataforma_auditoria WHERE acao = 'servico.salvar'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("auditoria dos serviços: %d %v", n, err)
	}
}

// Excluir um plano e atribuí-lo ao mesmo tempo: nunca sobra empresa sem plano nem erro interno.
func TestCatalogoExcluirEAtribuirAoMesmoTempo(t *testing.T) {
	h := setupConsole(t)
	limpaCatalogo(t, h)
	dono, codigo := donoDoCatalogo(t, h)
	motivo := "exclusão concorrente no teste"
	h.empresa("Empresa Concorrente")
	tid := tenantPorNome(t, h, "Empresa Concorrente")
	expect(t, dono.do("PUT", "/v1/plataforma/planos/rede", planoCorpo("Rede", motivo, 5, "1", nil)), 200)
	cod := codigo()
	var wg sync.WaitGroup
	var excluiu, atribuiu resp
	wg.Add(2)
	go func() {
		defer wg.Done()
		excluiu = dono.do("POST", "/v1/plataforma/planos/rede/excluir", map[string]any{"codigo": cod, "destino": "plus", "aceitar_reducao": true, "motivo": motivo})
	}()
	go func() {
		defer wg.Done()
		atribuiu = dono.do("POST", "/v1/plataforma/empresas/"+tid.String()+"/acoes", map[string]any{"acao": "mudar_plano", "plano": "rede", "motivo": motivo})
	}()
	wg.Wait()
	if excluiu.Status >= 500 || atribuiu.Status >= 500 {
		t.Fatalf("erro interno: %d %s / %d %s", excluiu.Status, excluiu.Body, atribuiu.Status, atribuiu.Body)
	}
	var orfas int
	if err := h.db.Sys.QueryRow(context.Background(), `SELECT count(*) FROM tenants t LEFT JOIN plataforma_planos p ON p.codigo = t.plano WHERE p.codigo IS NULL`).Scan(&orfas); err != nil || orfas != 0 {
		t.Fatalf("empresas sem plano: %d %v", orfas, err)
	}
}
