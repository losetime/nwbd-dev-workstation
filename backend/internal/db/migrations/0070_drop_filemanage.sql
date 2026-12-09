-- 0070 彻底移除 nwbd-file-manage 依赖
--
-- 文件统一存 Nextcloud，旧的 fm_file_id 只用于从已停用的 file-manage 下载。
-- 这些历史产出已无法再取回，直接清理，避免前端出现打不开的“已归档”记录。
--
-- 回滚：无（旧服务已下线，fm_file_id 无法恢复）。

DELETE FROM task_artifact
WHERE COALESCE(file_path, '') = ''
  AND COALESCE(fm_file_id, '') <> '';

DELETE FROM project_plan
WHERE COALESCE(file_path, '') = ''
  AND COALESCE(fm_file_id, '') <> '';

ALTER TABLE task_artifact DROP COLUMN IF EXISTS fm_file_id;
ALTER TABLE project_plan DROP COLUMN IF EXISTS fm_file_id;
