import { contagem } from "../lib/plural";

/** CD-37: «1 não lida», «2 não lidas». Módulo à parte para a casca não carregar a consulta das novidades no arranque. */
export const rotuloNaoLidas = (n: number) => contagem(n, "não lida", "não lidas");
