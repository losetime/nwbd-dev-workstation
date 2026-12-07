-- 产出确认与归档异步化；任务记录 04 当前节点与重启请求。
ALTER TABLE task_artifact
    ADD COLUMN IF NOT EXISTS confirm_status varchar(16) NOT NULL DEFAULT '待确认',
    ADD COLUMN IF NOT EXISTS archive_name varchar(255) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS confirm_error text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS confirmed_by varchar(64),
    ADD COLUMN IF NOT EXISTS confirmed_at timestamptz,
    ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now();

-- 历史产出：已经在文件管理里的视为已确认。
UPDATE task_artifact
SET confirm_status = '已确认'
WHERE COALESCE(fm_file_id, '') <> '' AND confirm_status <> '已确认';

-- 平台里已经没有 blob 的旧产出不再等待确认。
UPDATE task_artifact a
SET confirm_status = ''
WHERE COALESCE(a.fm_file_id, '') = ''
  AND NOT EXISTS (SELECT 1 FROM task_artifact_blob b WHERE b.artifact_id = a.id)
  AND a.confirm_status = '待确认';

ALTER TABLE task
    ADD COLUMN IF NOT EXISTS approval_node_name varchar(255) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS restart_requested_at timestamptz;

CREATE INDEX IF NOT EXISTS idx_task_artifact_pending_upload
    ON task_artifact (confirm_status) WHERE confirm_status IN ('待上传', '失败');
