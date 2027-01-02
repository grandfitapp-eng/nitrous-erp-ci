// SAAS-07: situação da assinatura, próximo vencimento e a fatura em aberto (os dois primeiros blocos de «Meu plano»).
import { ArrowSquareOut, Warning } from "@phosphor-icons/react";
import type { ReactNode } from "react";
import { brl } from "../../lib/format";
import { Button } from "../../ui/ui";
import { SITUACAO_FATURA, diaBR, linkSeguro, podeContratar, porCiclo, type Conta, type Fatura } from "./assinatura";

const TOM: Record<Conta["situacao"], string> = {
  desligada: "s-draft", isenta: "s-info", sem_preco: "s-draft", sem_termos: "s-draft", sem_assinatura: "s-draft",
  aguardando_pagamento: "s-wait", em_dia: "s-ok", em_atraso: "s-wait", somente_consulta: "s-cancel", cancelamento_agendado: "s-wait", cancelada: "s-cancel",
};

function texto(c: Conta): [string, string] {
  switch (c.situacao) {
    case "isenta": return ["Empresa sem cobrança", "Não há mensalidade para esta empresa."];
    case "sem_preco": return ["Preço ainda não informado", "A contratação fica disponível depois da publicação dos preços."];
    case "sem_termos": return ["Contratação indisponível", "A contratação fica disponível depois da publicação dos termos de uso."];
    case "sem_assinatura": return ["Sem assinatura contratada", "A assinatura é ativada depois da confirmação do primeiro pagamento."];
    case "aguardando_pagamento": return ["Aguardando pagamento", "A assinatura é ativada depois da confirmação do primeiro pagamento."];
    case "em_atraso": return ["Mensalidade em atraso", `O acesso passa a somente consulta em ${diaBR(c.restricao_em)} caso a fatura não seja paga.`];
    case "somente_consulta": return ["Acesso somente para consulta", "Há mensalidade em atraso. Os dados estão armazenados. O pagamento da fatura restabelece o acesso."];
    case "cancelamento_agendado": return ["Cancelamento agendado", `Acesso completo até ${diaBR(c.cancela_em)}. Depois, o acesso fica somente para consulta, sem exclusão de dados.`];
    case "cancelada": return ["Assinatura cancelada", c.pago_ate ? `Período pago encerrado em ${diaBR(c.pago_ate)}. Os dados estão armazenados.` : "Os dados estão armazenados."];
    default: return ["Assinatura em dia", "Nenhum pagamento pendente."];
  }
}

const Linha = ({ rotulo, children }: { rotulo: string; children: ReactNode }) => (
  <div className="plano-linha">
    <span>{rotulo}</span>
    <b>{children}</b>
  </div>
);

export function SituacaoAssinatura({ conta, podeGerir, aoContratar, aoRetomar, retomando }: { conta: Conta; podeGerir: boolean; aoContratar: () => void; aoRetomar: () => void; retomando: boolean }) {
  const [titulo, apoio] = texto(conta);
  const m = conta.mudanca;
  const semPlano = conta.situacao === "isenta" || !conta.ciclo;
  return (
    <>
      <section className="plano-card plano-assinatura reveal" aria-label="Situação da assinatura" data-testid="assinatura-situacao" data-situacao={conta.situacao}>
        <span className={`status ${TOM[conta.situacao]}`}>{titulo}</span>
        <p>{apoio}</p>
        {!semPlano && conta.situacao !== "cancelada" && (
          <div className="plano-dados">
            <Linha rotulo="Plano contratado">{conta.plano_nome}</Linha>
            <Linha rotulo="Valor contratado">{`${brl(conta.valor_total)} ${porCiclo(conta.ciclo)}`}</Linha>
            {conta.adicionais.map((a) => <Linha key={a.servico} rotulo="Adicional">{a.nome}</Linha>)}
            {conta.proximo_vencimento && <Linha rotulo="Próximo vencimento">{diaBR(conta.proximo_vencimento)}</Linha>}
            {conta.pago_ate && <Linha rotulo="Período pago até">{diaBR(conta.pago_ate)}</Linha>}
            {m && <Linha rotulo="Alteração agendada">{`${m.plano_nome}, ${m.ciclo}, a partir de ${diaBR(m.vale_em)}`}</Linha>}
          </div>
        )}
        {podeGerir && conta.provedor_com_falha && (
          <p className="alert plano-falha" role="status">
            <Warning className="ic" aria-hidden />
            <span>A fatura ainda não foi gerada no meio de pagamento. Uma nova tentativa é feita automaticamente; o acesso não é afetado.</span>
          </p>
        )}
        {podeGerir && (podeContratar(conta) || conta.situacao === "cancelamento_agendado") && (
          <div className="plano-acoes">
            {conta.situacao === "cancelamento_agendado" ? (
              <Button className="primary" carregando={retomando} onClick={aoRetomar}>Retomar assinatura</Button>
            ) : (
              <Button className="primary" onClick={aoContratar}>Contratar assinatura</Button>
            )}
          </div>
        )}
        {!podeGerir && conta.situacao !== "isenta" && <p>As faturas e as alterações da assinatura ficam disponíveis para quem tem a permissão de configurar a empresa.</p>}
      </section>
      {conta.fatura_aberta && <FaturaEmAberto fatura={conta.fatura_aberta} />}
    </>
  );
}

function FaturaEmAberto({ fatura: f }: { fatura: Fatura }) {
  const link = linkSeguro(f.link);
  const boleto = linkSeguro(f.link_boleto);
  const situacao = SITUACAO_FATURA[f.estado];
  return (
    <section className="plano-card plano-fatura reveal" aria-label="Fatura em aberto" data-testid="fatura-aberta">
      <b>Fatura em aberto</b>
      <div className="plano-dados">
        <Linha rotulo="Valor">{brl(f.valor)}</Linha>
        <Linha rotulo="Vencimento">{diaBR(f.vencimento)}</Linha>
        <Linha rotulo="Situação"><span className={`status ${situacao.tom}`}>{situacao.texto}</span></Linha>
        {Number(f.desconto) > 0 && <Linha rotulo="Desconto">{brl(f.desconto)}</Linha>}
        <Linha rotulo="Descrição">{f.descricao}</Linha>
      </div>
      {link ? (
        <>
          <div className="plano-acoes">
            <a className="btn primary" href={link} target="_blank" rel="noopener noreferrer">
              Pagar fatura <ArrowSquareOut className="ic" aria-hidden />
              <span className="sr-only"> (abre em nova aba)</span>
            </a>
            {boleto && (
              <a className="btn" href={boleto} target="_blank" rel="noopener noreferrer">
                Abrir boleto<span className="sr-only"> (abre em nova aba)</span>
              </a>
            )}
          </div>
          <p>O pagamento é feito na página do Asaas, por Pix, boleto ou cartão.</p>
        </>
      ) : (
        <p role="status">A fatura está em processamento. O endereço de pagamento aparece em instantes.</p>
      )}
    </section>
  );
}
