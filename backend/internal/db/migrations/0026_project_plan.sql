-- 0026 项目策划书
--
-- 「项目策划」任务的产出就是项目策划书（.docx）。上传时把文件与解析结果留在本表，
-- 完成任务时按解析结果回填项目的阶段计划与预算；文件同时尝试归档到文件管理。

CREATE TABLE project_plan (
    project_id   VARCHAR(26) PRIMARY KEY REFERENCES project (id) ON DELETE CASCADE,
    task_id      VARCHAR(26) REFERENCES task (id) ON DELETE SET NULL,
    file_name    VARCHAR(255) NOT NULL,
    content_type VARCHAR(128) NOT NULL DEFAULT '',
    size_bytes   BIGINT NOT NULL DEFAULT 0,
    -- 原始 docx：平台自建项目没有合同实例，文件管理归档不了，靠这份保证能下载
    content      BYTEA NOT NULL,
    -- 解析结果（进度计划、经费计划等），完成任务时据此回填项目
    parsed       JSONB NOT NULL DEFAULT '{}'::jsonb,
    parse_error  VARCHAR(500) NOT NULL DEFAULT '',
    -- 归档到文件管理后的文件 id；没归档为空
    fm_file_id   VARCHAR(64) NOT NULL DEFAULT '',
    uploaded_by  VARCHAR(26) REFERENCES app_user (id),
    uploaded_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- 解析结果写入项目的时间
    applied_at   TIMESTAMPTZ
);
