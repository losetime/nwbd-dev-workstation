-- 0073 外部入站事项：采购比价通知 / 质量审查不通过通知
-- 统一承接外部平台推送的待办事项（幂等、可追溯）。

CREATE TABLE inbound_notice (
    id                VARCHAR(26) PRIMARY KEY,
    source            VARCHAR(32) NOT NULL,
    kind              VARCHAR(32) NOT NULL,
    external_event_id VARCHAR(128) NOT NULL,
    project_id        VARCHAR(26) NOT NULL REFERENCES project (id) ON DELETE CASCADE,
    task_id           VARCHAR(26) REFERENCES task (id) ON DELETE CASCADE,
    target_user_id    VARCHAR(26) NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
    title             VARCHAR(255) NOT NULL,
    content           VARCHAR(1000) NOT NULL DEFAULT '',
    file_url          VARCHAR(1024) NOT NULL DEFAULT '',
    status            VARCHAR(16) NOT NULL DEFAULT '待处理'
        CHECK (status IN ('待处理', '已确认', '已拒绝')),
    reject_reason     VARCHAR(1000) NOT NULL DEFAULT '',
    decided_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source, external_event_id)
);

CREATE INDEX ix_inbound_notice_target_status
    ON inbound_notice (target_user_id, status, created_at DESC);
CREATE INDEX ix_inbound_notice_project ON inbound_notice (project_id);
CREATE INDEX ix_inbound_notice_task ON inbound_notice (task_id);
