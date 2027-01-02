import type { Page, TestInfo } from "@playwright/test";
import { aplicarTema } from "./layout";

// SEG-77: capturas nos dois temas e na largura do perfil (no computador, também em 1920 px), em `test-results/telas`, que a rodada publica.
export async function capturar(page: Page, info: TestInfo, prefixo: string, nome: string, paginaInteira = false) {
  const janela = page.viewportSize();
  const larguras = janela && !info.project.use.hasTouch ? [janela.width, 1920] : [janela?.width ?? 0];
  for (const largura of larguras) {
    if (janela && largura !== janela.width) await page.setViewportSize({ width: largura, height: 1080 });
    for (const tema of ["light", "dark"]) {
      await aplicarTema(page, tema);
      await page.screenshot({ path: `test-results/telas/${prefixo}-${info.project.name}-${nome}-${largura}-${tema}.png`, fullPage: paginaInteira, animations: "disabled" });
    }
  }
  if (janela) await page.setViewportSize(janela);
  await aplicarTema(page, "light");
}
