-- 0043 M7：任务技能输入区与平台执行状态
--
-- 技能输入与任务产出分离：输入文件单独存，任务完成后清理文件内容、保留元数据。
-- agent_state 表示平台执行状态：'' / 待执行 / 执行中 / 待补充。

ALTER TABLE task ADD COLUMN agent_state VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE task ADD COLUMN input_request_id VARCHAR(26);

CREATE TABLE task_skill_input_request (
    id           VARCHAR(26) PRIMARY KEY,
    task_id      VARCHAR(26) NOT NULL REFERENCES task (id) ON DELETE CASCADE,
    round        INTEGER NOT NULL DEFAULT 1,
    status       VARCHAR(16) NOT NULL DEFAULT '待补充',
    message      VARCHAR(1000) NOT NULL DEFAULT '',
    note         TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    submitted_at TIMESTAMPTZ,
    submitted_by VARCHAR(26) REFERENCES app_user (id),
    CHECK (status IN ('待补充', '已提交'))
);

CREATE INDEX ix_skill_input_request_task ON task_skill_input_request (task_id, round DESC);
CREATE UNIQUE INDEX ux_skill_input_request_open ON task_skill_input_request (task_id)
    WHERE status = '待补充';

CREATE TABLE task_skill_input_file (
    id           VARCHAR(26) PRIMARY KEY,
    request_id   VARCHAR(26) NOT NULL REFERENCES task_skill_input_request (id) ON DELETE CASCADE,
    task_id      VARCHAR(26) NOT NULL REFERENCES task (id) ON DELETE CASCADE,
    name         VARCHAR(255) NOT NULL,
    content_type VARCHAR(128) NOT NULL DEFAULT '',
    size_bytes   BIGINT NOT NULL DEFAULT 0,
    content      BYTEA NOT NULL DEFAULT ''::bytea,
    uploaded_by  VARCHAR(26) REFERENCES app_user (id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at   TIMESTAMPTZ
);

CREATE INDEX ix_skill_input_file_task ON task_skill_input_file (task_id);
CREATE INDEX ix_skill_input_file_request ON task_skill_input_file (request_id);
