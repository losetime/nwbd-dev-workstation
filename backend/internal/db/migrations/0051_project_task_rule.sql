-- 0051 项目执行规则：按里程碑配置执行方式与默认负责人
--
-- 取代 0050 的 project_task_mode：增加 stage_key 与 owner_id。
-- stage_key 为空表示项目级兜底；解析顺序：里程碑规则 > 项目级规则 > 默认。

DROP TABLE IF EXISTS project_task_mode;

CREATE TABLE project_task_rule (
    project_id     VARCHAR(26) NOT NULL REFERENCES project (id) ON DELETE CASCADE,
    stage_key      VARCHAR(40) NOT NULL DEFAULT '',
    task_type_code VARCHAR(16) NOT NULL,
    mode           VARCHAR(16) NOT NULL CHECK (mode IN ('agent', 'human')),
    owner_id       VARCHAR(26) REFERENCES app_user (id),
    updated_by     VARCHAR(26) REFERENCES app_user (id),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, stage_key, task_type_code)
);
