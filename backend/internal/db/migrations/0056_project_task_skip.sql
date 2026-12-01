-- 0056 项目执行规则：支持跳过某个里程碑下的任务
ALTER TABLE project_task_rule ADD COLUMN IF NOT EXISTS skip BOOLEAN NOT NULL DEFAULT false;
