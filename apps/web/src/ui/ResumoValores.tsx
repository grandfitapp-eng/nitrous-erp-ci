import type { ReactNode } from "react";
import "./resumo-valores.css";

export type LinhaDeValor = { chave: string; rotulo: ReactNode; valor: ReactNode };

/** Resumo de valores (rótulo à esquerda, valor à direita, total destacado): cadastro com plano e «Meu plano». */
export function ResumoValores({ titulo, linhas, total, testid, children }: { titulo: string; linhas: LinhaDeValor[]; total?: ReactNode; testid?: string; children?: ReactNode }) {
  return (
    <section className="resumo-valores" aria-label={titulo} data-testid={testid}>
      <h3>{titulo}</h3>
      <dl>
        {linhas.map((l) => (
          <div key={l.chave}>
            <dt>{l.rotulo}</dt>
            <dd>{l.valor}</dd>
          </div>
        ))}
        {total && (
          <div className="resumo-total">
            <dt>Total</dt>
            <dd>{total}</dd>
          </div>
        )}
      </dl>
      {children}
    </section>
  );
}
