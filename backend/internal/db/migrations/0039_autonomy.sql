-- 0039 M5 受控自治：总开关、项目开关、自动动作审计与回滚
--
-- 自治动作只对「全局开启 + 项目开启 + 动作开启」的项目生效；
-- 每次自动动作写 autonomy_action（前后状态），可回滚、可审计。
-- 高风险动作仍走 decision 的 L2/L3 人工确认，不受这里影响。

CREATE TABLE autonomy_setting (
    scope       VARCHAR(32) PRIMARY KEY,             -- 'global' 或 项目 ID
    enabled     BOOLEAN NOT NULL DEFAULT false,
    actions     JSONB NOT NULL DEFAULT '{}'::jsonb,  -- 全局动作开关
    note        VARCHAR(255) NOT NULL DEFAULT '',
    updated_by  VARCHAR(26) REFERENCES app_user (id),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO autonomy_setting (scope, enabled, actions, note)
VALUES ('global', true,
        '{"weekly_report.create":true,"task.mark_delayed":true}'::jsonb,
        '全局开关默认开启；项目默认关闭，需要逐项目启用');

CREATE TABLE autonomy_action (
    id           VARCHAR(26) PRIMARY KEY,
    project_id   VARCHAR(26) NOT NULL REFERENCES project (id) ON DELETE CASCADE,
    action       VARCHAR(48) NOT NULL,
    target_type  VARCHAR(32) NOT NULL,
    target_id    VARCHAR(64) NOT NULL,
    level        VARCHAR(4) NOT NULL DEFAULT 'L1',
    status       VARCHAR(16) NOT NULL DEFAULT '已执行',
    summary      VARCHAR(255) NOT NULL DEFAULT '',
    before       JSONB NOT NULL DEFAULT '{}'::jsonb,
    after        JSONB NOT NULL DEFAULT '{}'::jsonb,
    reversible   BOOLEAN NOT NULL DEFAULT true,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    rolled_back_at TIMESTAMPTZ,
    rolled_back_by VARCHAR(26) REFERENCES app_user (id),
    rollback_note  VARCHAR(255) NOT NULL DEFAULT '',
    CHECK (status IN ('已执行', '已回滚', '回滚失败'))
);

-- 同一动作对同一目标只保留一条有效记录，避免重复扫描重复执行。
CREATE UNIQUE INDEX ux_autonomy_action_active
    ON autonomy_action (action, target_id) WHERE status = '已执行';
CREATE INDEX ix_autonomy_action_project ON autonomy_action (project_id, created_at DESC);
CREATE INDEX ix_autonomy_action_time ON autonomy_action (created_at DESC);
