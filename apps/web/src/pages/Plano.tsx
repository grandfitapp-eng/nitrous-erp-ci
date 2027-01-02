import "./plano.css";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { FUSO_BRASILIA } from "../lib/datas";
import { msgErro } from "../lib/erro";
import { dataBR } from "../lib/format";
import { cabecalhoIdempotencia, useIntencao } from "../lib/idempotencia";
import { api, useCan } from "../lib/session";
import { AvisoLimite } from "../shell/AvisoLimite";
import { planoQuery } from "../shell/AvisoPlano";
import { ErroCarregar, estadoDaLista } from "../ui/ErroCarregar";
import { Spinner, useToast } from "../ui/ui";
import { useAcaoUnica } from "../ui/useAcaoUnica";
import { Head } from "./Configuracoes";
import { CHAVE_FATURAS, contaQuery, temAssinatura } from "./plano/assinatura";
import { Faturas } from "./plano/Faturas";
import FolhaCancelar from "./plano/FolhaCancelar";
import FolhaPlano from "./plano/FolhaPlano";
import { SituacaoAssinatura } from "./plano/SituacaoAssinatura";

const limite = (n?: number | null) => (n == null ? "sem limite" : String(n));

/**
 * EMP-04 e SAAS-07: o plano da empresa, o fim do teste, o uso dos limites e, com a cobrança ativada, a assinatura do Nitrous.
 * Com a cobrança desligada (ou sem acesso à assinatura, como no suporte) a tela é a de antes.
 */
export function Plano() {
  const q = useQuery(planoQuery);
  // erro-silencioso: 403 (acesso de suporte) deixa a tela como antes; as outras falhas aparecem abaixo, com «Tentar novamente»
  const assinatura = useQuery({ ...contaQuery, retry: false });
  const { data } = q;
  const conta = assinatura.data?.ligada ? assinatura.data : undefined;
  const can = useCan();
  const podeGerir = can("config.empresa");
  const qc = useQueryClient();
  const toast = useToast();
  const intencao = useIntencao();
  const [folha, setFolha] = useState<"plano" | "cancelar" | null>(null);
  const { executar: retomar, ocupado: retomando } = useAcaoUnica(async () => {
    try {
      await intencao("retomar", (chave) => api.call(api.client.POST("/conta/assinatura/retomar", { params: { header: cabecalhoIdempotencia(chave) } })));
      toast("Assinatura retomada.");
    } catch (e) {
      toast(msgErro(e, "Não foi possível retomar a assinatura."), "err");
    }
    await Promise.all([qc.invalidateQueries(contaQuery), qc.invalidateQueries({ queryKey: [CHAVE_FATURAS] }), qc.invalidateQueries(planoQuery)]);
  });
  const carregando = q.isPending || assinatura.isPending;
  const mostrarGestao = conta && podeGerir && temAssinatura(conta) && conta.situacao !== "isenta" && conta.situacao !== "cancelamento_agendado";
  return (
    <div className="plano-pagina">
      <Head titulo={conta ? "Meu plano" : "Plano e período de teste"} />
      {carregando && <Spinner />}
      {!carregando && estadoDaLista(q, false) === "erro" && <ErroCarregar q={q} oque="o plano" />}
      {!carregando && data && (
        <>
          {assinatura.isError && !assinatura.data && (assinatura.error as { status?: number }).status !== 403 && <ErroCarregar q={assinatura} oque="a assinatura" compacto />}
          {data.teste_vencido && (
            <section className="plano-card plano-vencido reveal" aria-label="Período de teste encerrado" data-testid="plano-vencido">
              <b>O período de teste terminou</b>
              <p>A empresa está em modo de consulta: é possível consultar e exportar tudo, mas não criar nem alterar. Os dados estão preservados; nada foi excluído.</p>
              <p>
                {conta && (conta.situacao === "sem_assinatura" || conta.situacao === "aguardando_pagamento")
                  ? "Para retomar as operações, contrate a assinatura e pague a primeira fatura. O acesso é restabelecido após a confirmação do pagamento."
                  : "Para retomar as operações, contate o suporte do Nitrous e selecione um plano. Após a ativação, o acesso é restabelecido."}
              </p>
            </section>
          )}
          {conta && <SituacaoAssinatura conta={conta} podeGerir={podeGerir} aoContratar={() => setFolha("plano")} aoRetomar={() => void retomar()} retomando={retomando} />}
          <section className="plano-card reveal" aria-label="Plano atual">
            <div className="plano-linha"><span>Plano</span><b data-testid="plano-nome">{data.plano_nome}</b></div>
            <div className="plano-linha">
              <span>Situação</span>
              <b>{data.situacao === "teste" ? (data.teste_vencido ? "Período de teste encerrado" : "Em teste") : data.situacao === "ativa" ? "Ativa" : data.situacao === "suspensa" ? "Suspensa" : "Cancelada"}</b>
            </div>
            {data.situacao === "teste" && data.teste_ate && (
              <div className="plano-linha">
                <span>{data.teste_vencido ? "Encerrado em" : "Termina em"}</span>
                <b data-testid="plano-teste-ate">
                  {dataBR(data.teste_ate, { tz: FUSO_BRASILIA })}
                  {!data.teste_vencido && data.dias_restantes != null && <small> ({data.dias_restantes <= 0 ? "hoje" : data.dias_restantes === 1 ? "falta 1 dia" : `faltam ${data.dias_restantes} dias`})</small>}
                </b>
              </div>
            )}
          </section>
          <AvisoLimite recurso="usuarios" />
          <AvisoLimite recurso="lojas" />
          <section className="plano-card reveal" aria-label="Uso do plano">
            <div className="plano-linha"><span>Usuários ativos</span><b>{data.usuarios} de {limite(data.max_usuarios)}</b></div>
            <div className="plano-linha"><span>Lojas ativas</span><b>{data.lojas} de {limite(data.max_lojas)}</b></div>
            {data.situacao === "teste" && <p className="plano-nota">Durante o teste, todos os recursos estão disponíveis, sem os limites do plano. Os limites passam a ser aplicados na ativação.</p>}
            {data.situacao !== "teste" && (data.max_usuarios != null || data.max_lojas != null) && <p className="plano-nota">Limite excedido? Nada é excluído: apenas não é possível criar novos usuários ou lojas até a alteração do plano.</p>}
          </section>
          {conta && podeGerir && conta.situacao !== "isenta" && <Faturas />}
          {mostrarGestao && (
            <section className="plano-card reveal" aria-label="Gestão da assinatura">
              <b>Gestão da assinatura</b>
              <div className="plano-acoes">
                <button type="button" className="btn" onClick={() => setFolha("plano")}>Alterar plano</button>
                <button type="button" className="btn ghost" onClick={() => setFolha("cancelar")}>Cancelar assinatura</button>
              </div>
            </section>
          )}
          {!conta && !data.teste_vencido && (
            <section className="plano-card reveal" aria-label="Forma de contratação">
              <b>Deseja alterar o plano?</b>
              <p>Contate o suporte do Nitrous. O pagamento online ainda não está disponível: o plano é ativado pela equipe do Nitrous.</p>
            </section>
          )}
          {conta && folha === "plano" && <FolhaPlano conta={conta} planoAtual={data.plano} aoFechar={() => setFolha(null)} />}
          {conta && folha === "cancelar" && <FolhaCancelar conta={conta} aoFechar={() => setFolha(null)} />}
        </>
      )}
    </div>
  );
}
