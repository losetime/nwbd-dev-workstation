-- 0069 产出与策划书改存 Nextcloud：记录 WebDAV 相对路径
--
-- 背景：任务产出不再走 nwbd-file-manage 的 /internal 接口，直接写 Nextcloud。
-- fm_file_id 保留给历史数据；新数据只写 file_path（相对组文件夹的路径）。
--
-- 回滚：ALTER TABLE task_artifact DROP COLUMN file_path; ALTER TABLE project_plan DROP COLUMN file_path;

ALTER TABLE task_artifact ADD COLUMN IF NOT EXISTS file_path TEXT NOT NULL DEFAULT '';
ALTER TABLE project_plan ADD COLUMN IF NOT EXISTS file_path TEXT NOT NULL DEFAULT '';
