-- 0068 项目文件目录：审批通过后在 Nextcloud 建目录，并记录状态与评论
--
-- 背景：文件管理从 nwbd-file-manage 合并进本系统。文件存 Nextcloud，
-- 目录名仍按「{项目代号}-{合同名称}」生成；本表只记录派生状态，
-- 真实目录以 Nextcloud 为准。
--
-- 回滚：DROP TABLE project_file_dir;

CREATE TABLE IF NOT EXISTS project_file_dir (
    project_id    VARCHAR(26) PRIMARY KEY REFERENCES project (id) ON DELETE CASCADE,
    dir_name      VARCHAR(160) NOT NULL DEFAULT '',
    status        VARCHAR(16) NOT NULL DEFAULT '', -- creating / ready / failed
    last_error    TEXT,
    commented_dir VARCHAR(160) NOT NULL DEFAULT '', -- 已回写审批评论的目录名，防重投刷屏
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS ix_project_file_dir_name ON project_file_dir (dir_name);
CREATE INDEX IF NOT EXISTS ix_project_file_dir_status ON project_file_dir (status);
