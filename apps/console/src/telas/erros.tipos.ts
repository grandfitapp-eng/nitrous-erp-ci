// Respostas das rotas de detalhe de «Erros e desempenho» (CD-48). A resposta base da tela continua em ../tipos.

export type ErroOrigem = "api" | "interface" | "tarefas";

export type IssueLigada = { numero: number; url: string; situacao?: "nova" | "em_construcao" | "em_producao" | "fechada" };

export type ProblemaErro = {
  codigo: string;
  titulo: string;
  local: string;
  eventos: number;
  usuarios_afetados: number;
  visto_por_ultimo: string;
  link?: string;
  origem: ErroOrigem;
  versao?: string;
  empresas?: number;
  issue?: IssueLigada;
};

export type ErrosProblemas = {
  configurado: boolean;
  disponivel: boolean;
  total: number;
  itens: ProblemaErro[];
  versao_visivel: boolean;
  empresas_visivel: boolean;
  issues_configurado: boolean;
  tarefas_incompleta: boolean;
};

export type ErrosPorDia = { visivel: boolean; disponivel: boolean; dias: string[]; api: number[]; interface: number[] };

export type ProblemaDetalhe = ProblemaErro & {
  empresas_nomes: string[];
  empresas_mais: boolean;
  evento_disponivel: boolean;
  evento_em?: string;
  requisicao_id?: string;
  tarefa?: string;
};
