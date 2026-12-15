-- 0098 开发任务包执行状态简化
--
-- 编码/自测试任务包只保留执行进度状态，不再走人工复核/验收；
-- 每个任务包保存一条最新状态描述，更新时覆盖旧内容。
ALTER TABLE task_package DROP CONSTRAINT IF EXISTS task_package_status_check;

UPDATE task_package SET status = '已完成' WHERE status IN ('待复核', '已通过');

ALTER TABLE task_package ADD CONSTRAINT task_package_status_check
    CHECK (status IN ('待执行', '执行中', '已完成'));

ALTER TABLE task_package ADD COLUMN IF NOT EXISTS status_description TEXT NOT NULL DEFAULT '';
ALTER TABLE task_package ADD COLUMN IF NOT EXISTS status_updated_at TIMESTAMPTZ;

UPDATE task_package SET status_updated_at = updated_at WHERE status_updated_at IS NULL;
