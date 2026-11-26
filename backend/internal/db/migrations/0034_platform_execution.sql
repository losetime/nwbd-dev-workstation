-- 0034 M2：平台执行任务（项目周报）
--
-- task.executor_actor_id：任务交给哪个智能体执行；负责人仍是人（项目经理），
-- agent 在负责人名下执行，责任和权限不混。
-- task_artifact_blob：没有合同实例的平台自建项目也能保存产出。
-- run.lease_until：执行租约，worker 崩溃后任务可被重新认领。

INSERT INTO task_type (code, name, group_name, archive_stage, archive_folder, archive_target,
    archive_note, description, recommended_platform, recommended_model, sort_order, enabled)
VALUES ('TT34', '项目周报', '项目任务', '部门公共/其他', '项目周报', 'project',
    '每周项目进展', '平台智能体生成的周报', 'opencode-go', 'deepseek-v4.1-flash', 134, TRUE)
ON CONFLICT DO NOTHING;

ALTER TABLE task ADD COLUMN executor_actor_id VARCHAR(26) REFERENCES actor (id);
ALTER TABLE task ADD COLUMN executor_claimed_at TIMESTAMPTZ;
ALTER TABLE task ADD COLUMN executor_error VARCHAR(500) NOT NULL DEFAULT '';

CREATE INDEX ix_task_executor ON task (executor_actor_id) WHERE executor_actor_id IS NOT NULL;

CREATE TABLE task_artifact_blob (
    artifact_id VARCHAR(26) PRIMARY KEY REFERENCES task_artifact (id) ON DELETE CASCADE,
    content     BYTEA NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE run ADD COLUMN lease_until TIMESTAMPTZ;

CREATE UNIQUE INDEX ux_run_task_active ON run (task_id) WHERE status IN ('排队', '运行中');
