import type { Page, TestInfo } from "@playwright/test";
import { aplicarTema, emTodasAsLarguras } from "./layout";

// SEG-77: capturas nos dois temas e na largura do perfil (no computador, também em 1920 px), em `test-results/telas`, que a rodada publica.
export async function capturar(page: Page, info: TestInfo, prefixo: string, nome: string, paginaInteira = false) {
  const atual = page.viewportSize()!.width;
  await emTodasAsLarguras(
    page,
    async ({ width, tema }) => {
      await page.screenshot({ path: `test-results/telas/${prefixo}-${info.project.name}-${nome}-${width}-${tema}.png`, fullPage: paginaInteira, animations: "disabled" });
    },
    { larguras: info.project.use.hasTouch ? [atual] : [atual, 1920], temas: ["light", "dark"], altura: "atual" },
  );
  await aplicarTema(page, "light");
}
