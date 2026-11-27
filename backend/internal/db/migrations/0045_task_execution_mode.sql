-- 0045 任务执行方式：agent / human
--
-- 执行方式与"绑没绑技能"无关：任务默认 agent 执行；人工创建时可选人工。
-- 执行者不再由任务类型指定，runner 认领时写入 executor_actor_id。
-- 内置提示词模板下线，技能统一走技能库（agent_skill 表删除）。

ALTER TABLE task ADD COLUMN execution_mode VARCHAR(16) NOT NULL DEFAULT 'agent';
ALTER TABLE task ADD CONSTRAINT task_execution_mode_check CHECK (execution_mode IN ('agent', 'human'));

CREATE INDEX ix_task_claim ON task (created_at)
    WHERE execution_mode = 'agent' AND COALESCE(review_status, '') = '';

-- 任务类型不再绑定默认执行者；列保留但清空，避免旧逻辑误用。
UPDATE task_type SET executor_actor_id = NULL;

DROP TABLE IF EXISTS agent_skill;
