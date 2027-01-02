// SAAS-07: contratar ou alterar o plano, com o resumo de quanto custa antes de confirmar. O cartão e o Pix são informados só na
// página do Asaas; aqui não se digita dado de pagamento.
import { ApiError } from "@nitrous/api-client";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState, type FormEvent } from "react";
import { msgErro } from "../../lib/erro";
import { brl } from "../../lib/format";
import { cabecalhoIdempotencia, useIntencao } from "../../lib/idempotencia";
import { api } from "../../lib/session";
import { planoQuery } from "../../shell/AvisoPlano";
import { FaixaErro } from "../../ui/ErroCarregar";
import { ResumoValores, type LinhaDeValor } from "../../ui/ResumoValores";
import { Button, Modal, Spinner, useToast } from "../../ui/ui";
import { useAcaoUnica } from "../../ui/useAcaoUnica";
import { CHAVE_FATURAS, contaQuery, diaBR, porCiclo, precoDoPlano, temAssinatura, type Ciclo, type Conta, type Pedido } from "./assinatura";

const FORM = "form-assinatura";

export default function FolhaPlano({ conta, planoAtual, aoFechar }: { conta: Conta; planoAtual: string; aoFechar: () => void }) {
  const alterando = temAssinatura(conta);
  const qc = useQueryClient();
  const toast = useToast();
  const intencao = useIntencao();
  const [ciclo, setCiclo] = useState<Ciclo>((alterando && conta.ciclo) || "mensal");
  const [plano, setPlano] = useState(() => {
    const atual = (alterando && conta.plano) || planoAtual;
    return conta.planos.some((p) => p.plano === atual) ? atual : (conta.planos.find((p) => p.preco_mensal)?.plano ?? "");
  });
  // só se mantém ou retira adicional já contratado: a inclusão é liberada pelo Nitrous
  const [retirados, setRetirados] = useState<string[]>([]);
  const [aceite, setAceite] = useState(false);
  const [erro, setErro] = useState("");
  const caixaDoAceite = useRef<HTMLInputElement>(null);
  const precisaAceitar = !alterando && !conta.termos_aceitos;

  const escolhido = conta.planos.find((p) => p.plano === plano);
  const temPreco = !!(ciclo === "anual" ? escolhido?.preco_anual : escolhido?.preco_mensal);
  const pedido: Pedido = { ciclo, plano, ...(alterando ? { adicionais: conta.adicionais.filter((a) => !retirados.includes(a.servico)).map((a) => a.servico) } : {}) };
  const semMudanca = alterando && !conta.mudanca && ciclo === conta.ciclo && plano === conta.plano && !retirados.length;

  const simulacao = useQuery({
    queryKey: ["conta-simulacao", pedido],
    queryFn: () => api.call(api.client.POST("/conta/assinatura/simular", { body: pedido })),
    enabled: temPreco,
    retry: false,
    staleTime: 0,
    gcTime: 0,
  });
  const s = simulacao.data;

  // erro-silencioso: sem o texto, o aceite segue disponível no aviso de termos; o servidor recusa versão diferente da vigente
  const termos = useQuery({
    queryKey: ["termos-pendentes"],
    queryFn: () => api.call(api.client.GET("/termos/pendente")),
    enabled: precisaAceitar,
    retry: false,
  });

  const { executar: confirmar, ocupado } = useAcaoUnica(async () => {
    setErro("");
    if (!temPreco) return setErro("Selecione um plano com preço neste ciclo.");
    if (semMudanca) return setErro("Selecione um plano, ciclo ou adicional diferente do atual.");
    if (precisaAceitar && !aceite) {
      caixaDoAceite.current?.focus();
      return setErro("Aceite os termos de uso para contratar.");
    }
    const body: Pedido = alterando ? pedido : { ...pedido, termos_versao: conta.termos_versao };
    try {
      await intencao(body, (chave) => {
        const opcoes = { body, params: { header: cabecalhoIdempotencia(chave) } };
        return api.call(alterando ? api.client.PUT("/conta/assinatura", opcoes) : api.client.POST("/conta/assinatura", opcoes));
      });
      toast(alterando ? "Alteração registrada." : "Assinatura contratada.");
      aoFechar();
    } catch (e) {
      setErro(e instanceof ApiError ? (Object.values(e.fields)[0] ?? e.message) : msgErro(e, "Não foi possível concluir. Tente novamente."));
    }
    await Promise.all([qc.invalidateQueries(contaQuery), qc.invalidateQueries({ queryKey: [CHAVE_FATURAS] }), qc.invalidateQueries(planoQuery)]);
  });

  const enviar = (e: FormEvent) => {
    e.preventDefault();
    void confirmar();
  };

  const linhas: LinhaDeValor[] = !s ? [] : [
    { chave: "quando", rotulo: "Passa a valer", valor: s.vale_agora ? "Imediatamente" : "Na próxima renovação" },
    {
      chave: "agora",
      rotulo: "Cobrança ao confirmar",
      valor: Number(s.valor_agora) > 0 ? `${brl(s.valor_agora)}, com vencimento em ${diaBR(s.vencimento_agora)}` : "Nenhuma cobrança agora",
    },
    { chave: "renovacao", rotulo: "Valor na renovação", valor: s.renovacao_em ? `${brl(s.valor_renovacao)} em ${diaBR(s.renovacao_em)}` : `${brl(s.valor_renovacao)} ${porCiclo(ciclo)}` },
    ...(Number(s.desconto_aplicado) > 0 ? [{ chave: "desconto", rotulo: "Desconto aplicado", valor: brl(s.desconto_aplicado) }] : []),
  ];

  const titulo = alterando ? "Alterar plano" : "Contratar assinatura";
  return (
    <Modal
      open
      onClose={aoFechar}
      title={titulo}
      footer={
        <>
          <button type="button" className="btn ghost" onClick={aoFechar}>Voltar</button>
          <Button type="submit" form={FORM} className="primary" carregando={ocupado}>{alterando ? "Confirmar alteração" : "Contratar assinatura"}</Button>
        </>
      }
    >
      <form id={FORM} className="plano-form" onSubmit={enviar}>
        <fieldset className="plano-grupo plano-ciclo">
          <legend>Forma de cobrança</legend>
          {(["mensal", "anual"] as const).map((c) => (
            <label key={c} className="plano-opcao">
              <input type="radio" name="ciclo" checked={ciclo === c} onChange={() => setCiclo(c)} />
              <span>{c === "mensal" ? "Mensal" : "Anual"}</span>
            </label>
          ))}
        </fieldset>
        <fieldset className="plano-grupo">
          <legend>Plano</legend>
          {conta.planos.map((p) => {
            const preco = ciclo === "anual" ? p.preco_anual : p.preco_mensal;
            return (
              <label key={p.plano} className="plano-opcao">
                <input type="radio" name="plano" value={p.plano} checked={plano === p.plano} disabled={!preco} onChange={() => setPlano(p.plano)} />
                <span>
                  <b>{p.nome}</b>
                  <span>{precoDoPlano(preco, ciclo)}</span>
                  {alterando && p.plano === conta.plano && <small>Plano atual</small>}
                </span>
              </label>
            );
          })}
        </fieldset>
        {alterando && conta.adicionais.length > 0 && (
          <fieldset className="plano-grupo">
            <legend>Serviços adicionais contratados</legend>
            {conta.adicionais.map((a) => (
              <label key={a.servico} className="plano-opcao">
                <input type="checkbox" checked={!retirados.includes(a.servico)} onChange={(e) => setRetirados((r) => (e.target.checked ? r.filter((x) => x !== a.servico) : [...r, a.servico]))} />
                <span><b>{a.nome}</b></span>
              </label>
            ))}
          </fieldset>
        )}
        {!temPreco && <p className="plano-nota" role="status">Preço ainda não informado para este plano neste ciclo.</p>}
        {temPreco && simulacao.isFetching && <Spinner label="Calculando os valores" />}
        {temPreco && simulacao.isError && (
          <FaixaErro refazer={() => void simulacao.refetch()} texto={simulacao.error instanceof ApiError ? (Object.values(simulacao.error.fields)[0] ?? simulacao.error.message) : "Não foi possível calcular os valores."} />
        )}
        {temPreco && s && !simulacao.isFetching && (
          <ResumoValores titulo="Resumo da assinatura" testid="resumo-plano" linhas={linhas}>
            {s.deixa_de_funcionar.length > 0 && (
              <div className="plano-perdas" data-testid="perdas-plano">
                <b>Deixa de funcionar</b>
                <ul>
                  {s.deixa_de_funcionar.map((n) => <li key={n}>{n}</li>)}
                </ul>
                <small>Nenhum dado é excluído.</small>
              </div>
            )}
          </ResumoValores>
        )}
        {!alterando && (
          <div className="plano-termos">
            {conta.termos_aceitos ? (
              <p className="plano-nota">Termos de uso (versão {conta.termos_versao}) já aceitos por este usuário.</p>
            ) : (
              <>
                {termos.data?.pendente && (
                  <details>
                    <summary>Ler os termos de uso (versão {conta.termos_versao})</summary>
                    <div className="plano-documento" tabIndex={0}>{termos.data.pendente.texto}</div>
                  </details>
                )}
                <label className="plano-opcao">
                  <input ref={caixaDoAceite} type="checkbox" checked={aceite} onChange={(e) => setAceite(e.target.checked)} />
                  <span>Aceito os termos de uso (versão {conta.termos_versao})</span>
                </label>
              </>
            )}
          </div>
        )}
        <p className="plano-nota">As faturas são pagas na página do Asaas, por Pix, boleto ou cartão.</p>
        {erro && <div className="alert" role="alert">{erro}</div>}
      </form>
    </Modal>
  );
}
