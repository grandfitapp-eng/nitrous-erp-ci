package mensalidades

// Rotas de «Meu plano» (SAAS-07). Este arquivo é do pacote 72B: só transporte, permissão e idempotência; as regras ficam em conta.go.

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"nitrous/api/internal/platform/acesso"
	"nitrous/api/internal/platform/httpapi"
	"nitrous/api/internal/platform/idempotencia"
	"nitrous/api/internal/platform/perms"
)

type contaOut struct{ Body ContaAssinatura }

// Register publica as rotas da empresa. As gravações valem também em somente consulta (quem está em atraso precisa contratar,
// cancelar e retomar) e são fechadas ao acesso de suporte, que só lê as consultas da lista de httpapi/suporte.go.
func (s *Service) Register(api huma.API) {
	tags := []string{"Conta"}
	op := func(id, metodo, caminho, resumo string) huma.Operation {
		return huma.Operation{OperationID: id, Method: metodo, Path: caminho, Summary: resumo, Tags: tags, Security: httpapi.Bearer}
	}
	// gravacao: passa pela somente consulta e declara a permissão (com a cobrança desligada o service responde 409 antes de consultá-la).
	gravacao := func(id, metodo, caminho, resumo string) huma.Operation {
		o := httpapi.SemGuardaPlano(op(id, metodo, caminho, resumo))
		o.Metadata = acesso.Declarar(o.Metadata, permAssinatura)
		return o
	}

	huma.Register(api, op("conta-assinatura", http.MethodGet, "/conta/assinatura", "Situação da assinatura do Nitrous (SAAS-07)"),
		func(ctx context.Context, _ *httpapi.Empty) (*contaOut, error) {
			o, err := s.Conta(ctx)
			return &contaOut{o}, httpapi.Err(ctx, err)
		})
	huma.Register(api, op("listar-faturas-assinatura", http.MethodGet, "/conta/assinatura/faturas", "Faturas da assinatura do Nitrous; ordena por vencimento, valor ou estado"),
		func(ctx context.Context, in *struct{ httpapi.ListParams }) (*httpapi.PageOutput[FaturaMensalidade], error) {
			p, err := s.Faturas(ctx, in.ListParams)
			return &httpapi.PageOutput[FaturaMensalidade]{Body: p}, httpapi.Err(ctx, err)
		})
	huma.Register(api, gravacao("simular-assinatura", http.MethodPost, "/conta/assinatura/simular", "Quanto a escolha de plano custa, sem salvar"),
		func(ctx context.Context, in *struct{ Body PedidoAssinatura }) (*struct{ Body SimulacaoAssinatura }, error) {
			var o SimulacaoAssinatura
			err := perms.Require(ctx, permAssinatura)
			if err == nil {
				o, err = s.Simular(ctx, in.Body)
			}
			return &struct{ Body SimulacaoAssinatura }{o}, httpapi.Err(ctx, err)
		})

	huma.Register(api, idempotencia.Marcar(gravacao("contratar-assinatura", http.MethodPost, "/conta/assinatura", "Contratar a assinatura e gerar a primeira fatura")),
		func(ctx context.Context, in *struct{ Body PedidoAssinatura }) (*contaOut, error) {
			o, err := s.umaVez(ctx, func() (ContaAssinatura, error) { return s.Contratar(ctx, in.Body) })
			return &contaOut{o}, httpapi.Err(ctx, err)
		})
	huma.Register(api, idempotencia.Marcar(gravacao("alterar-assinatura", http.MethodPut, "/conta/assinatura", "Alterar o plano, os adicionais ou o ciclo")),
		func(ctx context.Context, in *struct{ Body PedidoAssinatura }) (*contaOut, error) {
			o, err := s.umaVez(ctx, func() (ContaAssinatura, error) { return s.Alterar(ctx, in.Body) })
			return &contaOut{o}, httpapi.Err(ctx, err)
		})
	huma.Register(api, idempotencia.Marcar(gravacao("cancelar-assinatura", http.MethodPost, "/conta/assinatura/cancelar", "Cancelar a assinatura no fim do período pago")),
		func(ctx context.Context, in *struct{ Body CancelamentoAssinatura }) (*contaOut, error) {
			o, err := s.umaVez(ctx, func() (ContaAssinatura, error) { return s.Cancelar(ctx, in.Body) })
			return &contaOut{o}, httpapi.Err(ctx, err)
		})
	huma.Register(api, idempotencia.Marcar(gravacao("retomar-assinatura", http.MethodPost, "/conta/assinatura/retomar", "Desfazer o cancelamento agendado")),
		func(ctx context.Context, _ *httpapi.Empty) (*contaOut, error) {
			o, err := s.umaVez(ctx, func() (ContaAssinatura, error) { return s.Retomar(ctx) })
			return &contaOut{o}, httpapi.Err(ctx, err)
		})
}

// umaVez responde à mesma Idempotency-Key com a resposta original. A permissão vem antes: na repetição o service não roda.
// A transação da chave envolve as do motor (cada uma noutra conexão); sem a chave, é só a chamada.
func (s *Service) umaVez(ctx context.Context, fazer func() (ContaAssinatura, error)) (ContaAssinatura, error) {
	var vazia ContaAssinatura
	if err := perms.Require(ctx, permAssinatura); err != nil {
		return vazia, err
	}
	if _, err := s.quemContrata(ctx); err != nil {
		return vazia, err
	}
	if !idempotencia.ComIdempotencia(ctx) {
		return fazer()
	}
	o, _, err := idempotencia.Criar(ctx, s.db, func(pgx.Tx) (ContaAssinatura, error) { return fazer() })
	return o, err
}
