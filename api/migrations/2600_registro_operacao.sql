-- +goose Up
-- REG-01: o código da operação (o mesmo da resposta e do log) fica junto do que ela gravou. Coluna nula, sem padrão e sem
-- preenchimento do passado: só o catálogo muda, sem reescrever as tabelas. O lock_timeout desiste em vez de enfileirar as
-- vendas atrás desta trava. A trilha de acesso (acesso_log) tem cadeia de verificação e não muda.
SET LOCAL lock_timeout = '10s';
ALTER TABLE audit_log ADD COLUMN operacao_id text;
ALTER TABLE eventos ADD COLUMN operacao_id text;
ALTER TABLE plataforma_auditoria ADD COLUMN operacao_id text;
-- o código da própria entrega: liga o que o consumidor gravou ao evento (e, por eventos.operacao_id, à tela)
ALTER TABLE evento_entregas ADD COLUMN operacao_id text;
GRANT UPDATE (operacao_id) ON evento_entregas TO nitrous_sys;
-- o nitrous_sys grava a auditoria do login coluna a coluna (0067)
GRANT INSERT (operacao_id) ON audit_log TO nitrous_sys;

-- +goose Down
ALTER TABLE evento_entregas DROP COLUMN operacao_id;
ALTER TABLE plataforma_auditoria DROP COLUMN operacao_id;
ALTER TABLE eventos DROP COLUMN operacao_id;
ALTER TABLE audit_log DROP COLUMN operacao_id;
