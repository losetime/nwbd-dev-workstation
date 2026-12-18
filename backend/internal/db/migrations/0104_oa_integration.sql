-- 0104 总体工作台对接：本地用户身份扩展、会话来源、任务镜像与发件箱
--
-- 所有新功能由环境变量开关控制（默认关闭），关闭时保持原有本地身份/权限/任务行为。

-- 1) app_user 扩展：staff_id 作为总体外部唯一键（可空，部分唯一索引）；dingtalk_userid 允许为空
ALTER TABLE app_user ADD COLUMN IF NOT EXISTS staff_id VARCHAR(64);
ALTER TABLE app_user ADD COLUMN IF NOT EXISTS sub_unit_id VARCHAR(128);
ALTER TABLE app_user ADD COLUMN IF NOT EXISTS role_ids TEXT[] NOT NULL DEFAULT '{}';
ALTER TABLE app_user ADD COLUMN IF NOT EXISTS oa_capabilities JSONB NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE app_user ADD COLUMN IF NOT EXISTS oa_synced_at TIMESTAMPTZ;

ALTER TABLE app_user ALTER COLUMN dingtalk_userid DROP NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS ux_app_user_staff_id
    ON app_user (staff_id) WHERE staff_id IS NOT NULL;

-- 2) auth_token 增加会话来源（sso / dingtalk / login / switch / nwai 等）
ALTER TABLE auth_token ADD COLUMN IF NOT EXISTS source VARCHAR(16) NOT NULL DEFAULT 'login';

-- 3) 任务映射与同步状态
CREATE TABLE IF NOT EXISTS oa_task_mirror (
    id              VARCHAR(26)  PRIMARY KEY,
    task_id         VARCHAR(26)  NOT NULL UNIQUE REFERENCES task (id) ON DELETE CASCADE,
    oa_code         VARCHAR(32)  UNIQUE,
    sync_state      VARCHAR(16)  NOT NULL DEFAULT 'pending'
                    CHECK (sync_state IN ('pending', 'synced', 'skipped', 'failed')),
    last_status     VARCHAR(24)  NOT NULL DEFAULT '',
    last_progress   INTEGER      NOT NULL DEFAULT 0,
    last_request_id VARCHAR(96)  NOT NULL DEFAULT '',
    last_error      TEXT         NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS ix_oa_task_mirror_state ON oa_task_mirror (sync_state);

-- 4) 总体任务 API 发件箱（create / report_progress / report_status）
CREATE TABLE IF NOT EXISTS oa_outbox (
    id            VARCHAR(26)  PRIMARY KEY,
    task_id       VARCHAR(26)  NOT NULL REFERENCES task (id) ON DELETE CASCADE,
    request_id    VARCHAR(96)  NOT NULL,
    kind          VARCHAR(32)  NOT NULL
                  CHECK (kind IN ('create', 'report_progress', 'report_status')),
    payload       JSONB        NOT NULL DEFAULT '{}'::jsonb,
    status        VARCHAR(16)  NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'done', 'failed')),
    attempts      INTEGER      NOT NULL DEFAULT 0,
    last_error    TEXT         NOT NULL DEFAULT '',
    next_retry_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    sent_at       TIMESTAMPTZ,
    UNIQUE (task_id, request_id)
);

CREATE INDEX IF NOT EXISTS ix_oa_outbox_pending
    ON oa_outbox (status, next_retry_at, created_at);
