-- 0081 待办增加最近检查时间
--
-- created_at 保留首次创建时间；updated_at 记录最近一次刷新/处理时间。
-- 系统待办重复检查时只刷新 updated_at，不再改写 created_at。

ALTER TABLE todo ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ;
UPDATE todo SET updated_at = created_at WHERE updated_at IS NULL;
ALTER TABLE todo ALTER COLUMN updated_at SET DEFAULT now();
ALTER TABLE todo ALTER COLUMN updated_at SET NOT NULL;
