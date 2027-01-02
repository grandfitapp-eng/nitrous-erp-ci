// SAAS-07: o que «Meu plano» lê da assinatura do Nitrous. Com a cobrança desligada (ou sem acesso, como no suporte), a tela segue como antes.
import type { Schemas } from "@nitrous/api-client";
import { brl, dataBR } from "../../lib/format";
import { api } from "../../lib/session";

export type Conta = Schemas["ContaAssinatura"];
export type Fatura = Schemas["FaturaMensalidade"];
export type Pedido = Schemas["PedidoAssinatura"];
export type Ciclo = "mensal" | "anual";

export const contaQuery = {
  queryKey: ["conta-assinatura"] as const,
  queryFn: () => api.call(api.client.GET("/conta/assinatura")),
  staleTime: 0,
  // o pagamento acontece na página do Asaas, noutra aba: ao voltar, a situação é conferida de novo
  refetchOnWindowFocus: true,
};
export const CHAVE_FATURAS = "conta-faturas" as const;

/** Só abre endereço https do Asaas (ou de um subdomínio dele); qualquer outro é descartado. */
export function linkSeguro(url?: string): string | undefined {
  if (!url) return undefined;
  try {
    const u = new URL(url);
    return u.protocol === "https:" && (u.hostname === "asaas.com" || u.hostname.endsWith(".asaas.com")) && !u.username && !u.password ? u.href : undefined;
  } catch {
    return undefined; // endereço ilegível: o botão não aparece
  }
}

export const porCiclo = (ciclo?: string) => (ciclo === "anual" ? "por ano" : "por mês");
export const precoDoPlano = (v: string | undefined, ciclo: Ciclo) => (v ? `${brl(v)} ${porCiclo(ciclo)}` : "Preço ainda não informado");
export const diaBR = (iso?: string) => dataBR(iso);

/** Situação da fatura: rótulo e cor do `.status`. */
export const SITUACAO_FATURA: Record<Fatura["estado"], { texto: string; tom: string }> = {
  a_enviar: { texto: "Em processamento", tom: "s-draft" },
  aberta: { texto: "Em aberto", tom: "s-wait" },
  paga: { texto: "Paga", tom: "s-ok" },
  vencida: { texto: "Vencida", tom: "s-cancel" },
  cancelada: { texto: "Cancelada", tom: "s-draft" },
  estornada: { texto: "Estornada", tom: "s-draft" },
  isenta: { texto: "Isenta", tom: "s-info" },
  contestada: { texto: "Contestada", tom: "s-cancel" },
};

/** Há assinatura que a empresa possa alterar ou cancelar. */
export const temAssinatura = (c: Conta) => !!c.ciclo && c.situacao !== "cancelada";
/** A empresa pode contratar agora (inclusive de novo, depois de cancelar). */
export const podeContratar = (c: Conta) => c.situacao === "sem_assinatura" || c.situacao === "cancelada";
