// CD-37: conta as novidades não lidas para a marca do botão «Ajuda». Sob demanda: a consulta fica fora do JS inicial.
import { useEffect } from "react";
import { useNovidades } from "../ajuda/useNovidades";

export default function ContadorNovidades({ aoContar }: { aoContar: (n: number) => void }) {
  const { naoLidas } = useNovidades();
  useEffect(() => aoContar(naoLidas), [naoLidas, aoContar]);
  return null;
}
