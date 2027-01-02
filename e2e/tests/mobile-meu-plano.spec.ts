import { expect, test, type Page, type TestInfo } from "@playwright/test";
import { empresaPorApi } from "./helpers/api-empresa";
import { capturar } from "./helpers/capturas";
import { entrar } from "./helpers/empresa";
import { respostaProblema } from "./helpers/falhar-rota";
import { semRolagemLateral, verificaLayout } from "./helpers/layout";
import { perfil } from "./helpers/perfil";

// SAAS-07: «Meu plano». A pilha E2E liga o Asaas falso sem preço publicado, e publicar termos no banco comum mudaria a tela de todos os
// specs: os estados da assinatura são SIMULADOS por `page.route`. A contratação de verdade com o Asaas falso é coberta em Go.
// Datas fixas no passado e no futuro distante: nada depende do dia da rodada.

const fatura = {
  id: "00000000-0000-4000-8000-000000000001",
  descricao: "Mensalidade do Nitrous, plano Essencial, competência de março",
  valor: "99.90",
  desconto: "0.00",
  vencimento: "2099-03-04",
  estado: "aberta",
  link: "https://sandbox.asaas.com/i/fatura-e2e",
  link_boleto: "https://sandbox.asaas.com/b/fatura-e2e",
  nota_situacao: "pendente",
};

const base = {
  ligada: true,
  situacao: "em_dia",
  ciclo: "mensal",
  plano: "essencial",
  plano_nome: "Essencial",
  valor: "99.90",
  valor_total: "148.91",
  adicionais: [{ servico: "fiscal", nome: "Fiscal", valor: "49.01" }],
  proximo_vencimento: "2099-03-04",
  pago_ate: "2099-03-31",
  planos: [
    { plano: "essencial", nome: "Essencial", preco_mensal: "99.90", preco_anual: "999.00" },
    { plano: "pro", nome: "Pro para operações com várias lojas e equipes", preco_mensal: "249.00" },
  ],
  termos_versao: 1,
  termos_aceitos: true,
  provedor_com_falha: false,
};

type Conta = Record<string, unknown>;

async function simular(page: Page, conta: () => Conta, faturas: unknown[] = []) {
  await page.route("**/v1/conta/assinatura", (r) => (r.request().method() === "GET" ? r.fulfill({ json: conta() }) : r.fallback()));
  await page.route("**/v1/conta/assinatura/faturas**", (r) => r.fulfill({ json: { items: faturas, total: faturas.length, page: 1, per_page: 10 } }));
}

async function abrir(page: Page, info: TestInfo) {
  if (!perfil(info).toque) await page.setViewportSize({ width: 1366, height: 768 });
  const { email } = await empresaPorApi(page.request, { prefixo: "meuplano", empresa: "Loja Meu Plano", nome: "Dona Meu Plano" }, info);
  await entrar(page, email, { aguardarSaida: true });
}

async function conferir(page: Page, info: TestInfo) {
  if (perfil(info).toque) await verificaLayout(page, { conteudo: ".plano-pagina" });
  else await semRolagemLateral(page);
}

test("com o servidor de verdade e sem preço publicado, informa que a contratação não está disponível", async ({ page }, info) => {
  await abrir(page, info);
  await page.goto("/plano");
  await expect(page.getByRole("heading", { level: 1, name: "Meu plano" })).toBeVisible();
  await expect(page.getByTestId("assinatura-situacao")).toHaveAttribute("data-situacao", /^sem_(preco|termos)$/);
  await expect(page.getByRole("button", { name: "Contratar assinatura" })).toHaveCount(0);
  await expect(page.getByText("Nenhuma fatura emitida.")).toBeVisible();
  await conferir(page, info);
});

test("com a cobrança desligada, a tela é a de antes", async ({ page }, info) => {
  await simular(page, () => ({ ligada: false, situacao: "desligada" }));
  await abrir(page, info);
  await page.goto("/plano");
  await expect(page.getByRole("heading", { level: 1, name: "Plano e período de teste" })).toBeVisible();
  await expect(page.getByText("Deseja alterar o plano?")).toBeVisible();
  await expect(page.getByTestId("assinatura-situacao")).toHaveCount(0);
  await expect(page.locator(".plano-faturas")).toHaveCount(0);
  await conferir(page, info);
});

test("fatura em aberto, lista de faturas e alteração de plano com o resumo de valores", async ({ page }, info) => {
  const enviados: { metodo: string; corpo: Conta; chave: string | undefined }[] = [];
  await simular(page, () => ({ ...base, situacao: "em_atraso", restricao_em: "2099-03-11", fatura_aberta: { ...fatura, estado: "vencida" } }), [
    { ...fatura, estado: "vencida" },
    { ...fatura, id: "00000000-0000-4000-8000-000000000002", estado: "paga", vencimento: "2099-02-04", link: "https://endereco-nao-permitido.example/x", nota_situacao: "emitida" },
  ]);
  await page.route("**/v1/conta/assinatura/simular", (r) =>
    r.fulfill({ json: { vale_agora: true, valor_agora: "75.00", vencimento_agora: "2099-03-10", valor_renovacao: "249.00", renovacao_em: "2099-04-01", desconto_aplicado: "0.00", deixa_de_funcionar: ["Fiscal"] } }),
  );
  await page.route("**/v1/conta/assinatura", (r) => {
    if (r.request().method() === "GET") return r.fallback();
    enviados.push({ metodo: r.request().method(), corpo: r.request().postDataJSON() as Conta, chave: r.request().headers()["idempotency-key"] });
    return r.fulfill({ json: { ...base, plano: "pro" } });
  });
  await abrir(page, info);
  await page.goto("/plano");

  await expect(page.getByTestId("assinatura-situacao")).toContainText("Mensalidade em atraso");
  const aberta = page.getByTestId("fatura-aberta");
  const pagar = aberta.getByRole("link", { name: /^Pagar fatura/ });
  await expect(pagar).toHaveAttribute("href", fatura.link);
  await expect(pagar).toHaveAttribute("rel", "noopener noreferrer");
  await expect(pagar).toHaveAttribute("target", "_blank");
  const faturas = page.locator(".plano-faturas");
  await expect(faturas).toContainText("Vencida");
  await expect(faturas).toContainText("Nota fiscal emitida");
  await expect(page.locator('a[href*="endereco-nao-permitido"]')).toHaveCount(0);
  await conferir(page, info);
  await capturar(page, info, "meu-plano", "atraso", true);

  await page.getByRole("button", { name: "Alterar plano" }).click();
  const folha = page.getByRole("dialog", { name: "Alterar plano" });
  await folha.getByRole("radio", { name: /^Pro/ }).check();
  await folha.getByRole("checkbox", { name: "Fiscal" }).uncheck();
  const resumo = folha.getByTestId("resumo-plano");
  await expect(resumo).toContainText("Imediatamente");
  await expect(resumo).toContainText("R$ 75,00");
  await expect(folha.getByTestId("perdas-plano")).toContainText("Fiscal");
  await expect(folha.getByRole("checkbox", { name: /termos de uso/ })).toHaveCount(0);
  await conferir(page, info);
  await capturar(page, info, "meu-plano", "alterar");
  await folha.getByRole("button", { name: "Confirmar alteração" }).click();
  await expect(page.getByText("Alteração registrada.")).toBeVisible();
  expect(enviados).toHaveLength(1);
  expect(enviados[0]).toMatchObject({ metodo: "PUT", corpo: { ciclo: "mensal", plano: "pro", adicionais: [] } });
  expect(enviados[0].chave?.length).toBeGreaterThanOrEqual(8);
});

test("contratação exige o aceite dos termos e não pede dado de pagamento", async ({ page }, info) => {
  let enviados = 0;
  await simular(page, () => ({ ...base, situacao: "sem_assinatura", ciclo: undefined, plano: undefined, adicionais: [], pago_ate: undefined, proximo_vencimento: undefined, termos_aceitos: false }));
  await page.route("**/v1/conta/assinatura/simular", (r) =>
    r.fulfill({ json: { vale_agora: true, valor_agora: "99.90", vencimento_agora: "2099-03-04", valor_renovacao: "99.90", desconto_aplicado: "0.00", deixa_de_funcionar: [] } }),
  );
  await page.route("**/v1/conta/assinatura", (r) => {
    if (r.request().method() === "GET") return r.fallback();
    enviados++;
    return r.fulfill(respostaProblema(409, "Conflito", { detail: "A contratação não está disponível no momento." }));
  });
  await abrir(page, info);
  await page.goto("/plano");
  await page.getByRole("button", { name: "Contratar assinatura" }).click();
  const folha = page.getByRole("dialog", { name: "Contratar assinatura" });
  await expect(folha.getByTestId("resumo-plano")).toContainText("R$ 99,90");
  const confirmar = folha.getByRole("button", { name: "Contratar assinatura" });
  await confirmar.click();
  await expect(folha.getByRole("alert")).toContainText("Aceite os termos de uso");
  expect(enviados).toBe(0);
  await expect(folha.locator('input[autocomplete^="cc-"], input[type="password"]')).toHaveCount(0);
  await folha.getByRole("checkbox", { name: /termos de uso/ }).check();
  await confirmar.click();
  await expect(folha.getByRole("alert")).toContainText("A contratação não está disponível no momento.");
  expect(enviados).toBe(1);
  await conferir(page, info);
});

test("cancelamento informa a data final, exige motivo e permite retomar", async ({ page }, info) => {
  let conta: Conta = base;
  await simular(page, () => conta);
  await page.route("**/v1/conta/assinatura/cancelar", (r) => {
    conta = { ...base, situacao: "cancelamento_agendado", cancela_em: "2099-03-31", proximo_vencimento: undefined };
    return r.fulfill({ json: conta });
  });
  await page.route("**/v1/conta/assinatura/retomar", (r) => {
    conta = base;
    return r.fulfill({ json: conta });
  });
  await abrir(page, info);
  await page.goto("/plano");
  await page.getByRole("button", { name: "Cancelar assinatura" }).click();
  const folha = page.getByRole("dialog", { name: "Cancelar assinatura" });
  await expect(folha.getByTestId("cancelar-data-final")).toContainText("31/03/2099");
  await folha.getByRole("button", { name: "Confirmar cancelamento" }).click();
  await expect(folha.getByText("Informe o motivo, com pelo menos 3 caracteres.")).toBeVisible();
  await folha.getByLabel("Motivo do cancelamento").fill("sem uso");
  await conferir(page, info);
  await capturar(page, info, "meu-plano", "cancelar");
  await folha.getByRole("button", { name: "Confirmar cancelamento" }).click();
  await expect(page.getByTestId("assinatura-situacao")).toHaveAttribute("data-situacao", "cancelamento_agendado");
  await page.getByRole("button", { name: "Retomar assinatura" }).click();
  await expect(page.getByTestId("assinatura-situacao")).toHaveAttribute("data-situacao", "em_dia");
});

for (const [situacao, texto, extra] of [
  ["isenta", "Empresa sem cobrança", { ciclo: undefined }],
  ["sem_termos", "Contratação indisponível", { ciclo: undefined }],
  ["aguardando_pagamento", "Aguardando pagamento", { fatura_aberta: { ...fatura, link: undefined, estado: "a_enviar" }, provedor_com_falha: true }],
  ["somente_consulta", "Acesso somente para consulta", { fatura_aberta: { ...fatura, estado: "vencida" } }],
  ["cancelada", "Assinatura cancelada", { pago_ate: "2099-03-31" }],
] as const) {
  test(`situação ${situacao}`, async ({ page }, info) => {
    await simular(page, () => ({ ...base, ...extra, situacao }));
    await abrir(page, info);
    await page.goto("/plano");
    await expect(page.getByTestId("assinatura-situacao")).toContainText(texto);
    await conferir(page, info);
    await capturar(page, info, "meu-plano", situacao);
  });
}

test("falha ao ler a assinatura não esconde o plano", async ({ page }, info) => {
  await page.route("**/v1/conta/assinatura", (r) => r.fulfill(respostaProblema(500)));
  await abrir(page, info);
  await page.goto("/plano");
  await expect(page.getByTestId("plano-nome")).toBeVisible();
  await expect(page.getByRole("button", { name: /Tentar novamente/ })).toBeVisible();
  await conferir(page, info);
});

test("o aviso de mensalidade em atraso leva à fatura", async ({ page }, info) => {
  await simular(page, () => ({ ...base, situacao: "em_atraso", restricao_em: "2099-03-11", fatura_aberta: fatura }));
  await page.route("**/v1/conta/plano", async (r) => {
    const real = (await (await r.fetch()).json()) as Conta;
    await r.fulfill({ json: { ...real, situacao: "ativa", somente_leitura: true, motivo: "atraso", cobranca_status: "atrasada" } });
  });
  await abrir(page, info);
  const faixa = page.getByTestId("aviso-plano");
  await expect(faixa).toContainText("Mensalidade em atraso");
  await faixa.getByRole("link", { name: "Ver fatura" }).click();
  await expect(page.getByTestId("fatura-aberta")).toBeVisible();
  await conferir(page, info);
});
