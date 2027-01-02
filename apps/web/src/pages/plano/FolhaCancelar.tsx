// SAAS-07: cancelar a assinatura. Vale no fim do período pago; nada é excluído.
import { ApiError } from "@nitrous/api-client";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useRef, useState, type FormEvent } from "react";
import { msgErro } from "../../lib/erro";
import { cabecalhoIdempotencia, useIntencao } from "../../lib/idempotencia";
import { api, useCan } from "../../lib/session";
import { planoQuery } from "../../shell/AvisoPlano";
import { Button, Field, Modal, Textarea, useToast } from "../../ui/ui";
import { useAcaoUnica } from "../../ui/useAcaoUnica";
import { CHAVE_FATURAS, contaQuery, diaBR, type Conta } from "./assinatura";
import "../../shell/aviso-plano.css";

const FORM = "form-cancelar-assinatura";

export default function FolhaCancelar({ conta, aoFechar }: { conta: Conta; aoFechar: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const can = useCan();
  const intencao = useIntencao();
  const [motivo, setMotivo] = useState("");
  const [erro, setErro] = useState("");
  const [erroDoMotivo, setErroDoMotivo] = useState("");
  const campo = useRef<HTMLTextAreaElement>(null);

  const { executar, ocupado } = useAcaoUnica(async () => {
    setErro("");
    setErroDoMotivo("");
    const body = { motivo: motivo.trim() };
    if (body.motivo.length < 3) {
      campo.current?.focus();
      return setErroDoMotivo("Informe o motivo, com pelo menos 3 caracteres.");
    }
    try {
      await intencao(body, (chave) => api.call(api.client.POST("/conta/assinatura/cancelar", { body, params: { header: cabecalhoIdempotencia(chave) } })));
      toast("Cancelamento registrado.");
      aoFechar();
    } catch (e) {
      if (e instanceof ApiError && e.fields.motivo) setErroDoMotivo(e.fields.motivo);
      else setErro(msgErro(e, "Não foi possível cancelar. Tente novamente."));
    }
    await Promise.all([qc.invalidateQueries(contaQuery), qc.invalidateQueries({ queryKey: [CHAVE_FATURAS] }), qc.invalidateQueries(planoQuery)]);
  });
  const enviar = (e: FormEvent) => {
    e.preventDefault();
    void executar();
  };

  return (
    <Modal
      open
      onClose={aoFechar}
      title="Cancelar assinatura"
      footer={
        <>
          <button type="button" className="btn ghost" onClick={aoFechar}>Manter assinatura</button>
          <Button type="submit" form={FORM} className="danger" carregando={ocupado}>Confirmar cancelamento</Button>
        </>
      }
    >
      <form id={FORM} className="plano-form" onSubmit={enviar}>
        <p data-testid="cancelar-data-final">
          {conta.pago_ate ? `Acesso completo até ${diaBR(conta.pago_ate)}, fim do período pago.` : "Sem período pago em curso: o cancelamento vale imediatamente."}
        </p>
        <p className="plano-nota">Depois, o acesso fica somente para consulta. Os dados são mantidos e podem ser consultados e exportados. As faturas vencidas continuam registradas.</p>
        {can("*") && (
          <p className="plano-nota">
            <Link to="/configuracoes/seguranca" search={{ aba: "exportar" } as never} className="aviso-plano-link">Exportar os dados da empresa</Link>
          </p>
        )}
        <Field label="Motivo do cancelamento" error={erroDoMotivo}>
          <Textarea ref={campo} rows={3} maxLength={500} value={motivo} onChange={(e) => setMotivo(e.target.value)} name="motivo" autoComplete="off" />
        </Field>
        {erro && <div className="alert" role="alert">{erro}</div>}
      </form>
    </Modal>
  );
}
