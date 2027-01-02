// SAAS-07: a lista paginada das faturas da assinatura (tabela no computador e no tablet; cartões no celular).
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { brl } from "../../lib/format";
import { api } from "../../lib/session";
import { ErroCarregar, estadoDaLista } from "../../ui/ErroCarregar";
import { TabelaResponsiva } from "../../ui/ListaCartoes";
import { RodapePaginacao } from "../../ui/Paginacao";
import { Spinner } from "../../ui/ui";
import { CHAVE_FATURAS, SITUACAO_FATURA, diaBR, linkSeguro } from "./assinatura";

const POR_PAGINA = 10;

export function Faturas() {
  const [pagina, setPagina] = useState(1);
  const q = useQuery({
    queryKey: [CHAVE_FATURAS, pagina],
    queryFn: () => api.call(api.client.GET("/conta/assinatura/faturas", { params: { query: { page: pagina, per_page: POR_PAGINA } } })),
    staleTime: 0,
    refetchOnWindowFocus: true,
    placeholderData: (anterior) => anterior,
  });
  const itens = q.data?.items ?? [];
  return (
    <section className="plano-faturas reveal" aria-labelledby="titulo-faturas">
      <h2 id="titulo-faturas">Faturas</h2>
      {q.isPending && <Spinner label="Carregando as faturas" />}
      {estadoDaLista(q, false) === "erro" && <ErroCarregar q={q} oque="as faturas" />}
      {q.data && itens.length === 0 && <p className="plano-vazio">Nenhuma fatura emitida.</p>}
      {itens.length > 0 && (
        <TabelaResponsiva paginada rotulo="Faturas" className="table-wrap">
          <table data-testid="faturas-assinatura">
            <thead>
              <tr>
                <th>Vencimento</th>
                <th>Descrição</th>
                <th className="num">Valor</th>
                <th>Situação</th>
                <th>Documentos</th>
              </tr>
            </thead>
            <tbody>
              {itens.map((f) => {
                const situacao = SITUACAO_FATURA[f.estado];
                const link = linkSeguro(f.link);
                const estorno = linkSeguro(f.estorno_url);
                return (
                  <tr key={f.id} data-estado={f.estado}>
                    <td className="num">{diaBR(f.vencimento)}</td>
                    <td className="plano-descricao">{f.descricao}</td>
                    <td className="num">{brl(f.valor)}</td>
                    <td><span className={`status ${situacao.tom}`}>{situacao.texto}</span></td>
                    <td>
                      <div className="plano-documentos">
                        {link && (
                          <a className="lnk" href={link} target="_blank" rel="noopener noreferrer">
                            Abrir fatura<span className="sr-only"> de {diaBR(f.vencimento)} (abre em nova aba)</span>
                          </a>
                        )}
                        {estorno && (
                          <a className="lnk" href={estorno} target="_blank" rel="noopener noreferrer">
                            Informar conta para devolução<span className="sr-only"> (abre em nova aba)</span>
                          </a>
                        )}
                        {f.nota_situacao === "emitida" && <span>Nota fiscal emitida</span>}
                        {!link && !estorno && f.nota_situacao !== "emitida" && "—"}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TabelaResponsiva>
      )}
      {q.data && <RodapePaginacao pagina={pagina} total={q.data.total} tamanho={POR_PAGINA} paginar={setPagina} nome="fatura" plural="faturas" faixa esconder="tudo" />}
    </section>
  );
}
