-- 0105 通用工作台间消息入站收件箱：质量部等外部工作台通用消息按 (messageId, staffId) 幂等落库
--
-- 固定契约事件（含 eventType）仍走 mq_processed_event / inbound_notice；
-- 通用消息（无 eventType、recipients 非空）独立写入本表，并尝试匹配本地在职账号投递站内通知。

CREATE TABLE IF NOT EXISTS workbench_inbox_message (
    id                BIGSERIAL    PRIMARY KEY,
    message_id        VARCHAR(64)  NOT NULL,
    target_staff_id   VARCHAR(64)  NOT NULL,
    target_name       VARCHAR(128) NOT NULL DEFAULT '',
    dept_id           VARCHAR(128) NOT NULL DEFAULT '',
    workbench         VARCHAR(32)  NOT NULL DEFAULT '',
    sender_workbench  VARCHAR(64)  NOT NULL,
    sender_name       VARCHAR(128) NOT NULL,
    sender_staff_id   VARCHAR(64)  NOT NULL DEFAULT '',
    event_key         VARCHAR(128) NOT NULL DEFAULT '',
    title             VARCHAR(256) NOT NULL,
    content           TEXT         NOT NULL DEFAULT '',
    link              VARCHAR(512) NOT NULL DEFAULT '',
    sent_at           TIMESTAMPTZ,
    received_at       TIMESTAMPTZ  NOT NULL DEFAULT now(),
    notified_at       TIMESTAMPTZ,
    notified_user_id  VARCHAR(26),
    read_at           TIMESTAMPTZ,
    UNIQUE (message_id, target_staff_id)
);

CREATE INDEX IF NOT EXISTS ix_workbench_inbox_staff
    ON workbench_inbox_message (target_staff_id, received_at DESC);

CREATE INDEX IF NOT EXISTS ix_workbench_inbox_unnotified
    ON workbench_inbox_message (target_staff_id, id)
    WHERE notified_at IS NULL;
