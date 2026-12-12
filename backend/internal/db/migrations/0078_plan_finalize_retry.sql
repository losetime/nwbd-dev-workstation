-- 0078 项目策划收尾重试计数
--
-- 审批通过后收尾失败时，最多让钉钉重推 3 次；超过上限停止重试并通知人工处理。

ALTER TABLE task
    ADD COLUMN IF NOT EXISTS plan_finalize_attempts INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS plan_finalize_error VARCHAR(500) NOT NULL DEFAULT '';
