-- 0033 任务来源决策：同一提议生成的同名任务只建一次
--
-- 审批通过后由 worker 按 playbook 模板建任务；如果执行中途崩溃重试，
-- 用 (decision_id, name) 唯一约束兜底，避免重复下发。

ALTER TABLE task ADD COLUMN decision_id VARCHAR(26);

CREATE UNIQUE INDEX ux_task_decision_name ON task (decision_id, name) WHERE decision_id IS NOT NULL;
