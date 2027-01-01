import { mkdirSync, writeFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { apiLogada, cadastrarEmpresa, emailUnico } from "./helpers/empresa";
import { assentar, semEsqueleto } from "./helpers/esperas";
import { aplicarTema, medirLayout, rolagemLateral } from "./helpers/layout";
import { TEMPO } from "./helpers/tempos";

// Gerado por ~/nitrous-cache/bin/telas.sh: não vai para nenhum ramo. Modo «caixas» mede cada elemento; modo «fotos» grava as imagens.
const MODO = "fotos" as "caixas" | "fotos";
const TELAS = [{"nome": "pers", "rota": "/relatorios/personalizados/{pers}", "abrir": []}] as { nome: string; rota: string; abrir: string[] }[];
const DEST = "test-results/telas";
const LARGURAS: Record<string, [number, number][]> = {
  desktop: [[1920, 1080], [1366, 768]], "tablet-paisagem": [[1180, 820]], "tablet-1024": [[1024, 768]], "tablet-retrato": [[820, 1180]], celular: [[390, 844]], "celular-pequeno": [[360, 740]],
};

test("telas", async ({ page }, info) => {
  test.setTimeout(TEMPO.fluxoLongo * 4);
  const perfil = info.project.name, email = emailUnico("zztelas", info);
  await cadastrarEmpresa(page, "Empresa Telas", email, { nome: "Admin Telas" });
  const api = await apiLogada(page.request, email);
  const { get, post } = api;
  const ids: Record<string, string> = {};
  const loja = (await get("/lojas"))[0].id, tabela = (await get("/tabelas-preco")).find((t: { padrao: boolean }) => t.padrao).id;
  const produto = async (nome: string, valor: string) => (await post("/produtos", { nome, custo: "3.00", precos: [{ tabela_id: tabela, valor }], lojas: [{ loja_id: loja, atual: "50" }] })).id;
  ids.produto = await produto("Arroz tipo 1 5 kg", "27.90");
  await produto("Biscoito recheado sabor chocolate com avelã e cobertura ao leite, pacote econômico 1,2 kg", "1234567.89");
  const endereco = [{ principal: true, logradouro: "Rua das Acácias", numero: "120", bairro: "Centro", cidade: "Vitória", uf: "ES" }];
  ids.cliente = (await post("/clientes", { tipo_pessoa: "PF", nome: "Ana Souza Mercearia", documento: "52998224725", celular: "27999991234", limite_credito: "9000000.00", enderecos: endereco })).id;
  await post("/clientes", { tipo_pessoa: "PF", nome: "Comercial de Alimentos e Bebidas Nossa Senhora da Conceição Aparecida do Vale do Paraíba Ltda", documento: "12345678909" });
  ids.fornecedor = (await post("/fornecedores", { tipo_pessoa: "PF", nome: "Distribuidora Norte", documento: "52998224725" })).id;
  ids.transportadora = (await post("/transportadoras", { tipo_pessoa: "PF", nome: "Rápido Sul", documento: "12345678909" })).id;
  const preparo = async () => { const { hoje, somarDias } = await import("./datas");
const { contaBancaria, formaDePagamento, planoDeContas } = await import("./helpers/financeiro-api");
const foto = await page.evaluate(() => { const c = document.createElement("canvas"); c.width = c.height = 240; const g = c.getContext("2d")!; g.fillStyle = "#c2410c"; g.fillRect(0, 0, 240, 240); g.fillStyle = "#fed7aa"; g.fillRect(40, 60, 160, 120); return c.toDataURL("image/png").split(",")[1]!; });
const up = await page.request.post(`/v1/produtos/${ids.produto}/fotos`, { headers: api.cabecalho, multipart: { arquivo: { name: "arroz.png", mimeType: "image/png", buffer: Buffer.from(foto, "base64") } } });
expect(up.ok(), await up.text()).toBeTruthy();
const produtos = ((r: any) => r.items ?? r)(await get("/produtos")) as { id: string; nome: string }[];
const longo = produtos.find((p) => p.nome.startsWith("Biscoito"))!.id;
const situacao = (await get("/situacoes-pedido")).find((s: { etapa: string; nome: string }) => s.etapa === "venda" && s.nome === "Concretizada").id;
// data-real: relatórios medidos a partir de hoje
const atras = (n: number) => somarDias(hoje(), -n); // data-real: datas relativas de propósito
const vender = async (cliente: string, n: number, item: string, qtd: string) => { const v = await post("/vendas", { cliente_id: cliente, data: atras(n), itens: [{ item_id: item, quantidade: qtd }] }); await api.put(`/vendas/${v.id}/situacao`, { situacao_id: situacao }); };
const sumido = (await post("/clientes", { tipo_pessoa: "PF", nome: "Mercadinho São José do Bairro Alto", enderecos: [{ principal: true, logradouro: "Avenida Governador Carlos de Albuquerque", numero: "1200", bairro: "Jardim das Acácias", cidade: "Cachoeiro de Itapemirim", uf: "ES" }] })).id;
for (const n of [150, 120, 90]) await vender(sumido, n, ids.produto!, "4");
for (const n of [0, 1, 2, 3, 5]) await vender(ids.cliente!, n, ids.produto!, String(n + 1));
await vender(ids.cliente!, 0, longo, "1");
const conta = await contaBancaria({ get });
await post("/financeiro/contas-bancarias", { nome: "Cooperativa de Crédito dos Comerciantes do Sul Capixaba", saldo_inicial: "12500,00" });
await post("/financeiro/contas-bancarias", { nome: "Caixa da loja", saldo_inicial: "350,00" });
const forma = await formaDePagamento({ get }, "boleto");
const receita = await planoDeContas({ get }, "receita");
const planos = ((r: any) => r.items ?? r)(await get("/financeiro/plano-contas")) as { id: string; codigo: string; tipo?: string }[];
const despesas = planos.filter((p) => p.codigo.startsWith("1.") && p.codigo.split(".").length === 3).slice(0, 6);
const base = { competencia: atras(40), forma_pagamento_id: forma, conta_bancaria_id: conta };
for (const [i, v] of ["400,00", "1.250,00", "9.800.000,00"].entries()) await post("/financeiro/contas-a-receber", { ...base, vencimento: atras([10, 45, 100][i]!), descricao: `Venda atrasada ${i + 1}`, valor: v, pessoa_id: [ids.cliente, sumido, ids.cliente][i], plano_conta_id: receita });
for (const [i, p] of despesas.entries()) { const c = await post("/financeiro/contas-a-pagar", { ...base, vencimento: atras(5 + i * 15), descricao: `Despesa ${i + 1}`, valor: ["5.000,00", "2.400,00", "900,00", "420,00", "150,00", "80,00"][i], plano_conta_id: p.id }); if (i % 2 === 0) await post(`/financeiro/contas-a-pagar/${c.id}/baixas`, { data: atras(1) }); }
const fontes = (await get("/relatorios-personalizados/fontes")) as { id: string; colunas: { id: string }[] }[];
const fonte = fontes.find((f) => f.id === "contas-a-receber")!;
ids.pers = (await post("/relatorios-personalizados", { nome: "Valores a receber por situação", visibilidade: "eu", definicao: { fonte: fonte.id, colunas: fonte.colunas.map((c) => c.id).filter((c) => ["descricao", "vencimento", "situacao", "valor"].includes(c)), periodo: "ano_atual", total_geral: true } })).id;
const opcoes = (await get("/relatorios-agendados/opcoes")) as { usuarios: { id: string; email: string }[] };
await post("/relatorios-agendados", { nome: "Clientes com compras na semana, para a equipe de vendas", origem: "relatorio", relatorio_id: "clientes", formato: "pdf", frequencia: "diario", hora: "08:00", destinatarios: [opcoes.usuarios.find((u) => u.email === email)!.id], enviar_contador: false });
// a página inteira, para ver gráficos e cartões abaixo da dobra
const tirar = page.screenshot.bind(page);
page.screenshot = (o) => tirar({ ...o, fullPage: true });
 };
  await preparo();
  mkdirSync(DEST, { recursive: true });
  const caixas: Record<string, string[]> = {}, problemas: string[] = [], faltou: string[] = [];
  const retrato = () => page.evaluate(() => [...document.querySelectorAll<HTMLElement>("body *")].filter((el) => el.getClientRects().length && getComputedStyle(el).visibility !== "hidden" && !el.closest("svg *, .toasts, .toast, [role=status]")).map((el) => {
    const r = el.getBoundingClientRect(), c = typeof el.className === "string" ? el.className.trim().replace(/\s+/g, ".") : "", e = getComputedStyle(el);
    if (el.classList.contains("mlj")) return `logo-da-loja|${Math.round(r.x)},${Math.round(r.y)},${Math.round(r.width)}x${Math.round(r.height)}|`;
    return `${el.tagName.toLowerCase()}.${c}|${Math.round(r.x)},${Math.round(r.y)},${Math.round(r.width)}x${Math.round(r.height)}|${e.color},${e.backgroundColor},${e.fontSize},${e.fontWeight}`;
  }));
  for (const [w, h] of LARGURAS[perfil]) {
    await page.setViewportSize({ width: w, height: h });
    for (const t of TELAS) {
      const rota = t.rota.replace(/\{(\w+)\}/g, (_, k: string) => ids[k] ?? `sem-${k}`);
      try {
        await page.goto(rota);
        await expect(page.locator("main, .campo, [data-testid]").filter({ visible: true }).first()).toBeVisible();
        await semEsqueleto(page);
        for (const b of t.abrir) {
          await page.getByRole("button", { name: b }).or(page.getByRole("link", { name: b })).or(page.getByRole("tab", { name: b })).or(page.getByTestId(b)).filter({ visible: true }).first().click();
          await assentar(page);
        }
        // só conta o indicador que a pessoa vê: painel lateral fechado fica fora da janela com o seu
        await expect.poll(() => page.evaluate(() => [...document.querySelectorAll<HTMLElement>(".spinner")].filter((el) => {
          const r = el.getBoundingClientRect(), x = r.x + r.width / 2, y = r.y + r.height / 2; const alvo = document.elementFromPoint(x, y);
          return !!r.width && !!alvo && (alvo === el || el.contains(alvo) || alvo.contains(el));
        }).length), { timeout: 20_000 }).toBe(0);
        await page.evaluate(() => document.fonts.ready);
        let antes = "", linhas: string[] = [];
        await expect.poll(async () => { await assentar(page); linhas = await retrato(); const j = linhas.join("\n"), igual = j === antes; antes = j; return igual; }, { intervals: [1200], timeout: 30_000 }).toBe(true);
        if (linhas.length < 15) faltou.push(`${w} ${t.nome}: tela quase vazia (${linhas.length} elementos)`);
        caixas[`${w}|${t.nome}`] = linhas;
        if (MODO === "fotos") {
          for (const tema of ["light", "dark"]) { await aplicarTema(page, tema); await assentar(page); await page.screenshot({ path: `${DEST}/${w}-${t.nome}-${tema}.png` }); }
          await aplicarTema(page, "light");
          for (const p of await medirLayout(page)) problemas.push(`${w} ${t.nome}: ${p}`);
          if (w < 600) {
            await page.evaluate(() => { const m = [...document.querySelectorAll<HTMLElement>("body *")].map((el) => [el, parseFloat(getComputedStyle(el).fontSize)] as const); for (const [el, px] of m) el.style.fontSize = `${px * 2}px`; });
            await assentar(page); await page.screenshot({ path: `${DEST}/${w}-${t.nome}-200.png` });
            const sobra = await rolagemLateral(page); if (sobra > 1) problemas.push(`${w} ${t.nome}: com letra a 200 %, rolagem lateral de ${sobra}px`);
          }
        }
      } catch (e) { faltou.push(`${w} ${t.nome} (${rota}): ${String(e).replace(/\u001b\[[0-9;]*m/g, "").split("\n").slice(0, 3).join(" ").slice(0, 260)}`); await page.screenshot({ path: `${DEST}/${w}-${t.nome}-ERRO.png` }).catch(() => undefined); }
    }
  }
  writeFileSync(`${DEST}/${perfil}.json`, JSON.stringify({ perfil, caixas, problemas, faltou, esperadas: LARGURAS[perfil].length * TELAS.length }));
  expect(faltou, "telas que não abriram").toEqual([]);
});

