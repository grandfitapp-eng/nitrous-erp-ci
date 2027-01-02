import { Clock, LockSimple, Warning } from "@phosphor-icons/react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { api } from "../lib/session";
import "./aviso-plano.css";

export const planoQuery = {
  queryKey: ["conta-plano"] as const,
  queryFn: () => api.call(api.client.GET("/conta/plano")),
  staleTime: 5 * 60_000,
};

type Faixa = { texto: string; vencido: boolean; icone: typeof Clock; link: string };

/** SAAS-07: atraso e cancelamento da assinatura. Vêm antes do aviso de teste: são o motivo atual da restrição. */
function faixaDaAssinatura(motivo?: string, cobranca?: string): Faixa | null {
  if (motivo === "atraso") return { texto: "Mensalidade em atraso: acesso somente para consulta. Seus dados estão salvos.", vencido: true, icone: LockSimple, link: "Ver fatura" };
  if (motivo === "cancelamento") return { texto: "Assinatura cancelada: acesso somente para consulta. Seus dados estão salvos.", vencido: true, icone: LockSimple, link: "Ver assinatura" };
  if (cobranca === "pendente") return { texto: "Mensalidade em atraso. Pague a fatura para evitar que o acesso passe a somente consulta.", vencido: false, icone: Warning, link: "Ver fatura" };
  return null;
}

/**
 * EMP-04: faixa no alto da tela nos últimos dias do teste e depois dele. Teste vencido = empresa só para consulta
 * (a API recusa gravações; nada é apagado). O sino traz o mesmo aviso; a página «Plano» explica e leva à contratação ou ao suporte.
 */
export function AvisoPlano() {
  // erro-silencioso: faixa de aviso; sem resposta do plano ela não aparece e a tela segue igual
  const { data } = useQuery({ ...planoQuery, retry: false });
  if (!data) return null;
  let faixa = faixaDaAssinatura(data.motivo_somente_leitura, data.cobranca_status);
  if (!faixa) {
    if (!data.avisar_teste) return null;
    const dias = data.dias_restantes ?? 0;
    const vencido = data.teste_vencido;
    const texto = vencido
      ? "O período de teste terminou: a empresa está disponível apenas para consulta. Seus dados estão salvos."
      : dias <= 0
        ? "O período de teste termina hoje."
        : dias === 1
          ? "O período de teste termina amanhã."
          : `O período de teste termina em ${dias} dias.`;
    faixa = { texto, vencido, icone: vencido ? LockSimple : Clock, link: "Ver plano" };
  }
  const Icone = faixa.icone;
  return (
    <div className={`aviso-plano ${faixa.vencido ? "vencido" : ""}`} role={faixa.vencido ? "alert" : "status"} data-testid="aviso-plano">
      <Icone className="ic" weight="bold" aria-hidden />
      <span>{faixa.texto}</span>
      <Link to="/plano" className="aviso-plano-link">{faixa.link}</Link>
    </div>
  );
}
