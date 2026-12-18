-- 0103 跨工作台 RabbitMQ 消息：事务性发件箱、消费幂等与辅助任务准备任务
--
-- 旧的跨工作台 HTTP 通知/入站接口已下线，统一改为 RabbitMQ 固定 JSON 消息契约。
-- 业务状态变更与 mq_outbox 写入在同一事务内完成，由 worker 中继可靠投递。

CREATE TABLE IF NOT EXISTS mq_outbox (
    id            VARCHAR(26) PRIMARY KEY,
    event_key     VARCHAR(255) NOT NULL,
    event_type    VARCHAR(120) NOT NULL,
    target_queue  VARCHAR(160) NOT NULL,
    payload       JSONB        NOT NULL,
    status        VARCHAR(16)  NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'sent', 'failed')),
    attempts      INTEGER      NOT NULL DEFAULT 0,
    last_error    TEXT         NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    sent_at       TIMESTAMPTZ,
    next_retry_at TIMESTAMPTZ,
    UNIQUE (event_key, target_queue)
);

CREATE INDEX IF NOT EXISTS ix_mq_outbox_pending
    ON mq_outbox (status, next_retry_at, created_at);

-- 消费幂等：同一 eventType + eventKey 只处理一次。
CREATE TABLE IF NOT EXISTS mq_processed_event (
    event_type   VARCHAR(120) NOT NULL,
    event_key    VARCHAR(255) NOT NULL,
    message_id   VARCHAR(64)  NOT NULL DEFAULT '',
    processed_at TIMESTAMPTZ  NOT NULL DEFAULT now(),
    PRIMARY KEY (event_type, event_key)
);

-- 采购比价入站后的智能核对辅助任务准备作业（可重试、重启不丢）。
CREATE TABLE IF NOT EXISTS task_assist_prepare_job (
    id            VARCHAR(26)  PRIMARY KEY,
    project_id    VARCHAR(26)  NOT NULL REFERENCES project (id) ON DELETE CASCADE,
    task_id       VARCHAR(26)  NOT NULL REFERENCES task (id) ON DELETE CASCADE,
    event_id      VARCHAR(128) NOT NULL,
    file_url      VARCHAR(1024) NOT NULL DEFAULT '',
    status        VARCHAR(16)  NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'running', 'done', 'failed')),
    attempts      INTEGER      NOT NULL DEFAULT 0,
    last_error    TEXT         NOT NULL DEFAULT '',
    next_retry_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    finished_at   TIMESTAMPTZ,
    UNIQUE (task_id, event_id)
);

CREATE INDEX IF NOT EXISTS ix_task_assist_prepare_pending
    ON task_assist_prepare_job (status, next_retry_at, created_at);
