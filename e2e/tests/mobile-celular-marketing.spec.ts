import { expect, test, type Page } from "@playwright/test";
import { cadastrarConfirmado } from "./helpers/confirmacao-email";
import { SENHA } from "./helpers/empresa";
import { semRolagemLateral } from "./helpers/layout";
import { ehCelular } from "./helpers/navegacao";
import { TEMPO } from "./helpers/tempos";

// CEL-16B: Marketing no celular. Nada sai sem a confirmação com público, contagem e exclusões; voltar com a gravação lenta
// não envia. Nenhum envio é pedido aqui (o caminho que envia está em mobile-campanhas.spec.ts, com o Mailpit de teste).

async function preparar(page: Page, sufixo: string) {
  const conta = await cadastrarConfirmado(page.request, "/v1/auth/cadastro?modo=cookie", { data: {
    empresa: "Marketing Celular E2E", nome: "Admin", email: `mk-cel-${sufixo}@nitrous.test`, senha: SENHA,
  } });
  expect(conta.ok(), await conta.text()).toBeTruthy();
  const headers = { Authorization: `Bearer ${(await conta.json()).access_token}` };
  const acesso = await page.request.post("/v1/primeiro-acesso/encerrar", { headers, data: { acao: "dispensar" } });
  expect(acesso.ok(), await acesso.text()).toBeTruthy();
  return headers;
}

test("a promoção confirma público e exclusões, e voltar com a gravação lenta não envia", async ({ browser, baseURL, viewport, isMobile, hasTouch, deviceScaleFactor }, info) => {
  test.setTimeout(TEMPO.outro(120_000));
  const page = await browser.newPage({ baseURL, viewport, isMobile, hasTouch, deviceScaleFactor, reducedMotion: "reduce" });
  try {
    const headers = await preparar(page, `${Date.now()}-${info.project.name}`);
    await page.goto("/marketing/promocoes");
    test.skip(!(await ehCelular(page)), "O assistente em etapas é do celular.");
    const cliente = await page.request.post("/v1/clientes", { headers, data: { nome: "Cliente Celular", tipo_pessoa: "PF", email: `mk-cel-destino-${Date.now()}-${info.project.name}@nitrous.test` } });
    expect(cliente.ok(), await cliente.text()).toBeTruthy();
    const consentimento = await page.request.put(`/v1/clientes/${(await cliente.json()).id}/consentimento-email`, { headers, data: { ativo: true, origem: "campo" } });
    expect(consentimento.ok(), await consentimento.text()).toBeTruthy();

    const envios: string[] = [];
    page.on("request", (r) => { if (r.method() === "POST" && /\/marketing\/campanhas\/[^/]+\/(enviar|teste)$/.test(r.url())) envios.push(r.url()); });

    await page.getByRole("button", { name: "Nova promoção" }).click();
    await page.getByLabel("Nome da promoção").fill("Oferta no celular");
    await page.getByRole("button", { name: "Continuar para conteúdo" }).click();
    await expect(page.getByText("Etapa 2 de 4")).toBeVisible();
    // o «voltar» do aparelho desce uma etapa, sem perder o que foi digitado
    await page.goBack();
    await expect(page.getByText("Etapa 1 de 4")).toBeVisible();
    await expect(page.getByLabel("Nome da promoção")).toHaveValue("Oferta no celular");
    await page.getByRole("button", { name: "Continuar para conteúdo" }).click();
    await page.getByLabel("Assunto", { exact: true }).fill("Ofertas");
    await page.getByRole("button", { name: "Continuar para envio" }).click();
    await page.getByRole("button", { name: "Revisar promoção" }).click();
    await expect(page.getByTestId("mk-rev-total")).toHaveText("1");
    await expect(page.getByTestId("mk-rev-exclusoes")).toContainText("Exclusões:");
    await semRolagemLateral(page, { referencia: "dispositivo", tolerancia: 1 });

    // sempre pergunta, com público, destinatários e exclusões; «Cancelar» não envia
    await page.getByTestId("mk-enviar-promocao").click();
    const pergunta = page.getByRole("dialog", { name: "Confirmar envio da promoção?" });
    await expect(pergunta).toContainText("Destinatários: 1 destinatário.");
    await expect(pergunta).toContainText("Exclusões:");
    await pergunta.getByRole("button", { name: "Cancelar", exact: true }).click();
    await expect(pergunta).toBeHidden();
    expect(envios).toEqual([]);

    // gravação presa: voltar uma etapa antes de ela terminar interrompe, e o envio não é pedido
    let soltar = () => {};
    const presa = new Promise<void>((ok) => { soltar = ok; });
    let chegou = false;
    await page.route(/\/v1\/marketing\/campanhas\/[0-9a-f-]{36}$/, async (rota) => {
      if (rota.request().method() !== "PUT") return rota.fallback();
      chegou = true;
      await presa;
      // melhor-esforço: o app já abortou o pedido, e continuar um pedido abortado falha
      await rota.continue().catch(() => {});
    });
    await page.getByTestId("mk-enviar-promocao").click();
    await pergunta.getByRole("button", { name: "Confirmar envio", exact: true }).click();
    await expect.poll(() => chegou).toBe(true);
    await page.goBack();
    await expect(page.getByText("Etapa 3 de 4")).toBeVisible();
    soltar();
    await expect(page.getByText("Envio interrompido antes de ser pedido. Nada foi enviado.")).toBeVisible();
    expect(envios).toEqual([]);
    const lista = await page.request.get("/v1/marketing/campanhas", { headers });
    expect((await lista.json()).items.map((c: { situacao: string }) => c.situacao)).toEqual(["rascunho"]);
  } finally {
    await page.close();
  }
});

test("as telas de Marketing cabem em 360 px", async ({ browser, baseURL, viewport, isMobile, hasTouch, deviceScaleFactor }, info) => {
  test.setTimeout(TEMPO.outro(120_000));
  const page = await browser.newPage({ baseURL, viewport, isMobile, hasTouch, deviceScaleFactor, reducedMotion: "reduce" });
  try {
    await preparar(page, `${Date.now()}-${info.project.name}-360`);
    await page.goto("/marketing/promocoes");
    test.skip(!(await ehCelular(page)), "Medida do celular.");
    await page.setViewportSize({ width: 360, height: 740 });
    for (const [rota, titulo] of [
      ["/marketing/promocoes", "Promoções por e-mail"],
      ["/marketing/campanhas", "Campanhas"],
      ["/marketing/jornadas", "Jornadas por gatilho"],
      ["/marketing/bloqueios", "Descadastros e bloqueios"],
      ["/marketing/fidelidade", "Fidelidade"],
    ]) {
      await page.goto(rota);
      await expect(page.getByRole("heading", { name: titulo, level: 1 })).toBeVisible();
      await semRolagemLateral(page, { referencia: "dispositivo", tolerancia: 1, repetir: true, mensagem: `rolagem lateral em ${rota}` });
    }
  } finally {
    await page.close();
  }
});
