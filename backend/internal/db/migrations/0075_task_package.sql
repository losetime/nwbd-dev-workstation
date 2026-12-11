-- 0075 开发任务包：编码/自测试任务按模块拆解
--
-- 只用于 TT18 编码、TT19 自测试。
-- 与子任务（task_subtask）完全解耦，不建立任何外键或关联，方便以后下线子任务。

CREATE TABLE task_package (
    id           VARCHAR(26) PRIMARY KEY,
    task_id      VARCHAR(26) NOT NULL REFERENCES task (id) ON DELETE CASCADE,
    seq          INT NOT NULL DEFAULT 0,
    module_name  VARCHAR(128) NOT NULL,
    module_path  VARCHAR(256) NOT NULL DEFAULT '',
    scope        JSONB NOT NULL DEFAULT '{}'::jsonb,
    requirements JSONB NOT NULL DEFAULT '[]'::jsonb,
    design       JSONB NOT NULL DEFAULT '[]'::jsonb,
    stack        JSONB NOT NULL DEFAULT '{}'::jsonb,
    steps        JSONB NOT NULL DEFAULT '[]'::jsonb,
    acceptance   JSONB NOT NULL DEFAULT '[]'::jsonb,
    status       VARCHAR(16) NOT NULL DEFAULT '待执行'
        CHECK (status IN ('待执行', '执行中', '待复核', '已通过')),
    created_by   VARCHAR(26) REFERENCES app_user (id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (task_id, module_name)
);

CREATE INDEX ix_task_package_task ON task_package (task_id, seq, created_at);
