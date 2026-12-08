-- 产出创建时就带时间戳；历史已归档产出的系统名对齐文件管理名。
UPDATE task_artifact
SET name = archive_name
WHERE COALESCE(fm_file_id, '') <> ''
  AND COALESCE(archive_name, '') <> ''
  AND name <> archive_name;
