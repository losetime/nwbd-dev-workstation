-- 0054 任务对话：会话、消息、对话任务
--
-- 对话按任务一条会话，OpenCode session id 存在 task 上；
-- 每条消息一个 job，runner 起临时容器执行，工作区持久保留，任务完成后清理。

ALTER TABLE task ADD COLUMN chat_session_id VARCHAR(80) NOT NULL DEFAULT '';

ALTER TABLE run DROP CONSTRAINT IF EXISTS run_executor_kind_check;
ALTER TABLE run ADD CONSTRAINT run_executor_kind_check
    CHECK (executor_kind IN ('human', 'agent', 'external', 'reviewer', 'chat'));

CREATE TABLE task_message (
    id         VARCHAR(26) PRIMARY KEY,
    task_id    VARCHAR(26) NOT NULL REFERENCES task (id) ON DELETE CASCADE,
    role       VARCHAR(16) NOT NULL CHECK (role IN ('user', 'assistant')),
    source     VARCHAR(16) NOT NULL DEFAULT 'chat' CHECK (source IN ('chat', 'execution')),
    content    TEXT NOT NULL DEFAULT '',
    job_id     VARCHAR(26),
    created_by VARCHAR(26) REFERENCES app_user (id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_task_message_task ON task_message (task_id, created_at);

CREATE TABLE task_chat_job (
    id         VARCHAR(26) PRIMARY KEY,
    task_id    VARCHAR(26) NOT NULL REFERENCES task (id) ON DELETE CASCADE,
    message_id VARCHAR(26) REFERENCES task_message (id) ON DELETE CASCADE,
    kind       VARCHAR(16) NOT NULL DEFAULT 'chat' CHECK (kind IN ('chat', 'save')),
    status     VARCHAR(16) NOT NULL DEFAULT '排队' CHECK (status IN ('排队', '运行中', '成功', '失败')),
    claimed_at TIMESTAMPTZ,
    error      VARCHAR(500) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ
);

CREATE INDEX ix_task_chat_job_pending ON task_chat_job (created_at)
    WHERE status IN ('排队', '运行中');
