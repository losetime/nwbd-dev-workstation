-- 0101 钉钉审批实例本地快照缓存
-- 所有审批查询/状态展示优先读本地缓存；钉钉只在事件触发、人工刷新或首次回填时调用。

CREATE TABLE IF NOT EXISTS approval_cache (
    instance_id             VARCHAR(128) PRIMARY KEY,
    process_code            VARCHAR(128) NOT NULL DEFAULT '',
    biz_type                VARCHAR(24)  NOT NULL DEFAULT 'unknown',
    title                   TEXT         NOT NULL DEFAULT '',
    status                  VARCHAR(32)  NOT NULL DEFAULT '',
    result                  VARCHAR(32)  NOT NULL DEFAULT '',
    business_id             VARCHAR(128) NOT NULL DEFAULT '',
    originator_user_id      VARCHAR(64)  NOT NULL DEFAULT '',
    originator_dept_id      VARCHAR(64)  NOT NULL DEFAULT '',
    project_code            VARCHAR(64)  NOT NULL DEFAULT '',
    current_node            VARCHAR(128) NOT NULL DEFAULT '',
    current_node_name       VARCHAR(255) NOT NULL DEFAULT '',
    form_values             JSONB        NOT NULL DEFAULT '[]'::jsonb,
    tasks                   JSONB        NOT NULL DEFAULT '[]'::jsonb,
    operations              JSONB        NOT NULL DEFAULT '[]'::jsonb,
    ding_created_at         TIMESTAMPTZ,
    ding_finished_at        TIMESTAMPTZ,
    details_fetched_at      TIMESTAMPTZ,
    fetched_at              TIMESTAMPTZ,
    fetch_source            VARCHAR(16)  NOT NULL DEFAULT '',
    last_event_at           TIMESTAMPTZ,
    last_event_type         VARCHAR(64)  NOT NULL DEFAULT '',
    last_event_id           VARCHAR(128) NOT NULL DEFAULT '',
    refresh_lease_until     TIMESTAMPTZ,
    refresh_owner           VARCHAR(64)  NOT NULL DEFAULT '',
    applied_at              TIMESTAMPTZ,
    apply_error             TEXT         NOT NULL DEFAULT '',
    apply_retry_count       INTEGER      NOT NULL DEFAULT 0,
    next_retry_at           TIMESTAMPTZ,
    last_manual_refresh_at  TIMESTAMPTZ,
    payload_version         INTEGER      NOT NULL DEFAULT 1,
    created_at              TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ  NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS ix_approval_cache_contract_code
    ON approval_cache (process_code, project_code)
    WHERE biz_type = 'contract' AND project_code <> '';

CREATE INDEX IF NOT EXISTS ix_approval_cache_biz_status
    ON approval_cache (biz_type, status);

CREATE INDEX IF NOT EXISTS ix_approval_cache_apply_retry
    ON approval_cache (next_retry_at)
    WHERE next_retry_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS approval_sync_state (
    key         VARCHAR(64) PRIMARY KEY,
    value       JSONB       NOT NULL DEFAULT '{}'::jsonb,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
