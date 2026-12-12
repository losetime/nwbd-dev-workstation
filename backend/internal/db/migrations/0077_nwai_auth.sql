-- 0077 nwai 本地执行端：浏览器授权码（PKCE）
--
-- 流程：CLI 打开 /nwai/authorize → 已登录用户在浏览器点「允许」→ 生成一次性授权码
--       → 重定向回 127.0.0.1 回调 → CLI 用 code + code_verifier 换设备 token。
-- 授权码只存哈希，一次性、5 分钟过期。

CREATE TABLE nwai_auth_code (
    id             VARCHAR(26) PRIMARY KEY,
    code_hash      VARCHAR(64) NOT NULL UNIQUE,
    user_id        VARCHAR(26) NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
    device_name    VARCHAR(128) NOT NULL DEFAULT '',
    code_challenge VARCHAR(128) NOT NULL,
    redirect_uri   VARCHAR(255) NOT NULL,
    expires_at     TIMESTAMPTZ NOT NULL,
    used_at        TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_nwai_auth_code_expires ON nwai_auth_code (expires_at);
