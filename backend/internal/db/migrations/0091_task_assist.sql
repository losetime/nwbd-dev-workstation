-- 任务辅助任务（assist task）
--
-- 采购比价通知到达后，平台在对应 TT34 任务下自动创建/覆盖一条辅助任务，
-- 由 runner 调用 hardware-procurement-review 技能生成核对结果。
-- 同一 task_id + kind 只保留最新一次，不保留历史。

CREATE TABLE IF NOT EXISTS task_assist_task (
    id VARCHAR(26) PRIMARY KEY,
    task_id VARCHAR(26) NOT NULL REFERENCES task(id) ON DELETE CASCADE,
    kind VARCHAR(40) NOT NULL,
    skill_name VARCHAR(120) NOT NULL DEFAULT '',
    source_type VARCHAR(40) NOT NULL DEFAULT '',
    source_event_id VARCHAR(120) NOT NULL DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT '待执行',
    input_result_name VARCHAR(255) NOT NULL DEFAULT '',
    input_result BYTEA,
    input_contract_name VARCHAR(255) NOT NULL DEFAULT '',
    input_contract BYTEA,
    input_plan_name VARCHAR(255) NOT NULL DEFAULT '',
    input_plan BYTEA,
    result_file_name VARCHAR(255) NOT NULL DEFAULT '',
    result_content BYTEA,
    summary JSONB NOT NULL DEFAULT '{}'::jsonb,
    error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ,
    UNIQUE (task_id, kind)
);

CREATE INDEX IF NOT EXISTS ix_task_assist_status ON task_assist_task (status, created_at);
