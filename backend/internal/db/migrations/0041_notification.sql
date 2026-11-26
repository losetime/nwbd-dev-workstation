-- 0041 工作台站内通知
--
-- 通知按人存储，dedupe_key 保证同一件事只提醒一次；
-- 例外、待确认、指派、返工等由 worker 扫描或动作发生时写入。

CREATE TABLE notification (
    id          VARCHAR(26) PRIMARY KEY,
    user_id     VARCHAR(26) NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
    kind        VARCHAR(32) NOT NULL,
    title       VARCHAR(255) NOT NULL,
    body        VARCHAR(1000) NOT NULL DEFAULT '',
    link        VARCHAR(255) NOT NULL DEFAULT '',
    dedupe_key  VARCHAR(160) NOT NULL,
    read_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, dedupe_key)
);

CREATE INDEX ix_notification_user ON notification (user_id, created_at DESC);
CREATE INDEX ix_notification_unread ON notification (user_id) WHERE read_at IS NULL;
