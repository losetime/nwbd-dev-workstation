-- 任务不再维护验收标准字段。
ALTER TABLE task DROP COLUMN IF EXISTS acceptance;
