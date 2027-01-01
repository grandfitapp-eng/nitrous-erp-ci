package plataforma

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"nitrous/api/internal/platform/apperr"
	"nitrous/api/internal/platform/jobs"
)

// ---------- Detalhes de «Erros e desempenho» (CD-48): origem, versão, empresas afetadas, issue e pedido de correção ----------
// Tudo aqui complementa a lista de problemas (sentry.go), em rotas próprias: a tela base nunca espera por estas leituras. Cada
// fonte tem o próprio cache («último resultado bom» de guardado); 403 esconde só a coluna daquela fonte. Nada muda a rotina de
// alertas.

const (
	prazoComplementos = 8 * time.Second // quanto a resposta espera pelas leituras; o que passar disso fica para a próxima
	paralelosSentry   = 4
	guardadosSentry   = 300 // teto de entradas de cada cache
	diasDosErros      = 14
	pausaPadraoSentry = time.Minute
	pausaMaximaSentry = 10 * time.Minute
)

const (
	origemAPI       = "api"
	origemInterface = "interface"
	origemTarefas   = "tarefas"
)

type IssueLigada struct {
	Numero   int    `json:"numero"`
	URL      string `json:"url"`
	Situacao string `json:"situacao,omitempty" enum:"nova,em_construcao,em_producao,fechada" doc:"Vazio = não foi possível ler a issue no GitHub"`
}

type ProblemaErro struct {
	ProblemaSentry
	Origem   string       `json:"origem" enum:"api,interface,tarefas"`
	Versao   string       `json:"versao,omitempty" doc:"Versão em que o problema foi visto por último; ausente = não informada"`
	Empresas int          `json:"empresas,omitempty" doc:"Empresas com eventos deste problema; ausente = não informado"`
	Issue    *IssueLigada `json:"issue,omitempty"`
}

type ErrosProblemas struct {
	Configurado       bool           `json:"configurado"`
	Disponivel        bool           `json:"disponivel" doc:"Falso: o Sentry não respondeu; os problemas são os da última leitura"`
	Total             int            `json:"total" doc:"Problemas não resolvidos da origem escolhida"`
	Itens             []ProblemaErro `json:"itens"`
	VersaoVisivel     bool           `json:"versao_visivel" doc:"Falso: o token do Sentry não permite ler a versão"`
	EmpresasVisivel   bool           `json:"empresas_visivel" doc:"Falso: o token do Sentry não permite ler as empresas afetadas"`
	IssuesConfigurado bool           `json:"issues_configurado" doc:"Falso: falta NITROUS_GITHUB_ISSUES_TOKEN no servidor"`
	TarefasIncompleta bool           `json:"tarefas_incompleta" doc:"Verdadeiro: não foi possível separar os problemas de tarefas em segundo plano"`
}

type ErrosPorDia struct {
	Visivel    bool     `json:"visivel" doc:"Falso: sem configuração ou sem permissão no Sentry"`
	Disponivel bool     `json:"disponivel" doc:"Falso: o Sentry não respondeu; vem a última contagem"`
	Dias       []string `json:"dias" doc:"AAAA-MM-DD, em UTC"`
	API        []int    `json:"api"`
	Interface  []int    `json:"interface"`
}

type ProblemaDetalhe struct {
	ProblemaErro
	EmpresasNomes    []string   `json:"empresas_nomes"`
	EmpresasMais     bool       `json:"empresas_mais" doc:"Há mais empresas do que as listadas"`
	EventoDisponivel bool       `json:"evento_disponivel" doc:"Falso: não foi possível ler o último evento"`
	EventoEm         *time.Time `json:"evento_em,omitempty"`
	RequisicaoID     string     `json:"requisicao_id,omitempty"`
	Tarefa           string     `json:"tarefa,omitempty" doc:"Tarefa em segundo plano que registrou o erro"`
}

type ErroCorrecaoEntrada struct {
	Motivo string `json:"motivo" minLength:"10" maxLength:"300" doc:"Fica no registro de auditoria do console"`
}

// ---------- cache ----------

type valoresTag struct {
	valores []string // o visto por último primeiro
	mais    bool
}

type linhaTag struct {
	Value    string    `json:"value"`
	LastSeen time.Time `json:"lastSeen"`
}

type pontoSentry struct {
	dia string
	n   int
}

type eventoSentry struct {
	em   time.Time
	tags map[string]string
}

// memoriaErros é o que o Service guarda destas leituras.
type memoriaErros struct {
	mu      sync.Mutex
	vagas   chan struct{}
	pausa   time.Time // o Sentry pediu para esperar (429)
	tags    map[string]*guardado[valoresTag]
	tarefas map[string]*guardado[map[string]bool]
	porDia  map[string]*guardado[[]pontoSentry]
	eventos map[string]*guardado[eventoSentry]
}

func guardadoDe[T any](mu *sync.Mutex, m *map[string]*guardado[T], chave string) *guardado[T] {
	mu.Lock()
	defer mu.Unlock()
	g := (*m)[chave]
	if g == nil {
		if *m == nil || len(*m) >= guardadosSentry {
			*m = map[string]*guardado[T]{}
		}
		g = &guardado[T]{}
		(*m)[chave] = g
	}
	return g
}

func semPermissao(err error) bool {
	var recusa erroHTTPSentry
	return errors.As(err, &recusa) && int(recusa) == http.StatusForbidden
}

// sentryExtra é a leitura dos detalhes: respeita a pausa pedida pelo Sentry e limita quantas correm juntas.
func (s *Service) sentryExtra(ctx context.Context, caminho string, teto int64, out any) (http.Header, error) {
	m := &s.detalhesErros
	m.mu.Lock()
	if m.vagas == nil {
		m.vagas = make(chan struct{}, paralelosSentry)
	}
	vagas := m.vagas
	m.mu.Unlock()
	select {
	case vagas <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-vagas }()
	m.mu.Lock()
	pausa := m.pausa
	m.mu.Unlock()
	if s.Now().Before(pausa) {
		return nil, erroHTTPSentry(http.StatusTooManyRequests)
	}
	h, err := s.sentryGET(ctx, caminho, teto, out)
	var recusa erroHTTPSentry
	if errors.As(err, &recusa) && int(recusa) == http.StatusTooManyRequests {
		espera := pausaPadraoSentry
		if n, e := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After"))); e == nil && n > 0 {
			espera = min(time.Duration(n)*time.Second, pausaMaximaSentry)
		}
		m.mu.Lock()
		if ate := s.Now().Add(espera); ate.After(m.pausa) {
			m.pausa = ate
		}
		m.mu.Unlock()
	}
	return h, err
}

var idDeProblema = regexp.MustCompile(`^[0-9]{1,20}$`)

func (s *Service) caminhoDoProblema(id string) string {
	return "/api/0/organizations/" + url.PathEscape(s.cfg.SentryOrg) + "/issues/" + id
}

// valoresDaTag lê os valores de uma etiqueta de um problema («tenant_id», «release»). 404 = o problema não tem a etiqueta.
func (s *Service) valoresDaTag(ctx context.Context, id, etiqueta string) (valoresTag, error) {
	if !idDeProblema.MatchString(id) {
		return valoresTag{}, errors.New("problema do Sentry sem identificador")
	}
	var linhas []linhaTag
	h, err := s.sentryExtra(ctx, s.caminhoDoProblema(id)+"/tags/"+etiqueta+"/values/?sort=date", 2<<20, &linhas)
	var recusa erroHTTPSentry
	if errors.As(err, &recusa) && int(recusa) == http.StatusNotFound {
		return valoresTag{}, nil
	}
	if err != nil {
		return valoresTag{}, err
	}
	slices.SortStableFunc(linhas, func(a, b linhaTag) int { return b.LastSeen.Compare(a.LastSeen) })
	out := valoresTag{mais: proximaPagina.MatchString(h.Get("Link"))}
	for _, l := range linhas {
		if l.Value != "" {
			out.valores = append(out.valores, l.Value)
		}
	}
	return out, nil
}

func (s *Service) lerTag(ctx context.Context, id, etiqueta string) (valoresTag, error, bool) {
	g := guardadoDe(&s.detalhesErros.mu, &s.detalhesErros.tags, id+"/"+etiqueta)
	v, l, err := g.lerComErro(ctx, s.Now, validadeSentry, "Sentry "+etiqueta, func(c context.Context) (valoresTag, error) {
		return s.valoresDaTag(c, id, etiqueta)
	})
	return v, err, l.AtualizadoEm != nil
}

// empresasDe separa os identificadores de empresa dos demais valores.
func empresasDe(valores []string) (ids []uuid.UUID) {
	for _, v := range valores {
		if id, err := uuid.Parse(v); err == nil && id != uuid.Nil {
			ids = append(ids, id)
		}
	}
	return ids
}

var valorTecnico = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,80}$`)

// tecnico devolve o valor só se tiver cara de identificador; o resto (texto livre) não vai para a tela.
func tecnico(v string) string {
	if !valorTecnico.MatchString(v) {
		return ""
	}
	return v
}

// versaoCurta encurta o código de uma versão (SHA) para a tabela.
func versaoCurta(v string) string {
	if v = tecnico(v); len(v) == 40 && strings.Trim(v, "0123456789abcdef") == "" {
		return v[:7]
	}
	return v
}

// ---------- lista ----------

func (s *Service) problemasLidos(ctx context.Context) (todos []problemaDoProjeto, disponivel bool) {
	disponivel = true
	for _, p := range s.projetosSentry() {
		c := s.lerSentry(ctx, p)
		disponivel = disponivel && c.ok
		for _, i := range c.dados {
			todos = append(todos, problemaDoProjeto{p, i})
		}
	}
	maisNovosPrimeiro(todos)
	return todos, disponivel
}

func origemDe(x problemaDoProjeto, tarefas map[string]bool) string {
	switch {
	case tarefas[x.i.ShortID], x.i.IssueCategory == "cron", strings.HasPrefix(x.i.Title, "Cron failure"):
		return origemTarefas
	case strings.Contains(x.projeto, "web"):
		return origemInterface
	}
	return origemAPI
}

// codigosDeTarefas lê os problemas registrados por tarefas em segundo plano (etiqueta «consumidor»). incompleta = alguma leitura falhou.
func (s *Service) codigosDeTarefas(ctx context.Context) (codigos map[string]bool, incompleta bool) {
	codigos = map[string]bool{}
	for _, p := range s.projetosSentry() {
		g := guardadoDe(&s.detalhesErros.mu, &s.detalhesErros.tarefas, p)
		lidos, l, _ := g.lerComErro(ctx, s.Now, validadeSentry, "Sentry tarefas", func(c context.Context) (map[string]bool, error) {
			lista, _, err := s.buscarSentryCom(c, p, "is:unresolved has:consumidor", 1)
			if err != nil {
				return nil, err
			}
			m := make(map[string]bool, len(lista))
			for _, i := range lista {
				m[i.ShortID] = true
			}
			return m, nil
		})
		incompleta = incompleta || !l.Disponivel
		for c := range lidos {
			codigos[c] = true
		}
	}
	return codigos, incompleta
}

// ErrosProblemas é a lista de problemas da origem escolhida com a versão, as empresas afetadas e a issue de cada um.
func (s *Service) ErrosProblemas(ctx context.Context, origem string) (ErrosProblemas, error) {
	d, err := s.Dono(ctx)
	if err != nil {
		return ErrosProblemas{}, err
	}
	out := ErrosProblemas{Itens: []ProblemaErro{}, VersaoVisivel: true, EmpresasVisivel: true, IssuesConfigurado: s.gh.console.Configurado()}
	if len(s.faltando(s.projetosSentry())) > 0 {
		return out, nil
	}
	s.auditarLeitura(ctx, d, "erros")
	out.Configurado = true
	tarefas, incompleta := s.codigosDeTarefas(ctx)
	out.TarefasIncompleta = incompleta
	todos, disponivel := s.problemasLidos(ctx)
	out.Disponivel = disponivel
	var escolhidos []problemaDoProjeto
	for _, x := range todos {
		o := origemDe(x, tarefas)
		if origem == "" || origem == "todos" || origem == o {
			out.Total++
			if len(escolhidos) < problemasNaTela {
				escolhidos = append(escolhidos, x)
				out.Itens = append(out.Itens, ProblemaErro{ProblemaSentry: problemaDaTela(x.i), Origem: o})
			}
		}
	}
	s.complementar(ctx, escolhidos, &out)
	return out, nil
}

// complementar lê, em paralelo e com prazo, a versão, as empresas e a issue de cada linha. O que não chegar a tempo segue lendo e
// entra na próxima consulta.
func (s *Service) complementar(ctx context.Context, escolhidos []problemaDoProjeto, out *ErrosProblemas) {
	if len(escolhidos) == 0 {
		return
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	versoes, empresas := make([]string, len(escolhidos)), make([]int, len(escolhidos))
	var semVersao, semEmpresas bool
	var issues map[string]*IssueLigada
	leitura := context.WithoutCancel(ctx)
	paralelo := func(f func()) {
		wg.Add(1)
		jobs.Go(ctx, "console: detalhes do Sentry", func() {
			defer wg.Done()
			f()
		})
	}
	for k, x := range escolhidos {
		paralelo(func() {
			v, err, lida := s.lerTag(leitura, x.i.ID, "release")
			mu.Lock()
			defer mu.Unlock()
			if semPermissao(err) {
				semVersao = true
			} else if lida && len(v.valores) > 0 {
				versoes[k] = versaoCurta(v.valores[0])
			}
		})
		paralelo(func() {
			v, err, lida := s.lerTag(leitura, x.i.ID, "tenant_id")
			mu.Lock()
			defer mu.Unlock()
			if semPermissao(err) {
				semEmpresas = true
			} else if lida {
				empresas[k] = len(empresasDe(v.valores))
			}
		})
	}
	paralelo(func() {
		codigos := make([]string, len(escolhidos))
		for k, x := range escolhidos {
			codigos[k] = x.i.ShortID
		}
		lidas := s.issuesDosProblemas(leitura, codigos)
		mu.Lock()
		defer mu.Unlock()
		issues = lidas
	})
	fim := make(chan struct{})
	jobs.Go(ctx, "console: detalhes do Sentry", func() { wg.Wait(); close(fim) })
	select {
	case <-fim:
	case <-time.After(prazoComplementos):
	case <-ctx.Done():
	}
	mu.Lock()
	defer mu.Unlock()
	out.VersaoVisivel, out.EmpresasVisivel = !semVersao, !semEmpresas
	for k := range out.Itens {
		if !semVersao {
			out.Itens[k].Versao = versoes[k]
		}
		if !semEmpresas {
			out.Itens[k].Empresas = empresas[k]
		}
		out.Itens[k].Issue = issues[out.Itens[k].Codigo]
	}
}

// issuesDosProblemas devolve a issue registrada para cada código (plataforma_issues_vinculos) e a situação dela no GitHub.
func (s *Service) issuesDosProblemas(ctx context.Context, codigos []string) map[string]*IssueLigada {
	numeros := map[string]int{}
	err := s.db.SysTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT chave, numero FROM plataforma_issues_vinculos WHERE origem = 'sentry' AND numero IS NOT NULL AND chave = ANY($1)`, codigos)
		if err != nil {
			return err
		}
		var chave string
		var numero int
		_, err = pgx.ForEachRow(rows, []any{&chave, &numero}, func() error { numeros[chave] = numero; return nil })
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "console: issues dos problemas", "err", err)
		return nil
	}
	if len(numeros) == 0 {
		return nil
	}
	situacoes := map[int]string{}
	if s.gh.console.Configurado() {
		lista, _, _, _ := s.gh.console.Instantaneo(ctx)
		for _, i := range lista {
			situacoes[i.Numero] = classificarIssue(i).Situacao
		}
	}
	out := map[string]*IssueLigada{}
	for c, n := range numeros {
		l := &IssueLigada{Numero: n, Situacao: situacoes[n]}
		if repo := s.gh.console.Repo(); repo != "" {
			l.URL = "https://github.com/" + repo + "/issues/" + strconv.Itoa(n)
		}
		out[c] = l
	}
	return out
}

// problemaPorCodigo acha o problema na leitura em cache: um código qualquer não vira chamada ao Sentry.
func (s *Service) problemaPorCodigo(ctx context.Context, codigo string) (problemaDoProjeto, error) {
	if len(s.faltando(s.projetosSentry())) == 0 {
		todos, _ := s.problemasLidos(ctx)
		for _, x := range todos {
			if x.i.ShortID == codigo {
				return x, nil
			}
		}
	}
	return problemaDoProjeto{}, apperr.NotFound("Problema")
}

// ErroProblema é o detalhe de um problema: último evento (identificador da requisição), versão, empresas afetadas e issue.
func (s *Service) ErroProblema(ctx context.Context, codigo string) (ProblemaDetalhe, error) {
	d, err := s.Dono(ctx)
	if err != nil {
		return ProblemaDetalhe{}, err
	}
	x, err := s.problemaPorCodigo(ctx, codigo)
	if err != nil {
		return ProblemaDetalhe{}, err
	}
	s.auditarLeitura(ctx, d, "erros")
	tarefas, _ := s.codigosDeTarefas(ctx)
	out := ProblemaDetalhe{ProblemaErro: ProblemaErro{ProblemaSentry: problemaDaTela(x.i), Origem: origemDe(x, tarefas)}, EmpresasNomes: []string{}}
	if v, err, lida := s.lerTag(ctx, x.i.ID, "release"); lida && !semPermissao(err) && len(v.valores) > 0 {
		out.Versao = versaoCurta(v.valores[0])
	}
	if v, err, lida := s.lerTag(ctx, x.i.ID, "tenant_id"); lida && !semPermissao(err) {
		ids := empresasDe(v.valores)
		out.Empresas, out.EmpresasMais = len(ids), v.mais
		if len(ids) > 0 {
			if err := s.db.SysTx(ctx, func(tx pgx.Tx) error {
				rows, err := tx.Query(ctx, `SELECT nome FROM app_console_tenants() WHERE id = ANY($1) ORDER BY nome`, ids)
				if err != nil {
					return err
				}
				out.EmpresasNomes, err = pgx.CollectRows(rows, pgx.RowTo[string])
				return err
			}); err != nil {
				return ProblemaDetalhe{}, err
			}
		}
	}
	g := guardadoDe(&s.detalhesErros.mu, &s.detalhesErros.eventos, x.i.ID)
	ev, l, errEv := g.lerComErro(ctx, s.Now, validadeSentry, "Sentry último evento", func(c context.Context) (eventoSentry, error) {
		return s.ultimoEvento(c, x.i.ID)
	})
	if l.AtualizadoEm != nil && !semPermissao(errEv) {
		out.EventoDisponivel = true
		if !ev.em.IsZero() {
			em := ev.em
			out.EventoEm = &em
		}
		out.RequisicaoID, out.Tarefa = tecnico(ev.tags["request_id"]), tecnico(ev.tags["consumidor"])
	}
	out.Issue = s.issuesDosProblemas(ctx, []string{codigo})[codigo]
	return out, nil
}

func (s *Service) ultimoEvento(ctx context.Context, id string) (eventoSentry, error) {
	if !idDeProblema.MatchString(id) {
		return eventoSentry{}, errors.New("problema do Sentry sem identificador")
	}
	var ev struct {
		DateCreated time.Time `json:"dateCreated"`
		Tags        []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"tags"`
	}
	if _, err := s.sentryExtra(ctx, s.caminhoDoProblema(id)+"/events/latest/", 4<<20, &ev); err != nil {
		return eventoSentry{}, err
	}
	out := eventoSentry{em: ev.DateCreated, tags: map[string]string{}}
	for _, t := range ev.Tags {
		out.tags[t.Key] = t.Value
	}
	return out, nil
}

// ---------- erros por dia ----------

// ErrosPorDia conta os eventos que o Sentry recebeu em cada um dos últimos 14 dias, por projeto.
func (s *Service) ErrosPorDia(ctx context.Context) (ErrosPorDia, error) {
	if _, err := s.Dono(ctx); err != nil {
		return ErrosPorDia{}, err
	}
	out := ErrosPorDia{Dias: []string{}, API: []int{}, Interface: []int{}}
	projetos := s.projetosSentry()
	if len(s.faltando(projetos)) > 0 {
		return out, nil
	}
	hoje := s.Now().UTC().Truncate(24 * time.Hour)
	inicio := hoje.AddDate(0, 0, 1-diasDosErros)
	api, web := map[string]int{}, map[string]int{}
	temWeb := false
	out.Visivel, out.Disponivel = true, true
	var lidos int
	for _, p := range projetos {
		g := guardadoDe(&s.detalhesErros.mu, &s.detalhesErros.porDia, p)
		pontos, l, err := g.lerComErro(ctx, s.Now, validadeSentry, "Sentry eventos por dia", func(c context.Context) ([]pontoSentry, error) {
			var bruto [][]float64 // [[instante em segundos, quantidade], …]
			if _, err := s.sentryExtra(c, s.caminhoDoProjeto(p)+"/stats/?stat=received&resolution=1d&since="+strconv.FormatInt(inicio.Unix(), 10)+
				"&until="+strconv.FormatInt(s.Now().Unix(), 10), 1<<20, &bruto); err != nil {
				return nil, err
			}
			out := make([]pontoSentry, 0, len(bruto))
			for _, b := range bruto {
				if len(b) == 2 {
					out = append(out, pontoSentry{time.Unix(int64(b[0]), 0).UTC().Format(time.DateOnly), int(b[1])})
				}
			}
			return out, nil
		})
		if semPermissao(err) {
			out.Visivel = false
			return ErrosPorDia{Dias: []string{}, API: []int{}, Interface: []int{}}, nil
		}
		out.Disponivel = out.Disponivel && l.Disponivel
		if l.AtualizadoEm == nil {
			continue
		}
		lidos++
		destino := api
		if strings.Contains(p, "web") {
			destino, temWeb = web, true
		}
		for _, pt := range pontos {
			destino[pt.dia] += pt.n
		}
	}
	if lidos == 0 {
		return out, nil
	}
	for k := range diasDosErros {
		dia := inicio.AddDate(0, 0, k).Format(time.DateOnly)
		out.Dias = append(out.Dias, dia)
		out.API = append(out.API, api[dia])
		if temWeb {
			out.Interface = append(out.Interface, web[dia])
		}
	}
	return out, nil
}

// ---------- pedir correção ----------

// PedirCorrecao abre a issue do problema (uma só por problema, a mesma da regra automática) e registra na auditoria.
func (s *Service) PedirCorrecao(ctx context.Context, codigo string, in ErroCorrecaoEntrada) (IssueCriada, error) {
	d, err := s.Dono(ctx)
	if err != nil {
		return IssueCriada{}, err
	}
	motivo, err := motivoObrigatorio(in.Motivo)
	if err != nil {
		return IssueCriada{}, err
	}
	x, err := s.problemaPorCodigo(ctx, codigo)
	if err != nil {
		return IssueCriada{}, err
	}
	// título sem o texto do erro, que pode citar pessoas (o mesmo do aviso e da regra automática)
	numero, err := s.abrirIssue(ctx, pedidoDeIssue{origem: "sentry", chave: x.i.ShortID, titulo: avisoDoProblema(x.projeto, x.i).Titulo,
		corpo: corpoDoSentry("Correção pedida na tela «Erros e desempenho» do console do dono.", x.projeto, x.i), link: linkDoSentry(x.i),
		etiquetas: []string{"bug", "sentry"},
		aoSalvar: func(tx pgx.Tx, n int) error {
			return s.auditarTx(ctx, tx, d, Acao{Nome: "issue.abrir", AlvoTipo: "issue", AlvoNome: "nº " + strconv.Itoa(n), Motivo: motivo,
				Dados: map[string]any{"numero": n, "problema": x.i.ShortID}})
		}})
	if err != nil {
		return IssueCriada{}, err
	}
	return IssueCriada{Numero: numero, URL: "https://github.com/" + s.gh.console.Repo() + "/issues/" + strconv.Itoa(numero)}, nil
}
