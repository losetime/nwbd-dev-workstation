-- 0029 事件、决策、执行与门禁
--
-- domain_event：append-only 的领域事件，控制面的审计与回放底座。
-- decision：智能体的提议/批准/执行记录，所有自动动作先写这里。
-- run / review / gate：执行面与门禁的骨架，M0 先建结构，M2 起使用。

CREATE TABLE domain_event (
    id             VARCHAR(26) PRIMARY KEY,
    type           VARCHAR(48) NOT NULL,
    aggregate_type VARCHAR(24) NOT NULL,
    aggregate_id   VARCHAR(26) NOT NULL,
    project_id     VARCHAR(26),
    actor_type     VARCHAR(16) NOT NULL DEFAULT 'system' CHECK (actor_type IN ('human', 'agent', 'system')),
    actor_id       VARCHAR(26) NOT NULL DEFAULT '',
    payload        JSONB NOT NULL DEFAULT '{}'::jsonb,
    occurred_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at   TIMESTAMPTZ,
    attempts       INTEGER NOT NULL DEFAULT 0,
    last_error     VARCHAR(500) NOT NULL DEFAULT ''
);

CREATE INDEX ix_domain_event_pending ON domain_event (occurred_at) WHERE processed_at IS NULL;
CREATE INDEX ix_domain_event_project ON domain_event (project_id, occurred_at DESC);

-- 同一事件 + 处理器只处理一次
CREATE TABLE event_consumer (
    event_id     VARCHAR(26) NOT NULL REFERENCES domain_event (id) ON DELETE CASCADE,
    handler      VARCHAR(48) NOT NULL,
    status       VARCHAR(16) NOT NULL DEFAULT 'done',
    processed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, handler)
);

CREATE TABLE decision (
    id              VARCHAR(26) PRIMARY KEY,
    agent_id        VARCHAR(26) NOT NULL REFERENCES actor (id),
    event_id        VARCHAR(26) REFERENCES domain_event (id) ON DELETE SET NULL,
    project_id      VARCHAR(26) REFERENCES project (id) ON DELETE CASCADE,
    action          VARCHAR(48) NOT NULL,
    target_type     VARCHAR(24) NOT NULL DEFAULT '',
    target_id       VARCHAR(26) NOT NULL DEFAULT '',
    title           VARCHAR(255) NOT NULL DEFAULT '',
    reason          TEXT NOT NULL DEFAULT '',
    evidence        JSONB NOT NULL DEFAULT '{}'::jsonb,
    payload         JSONB NOT NULL DEFAULT '{}'::jsonb,
    status          VARCHAR(16) NOT NULL DEFAULT '提议' CHECK (status IN ('提议', '已批准', '已拒绝', '已执行', '失败')),
    risk_level      VARCHAR(8) NOT NULL DEFAULT 'L1',
    idempotency_key VARCHAR(120) NOT NULL UNIQUE,
    proposed_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_by      VARCHAR(26),
    decided_at      TIMESTAMPTZ,
    executed_at     TIMESTAMPTZ,
    error           VARCHAR(500) NOT NULL DEFAULT ''
);

CREATE INDEX ix_decision_pending ON decision (status, proposed_at DESC);
CREATE INDEX ix_decision_project ON decision (project_id, proposed_at DESC);

CREATE TABLE run (
    id                VARCHAR(26) PRIMARY KEY,
    task_id           VARCHAR(26) NOT NULL REFERENCES task (id) ON DELETE CASCADE,
    attempt           INTEGER NOT NULL DEFAULT 0,
    executor_actor_id VARCHAR(26) REFERENCES actor (id),
    executor_kind     VARCHAR(16) NOT NULL DEFAULT 'human' CHECK (executor_kind IN ('human', 'agent', 'external')),
    model_provider    VARCHAR(32) NOT NULL DEFAULT '',
    model_name        VARCHAR(64) NOT NULL DEFAULT '',
    status            VARCHAR(16) NOT NULL DEFAULT '排队' CHECK (status IN ('排队', '运行中', '成功', '失败', '取消')),
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    cost_usd          NUMERIC(12, 6) NOT NULL DEFAULT 0,
    log_ref           VARCHAR(255) NOT NULL DEFAULT '',
    error             VARCHAR(500) NOT NULL DEFAULT '',
    started_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at       TIMESTAMPTZ
);

CREATE INDEX ix_run_task ON run (task_id, started_at DESC);

CREATE TABLE review (
    id                VARCHAR(26) PRIMARY KEY,
    task_id           VARCHAR(26) NOT NULL REFERENCES task (id) ON DELETE CASCADE,
    run_id            VARCHAR(26) REFERENCES run (id) ON DELETE SET NULL,
    reviewer_actor_id VARCHAR(26) REFERENCES actor (id),
    verdict           VARCHAR(16) NOT NULL CHECK (verdict IN ('通过', '返工', '拒绝')),
    comments          TEXT NOT NULL DEFAULT '',
    evidence          JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE gate (
    id          VARCHAR(26) PRIMARY KEY,
    project_id  VARCHAR(26) NOT NULL REFERENCES project (id) ON DELETE CASCADE,
    stage_key   VARCHAR(64) NOT NULL,
    status      VARCHAR(16) NOT NULL DEFAULT '待评估' CHECK (status IN ('待评估', '通过', '驳回', '自动通过')),
    risk_level  VARCHAR(8) NOT NULL DEFAULT 'L1',
    criteria    JSONB NOT NULL DEFAULT '{}'::jsonb,
    result      JSONB NOT NULL DEFAULT '{}'::jsonb,
    decided_by  VARCHAR(26),
    decided_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_gate_project ON gate (project_id, created_at DESC);
