package plataforma_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"nitrous/api/internal/plataforma"
	"nitrous/api/internal/platform/apperr"
	"nitrous/api/internal/platform/authctx"
)

// CD-37: só pessoa da empresa alcança as novidades e a pesquisa. Chave de API, integração e contador são recusados antes do banco,
// por isso o serviço vazio basta.
func TestNovidadesEPesquisaSoParaPessoaDaEmpresa(t *testing.T) {
	s, id := &plataforma.Service{}, uuid.New()
	for _, tipo := range []string{"chave_api", "oauth", "contador"} {
		ctx := authctx.With(context.Background(), authctx.Principal{Tipo: tipo, TenantID: uuid.New(), UserID: uuid.New()})
		_, lista := s.NovidadesDaEmpresa(ctx)
		_, pesquisa := s.PesquisaDaPessoa(ctx)
		for operacao, err := range map[string]error{
			"listar novidades": lista,
			"marcar lida":      s.MarcarNovidadeLida(ctx, id),
			"obter pesquisa":   pesquisa,
			"responder":        s.ResponderPesquisa(ctx, id, plataforma.PesquisaRespostaEntrada{Acao: "dispensar"}),
		} {
			var e *apperr.Error
			if !errors.As(err, &e) || e.Kind != apperr.KindForbidden {
				t.Errorf("%s como %s: esperava recusa, veio %v", operacao, tipo, err)
			}
		}
	}
}
