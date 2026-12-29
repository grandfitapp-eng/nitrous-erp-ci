import { expect, test } from "@playwright/test";
import { MEIO_DIA_FISCAL } from "./datas";
import { destinatarioFiscal } from "./helpers/destinatario";
import { apiLogada, cadastrarEmpresa, emailUnico } from "./helpers/empresa";
import { aplicarTema, semRolagemLateral, TEMAS, verificaLayout } from "./helpers/layout";
import { xmlNota } from "./helpers/nfe-xml";
import { CNPJ_LOJA, INFO_NFE_SIMPLES, configFiscal } from "./helpers/nfse";
import { perfil } from "./helpers/perfil";
import { TEMPO } from "./helpers/tempos";

// CEL-15A: as notas de produto, do consumidor e de compra no celular. Emissor simulado: nada vai à SEFAZ.
// Só as janelas de celular têm estas vistas; computador e tablet seguem cobertos por mobile-fiscal*.spec.ts.

test("notas no celular: lista, rejeitada, página da nota, formulário, compras e importação de XML", async ({ page }, info) => {
  test.skip(!perfil(info).celular, "vista só do celular");
  test.setTimeout(TEMPO.fluxoMuitoLongo);
  const email = emailUnico("cel15a", info);
  await cadastrarEmpresa(page, "Notas Celular", email, { nome: "Admin Notas" });
  const api = await apiLogada(page.request, email);
  await api.put("/fiscal/config", configFiscal("Notas Celular Ltda", "Notas Celular", CNPJ_LOJA, { infoNfe: INFO_NFE_SIMPLES }));
  const lojas = await api.get("/lojas");
  const unidades = await api.get("/unidades");
  const produto = await api.post("/produtos", {
    nome: "Arroz tipo 1 pacote de 5 kg com nome comprido", ncm: "10063021", origem: 0,
    unidade_id: unidades.find((u: { sigla: string }) => u.sigla === "UN").id, custo: "10,00", valor_venda: "20,00", lojas: [{ loja_id: lojas[0].id, atual: "500" }],
  });
  const naturezas = await api.get("/fiscal/naturezas?per_page=100");
  const natureza = naturezas.items.find((n: { nome: string }) => n.nome === "Venda de mercadoria").id as string;
  const rascunho = async (nome: string) => (await api.post("/fiscal/nfe", { natureza_id: natureza, destinatario: destinatarioFiscal(nome), itens: [{ item_id: produto.id, quantidade: "1", valor_unit: "20,00" }] })) as { id: string; numero: number };
  const autorizada = await rascunho("Mercado Serra Autorizado Ltda");
  expect((await api.post(`/fiscal/nfe/${autorizada.id}/emitir`, {})).status).toBe("autorizada");
  const rejeitada = await rascunho("SIMULAR REJEICAO Ltda");
  expect((await api.post(`/fiscal/nfe/${rejeitada.id}/emitir`, {})).status).toBe("rejeitada");

  const conferir = async (nome: string) => {
    for (const tema of TEMAS) {
      await aplicarTema(page, tema);
      await semRolagemLateral(page, { referencia: "dispositivo", tolerancia: 1 });
      await verificaLayout(page, { minimo: 44, navegacao: ".cel-topo, .cel-rodape" });
      await page.screenshot({ path: info.outputPath(`${nome}-${tema}.png`), fullPage: true });
    }
    await aplicarTema(page, "light");
  };

  await test.step("lista: rejeitada no alto, situação em pílulas e «Mais ações»", async () => {
    await page.goto("/fiscal/nfe");
    await expect(page.getByTestId("notas-celular")).toBeVisible();
    const noAlto = page.getByRole("region", { name: "Notas rejeitadas" });
    await expect(noAlto).toContainText(`nº ${rejeitada.numero}`);
    await expect(page.getByTestId("linha-nota-55")).toHaveCount(2);
    await conferir("lista");
    await page.getByRole("button", { name: "Autorizada", exact: true }).click();
    await expect(noAlto).toHaveCount(0);
    await expect(page.getByTestId("linha-nota-55")).toHaveCount(1);
    await expect(page.getByTestId("linha-nota-55")).toContainText("Mercado Serra Autorizado Ltda");
    await page.getByRole("button", { name: "Todas", exact: true }).click();
    await page.getByRole("button", { name: "Mais ações" }).click();
    await expect(page.getByTestId("nova-55")).toBeVisible();
    await expect(page.getByTestId("selecionar-notas")).toBeVisible();
    await page.keyboard.press("Escape");
  });

  await test.step("rejeitada: o que aconteceu e o botão que abre a correção", async () => {
    await page.getByRole("region", { name: "Notas rejeitadas" }).getByTestId("linha-nota-55").click();
    await expect(page.getByTestId("nota-celular")).toBeVisible();
    await expect(page.getByTestId("aviso-rejeitada")).toContainText("778");
    await expect(page.getByTestId("situacao-nota")).toContainText("Rejeitada");
    await conferir("rejeitada");
    await page.getByTestId("corrigir-nota").click();
    await expect(page).toHaveURL(new RegExp(`/fiscal/nfe/${rejeitada.id}/editar`));
    await expect(page.getByTestId("nota-form-celular")).toBeVisible();
  });

  await test.step("autorizada: compartilhar no pé, demais ações em «Mais ações» e seções recolhíveis", async () => {
    await page.goto(`/fiscal/nfe/${autorizada.id}`);
    await expect(page.getByTestId("situacao-nota")).toContainText("Autorizada");
    await page.getByTestId("compartilhar-nota").click();
    await expect(page.getByTestId("enviar-email")).toBeVisible();
    await expect(page.getByTestId("copiar-link")).toBeVisible();
    await page.keyboard.press("Escape");
    await page.getByTestId("menu-editar").click();
    await expect(page.getByTestId("cancelar-nota")).toBeVisible();
    await expect(page.getByTestId("carta-correcao")).toBeVisible();
    await page.keyboard.press("Escape");
    await page.locator("summary", { hasText: "Detalhes e resposta da Sefaz" }).click();
    await expect(page.getByTestId("link-danfe")).toBeVisible();
    await conferir("autorizada");
  });

  await test.step("formulário: partes, item em folha, giro sem perder o digitado e pergunta antes de sair", async () => {
    await page.goto("/fiscal/nfe/novo");
    await expect(page.getByTestId("nota-form-celular")).toBeVisible();
    await page.getByTestId("natureza").selectOption(natureza);
    await page.getByRole("tab", { name: /^Produtos/ }).click();
    await page.getByTestId("item-manual").click();
    await page.getByLabel("Descrição do item 1").fill("Frete de montagem");
    await page.getByLabel("Quantidade do item 1").fill("2");
    await page.getByLabel("Valor do item 1").fill("15,00");
    await conferir("item");
    await page.getByRole("button", { name: "Concluir", exact: true }).click();
    const linha = page.getByTestId("linha-produto-nota");
    await expect(linha).toContainText("Frete de montagem");
    await expect(linha).toContainText("Quantidade");
    await expect(linha).toContainText("30,00");
    await conferir("formulario");

    // o aparelho deitado mostra a vista do tablet; em pé de novo, o digitado continua
    const emPe = page.viewportSize()!;
    await page.setViewportSize({ width: 844, height: 390 });
    await expect(page.getByTestId("nota-form-celular")).toHaveCount(0);
    await expect(page.getByLabel("Descrição do item 1")).toHaveValue("Frete de montagem");
    await page.setViewportSize(emPe);
    await expect(page.getByTestId("linha-produto-nota")).toContainText("Frete de montagem");

    await page.getByRole("button", { name: "Voltar", exact: true }).click();
    const pergunta = page.getByRole("dialog");
    await expect(pergunta).toBeVisible();
    await expect(pergunta).toContainText("Sair sem salvar?");
    await pergunta.getByRole("button", { name: "Continuar editando" }).click();
    await expect(pergunta).toHaveCount(0);
    await expect(page).toHaveURL(/\/fiscal\/nfe\/novo$/);
    await page.getByTestId("salvar-nota").click();
    await expect(page).toHaveURL(/\/fiscal\/nfe\/[0-9a-f-]{36}$/);
    await expect(page.getByTestId("situacao-nota")).toContainText("Rascunho");
  });

  await test.step("importar XML: seletor de arquivos e volta", async () => {
    await page.goto("/fiscal/importar-xml");
    await expect(page.getByTestId("importar-xml-celular")).toContainText("Selecionar arquivos");
    await conferir("importar-xml");
  });

  await test.step("notas de compra: importar, abrir a nota em folha e ver as ações", async () => {
    await page.clock.setFixedTime(MEIO_DIA_FISCAL); // a lista abre no mês do XML
    await page.goto("/fiscal/notas-compras");
    await expect(page.getByTestId("notas-compras-celular")).toBeVisible();
    await page.getByTestId("arquivos-compras").setInputFiles([{ name: "alfa.xml", mimeType: "text/xml", buffer: Buffer.from(xmlNota("22333444000181", "Alfa Distribuidora Ltda", CNPJ_LOJA, "Notas Celular Ltda", 7001)) }]);
    await expect(page.getByTestId("resultado-importacao")).toContainText("1 importado,");
    const linha = page.getByTestId("linha-nota-compra").filter({ hasText: "Alfa Distribuidora Ltda" });
    await expect(linha).toContainText("nº 7001");
    await conferir("compras");
    await linha.click();
    await expect(page.getByRole("dialog", { name: "Nota nº 7001" })).toBeVisible();
    await expect(page.getByTestId("gerar-compra")).toBeVisible();
    await expect(page.getByTestId("manifestar")).toBeVisible();
    await conferir("compra-aberta");
  });
});
