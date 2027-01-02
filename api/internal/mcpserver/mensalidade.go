package mcpserver

// Leituras da assinatura no MCP (pacote 72B). Contratar, alterar e cancelar não entram no MCP: são compromisso financeiro.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"nitrous/api/internal/mensalidades"
	"nitrous/api/internal/planos"
	"nitrous/api/internal/platform/acesso"
	"nitrous/api/internal/platform/httpapi"
)

// planoDaEmpresaMCP é o plano de sempre mais a situação da assinatura, que só aparece com a cobrança ativada.
type planoDaEmpresaMCP struct {
	planos.PlanoEmpresa
	Assinatura *mensalidades.ContaAssinatura `json:"assinatura,omitempty" jsonschema:"situação da assinatura do Nitrous; ausente com a cobrança desativada"`
}

func registrarPlanoDaEmpresa(b *builder, d Deps) {
	def(b, &mcp.Tool{Name: "ver_plano_da_empresa", Description: "Mostra o plano da empresa, o fim do período de teste, se está em modo somente consulta (teste vencido ou mensalidade em atraso), o uso dos limites de usuários e lojas e, com a cobrança ativada, a situação da assinatura e o próximo vencimento. Não salva nada.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ struct{}) (planoDaEmpresaMCP, error) {
			p, err := d.Planos.Estado(ctx)
			out := planoDaEmpresaMCP{PlanoEmpresa: p}
			if err != nil || !d.Mensalidades.Ligada() {
				return out, err
			}
			c, err := d.Mensalidades.Conta(ctx)
			if err != nil {
				return out, err
			}
			out.Assinatura = &c
			return out, nil
		})
}

func registrarMensalidade(b *builder, d Deps) {
	if d.Mensalidades == nil {
		return
	}
	b.em(acesso.IASistema)
	def(b, &mcp.Tool{Name: "listar_faturas_assinatura", Description: "Lista as faturas da assinatura do Nitrous da empresa, da mais recente para a mais antiga: valor, vencimento, situação e endereço da fatura. Não paga nem altera nada.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, in struct {
			Pagina int `json:"pagina,omitempty" jsonschema:"página (começa em 1)"`
		}) (httpapi.Page[mensalidades.FaturaMensalidade], error) {
			return d.Mensalidades.Faturas(ctx, httpapi.ListParams{Page: in.Pagina})
		}, exigeAcao("config.empresa"))
}
