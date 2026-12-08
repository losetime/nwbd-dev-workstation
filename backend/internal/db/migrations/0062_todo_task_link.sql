-- 系统待办可以关联具体任务，用于「产出已上传」跳转。
ALTER TABLE todo ADD COLUMN IF NOT EXISTS task_id varchar(26);

UPDATE todo t
SET task_id = (
    SELECT ta.task_id
    FROM task_artifact ta
    JOIN task tt ON tt.id = ta.task_id
    WHERE tt.project_id = t.project_id
      AND COALESCE(ta.fm_file_id, '') <> ''
    ORDER BY ta.created_at DESC
    LIMIT 1
)
WHERE t.kind = 'artifact_uploaded' AND COALESCE(t.task_id, '') = '';
