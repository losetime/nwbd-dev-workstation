-- 0027 统一 actor 身份：人 / 智能体 / 系统
--
-- 平台拥有状态，agent 只是受策略约束的参与者。人类与智能体统一到 actor，
-- 任务、事件、审计后续都引用 actor；app_user 暂时作为人的资料表（human_profile 关联）。
-- 首批内置三个智能体：流程管家 / 周报执行者 / 复核者。

CREATE TABLE actor (
    id         VARCHAR(26) PRIMARY KEY,
    kind       VARCHAR(16) NOT NULL CHECK (kind IN ('human', 'agent', 'system')),
    name       VARCHAR(128) NOT NULL,
    status     VARCHAR(16) NOT NULL DEFAULT '启用' CHECK (status IN ('启用', '停用')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE human_profile (
    actor_id VARCHAR(26) PRIMARY KEY REFERENCES actor (id) ON DELETE CASCADE,
    user_id  VARCHAR(26) NOT NULL UNIQUE REFERENCES app_user (id) ON DELETE CASCADE
);

CREATE TABLE agent_profile (
    actor_id       VARCHAR(26) PRIMARY KEY REFERENCES actor (id) ON DELETE CASCADE,
    role           VARCHAR(24) NOT NULL CHECK (role IN ('orchestrator', 'executor', 'reviewer')),
    capabilities   TEXT[] NOT NULL DEFAULT '{}',
    model_provider VARCHAR(32) NOT NULL DEFAULT '',
    model_name     VARCHAR(64) NOT NULL DEFAULT '',
    tool_policy    JSONB NOT NULL DEFAULT '{}'::jsonb,
    concurrency    INTEGER NOT NULL DEFAULT 1,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 智能体令牌：只存哈希，带作用域与项目范围，可吊销
CREATE TABLE actor_token (
    id           VARCHAR(26) PRIMARY KEY,
    actor_id     VARCHAR(26) NOT NULL REFERENCES actor (id) ON DELETE CASCADE,
    label        VARCHAR(64) NOT NULL DEFAULT '',
    token_hash   VARCHAR(64) NOT NULL UNIQUE,
    scopes       TEXT[] NOT NULL DEFAULT '{}',
    project_ids  TEXT[] NOT NULL DEFAULT '{}',
    expires_at   TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 把现有人员回填成 human actor（ID 与 app_user 保持一致）
INSERT INTO actor (id, kind, name, status)
SELECT u.id, 'human', u.name,
       CASE WHEN u.status = '在职' THEN '启用' ELSE '停用' END
FROM app_user u
ON CONFLICT (id) DO NOTHING;

INSERT INTO human_profile (actor_id, user_id)
SELECT u.id, u.id FROM app_user u
ON CONFLICT (actor_id) DO NOTHING;

-- 首批内置智能体
INSERT INTO actor (id, kind, name, status) VALUES
    ('agent_orchestrator_000001', 'agent', '流程管家', '启用'),
    ('agent_executor_0000001', 'agent', '周报执行者', '启用'),
    ('agent_reviewer_0000001', 'agent', '复核者', '启用')
ON CONFLICT (id) DO NOTHING;

INSERT INTO agent_profile (actor_id, role, capabilities, model_provider, model_name) VALUES
    ('agent_orchestrator_000001', 'orchestrator', '{plan.propose,task.propose,gate.evaluate}', 'opencode-go', 'deepseek-v4.1-flash'),
    ('agent_executor_0000001', 'executor', '{doc.write,report.weekly}', 'opencode-go', 'deepseek-v4.1-flash'),
    ('agent_reviewer_0000001', 'reviewer', '{review}', 'opencode-go', 'deepseek-v4.1-flash')
ON CONFLICT (actor_id) DO NOTHING;
