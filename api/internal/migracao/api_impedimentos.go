package migracao

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"nitrous/api/internal/platform/apperr"
)

// impedimentosDasContas roda, para cada loja ligada e cada lado escolhido, a mesma conferência que a execução faz em cada conta em
// aberto (padraoContas e a validação do lançamento): o que faltar faria todas as contas daquela loja falharem.
func (r *rodada) impedimentosDasContas(ctx context.Context, tx pgx.Tx, defs []defRecurso) ([]ImpedimentoGC, error) {
	out := []ImpedimentoGC{}
	defs = slices.DeleteFunc(slices.Clone(defs), func(d defRecurso) bool { return d.Grupo != "contas" })
	if len(defs) == 0 {
		return out, nil
	}
	nomes := map[string]uuid.UUID{}
	for _, loja := range r.lojas {
		var nome string
		if err := tx.QueryRow(ctx, `SELECT nome FROM lojas WHERE id = $1`, loja).Scan(&nome); err != nil {
			return nil, err
		}
		nomes[nome+"|"+loja.String()] = loja
	}
	vistos := map[string]bool{}
	for _, k := range slices.Sorted(maps.Keys(nomes)) {
		loja := nomes[k]
		nome := k[:strings.LastIndex(k, "|")]
		for _, d := range defs {
			tipo := strings.TrimPrefix(d.Chave, "contas_")
			lctx := ctxLoja(ctx, loja)
			pad, err := r.padraoContas(lctx, tx, tipo, loja)
			if err == nil {
				err = r.s.fin.ConferirDestinoTx(lctx, tx, tipo, pad.plano, pad.forma, pad.conta)
			}
			if err == nil {
				continue
			}
			ae, ok := apperr.As(err)
			if !ok || len(ae.Fields) == 0 {
				return nil, err
			}
			for _, campo := range slices.Sorted(maps.Keys(ae.Fields)) {
				onde, msg := r.textoDoImpedimento(campo, ae.Fields[campo], tipo)
				msg = fmt.Sprintf("Loja «%s»: %s", nome, msg)
				if !vistos[msg] {
					vistos[msg] = true
					out = append(out, ImpedimentoGC{LojaID: loja, Loja: nome, Onde: onde, Mensagem: msg})
				}
			}
		}
	}
	return out, nil
}

// textoDoImpedimento diz o que falta e onde corrigir; «padrao» é a mensagem da validação, para o que não tem texto próprio.
func (r *rodada) textoDoImpedimento(campo, padrao, tipo string) (onde, msg string) {
	lado := map[string]string{"receber": "contas a receber", "pagar": "contas a pagar"}[tipo]
	switch campo {
	case "conta_bancaria_id":
		if r.opcoes.ContaBancariaID != nil {
			return "contas", "a conta bancária escolhida não está disponível nesta loja. Vincule a conta à loja em Financeiro › Contas bancárias."
		}
		return "contas", "nenhuma conta bancária vinculada. Vincule uma conta a esta loja em Financeiro › Contas bancárias."
	case "forma_pagamento_id":
		if r.opcoes.FormaPagamentoID != nil {
			return "formas", "a forma de pagamento escolhida não está disponível para " + lado + ". Ajuste em Financeiro › Formas de pagamento."
		}
		return "formas", "nenhuma forma de pagamento ativa para " + lado + ". Ative uma em Financeiro › Formas de pagamento."
	case "plano_conta_id":
		codigo := map[string]string{"receber": "2.1.1", "pagar": "1.2.2"}[tipo]
		return "plano", "a conta " + codigo + " do plano de contas (" + lado + ") não está disponível. Reative a conta em Financeiro › Plano de contas."
	}
	return "extras", padrao + " (" + lado + "). Ajuste em Financeiro › Campos extras."
}
