-- 0050 项目级任务执行方式配置
--
-- 任务类型默认 agent，项目可按类型覆盖为人工；任务上仍可单独切换。
-- 只影响新建任务，存量任务不追溯。

CREATE TABLE project_task_mode (
    project_id     VARCHAR(26) NOT NULL REFERENCES project (id) ON DELETE CASCADE,
    task_type_code VARCHAR(16) NOT NULL,
    mode           VARCHAR(16) NOT NULL CHECK (mode IN ('agent', 'human')),
    updated_by     VARCHAR(26) REFERENCES app_user (id),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, task_type_code)
);
