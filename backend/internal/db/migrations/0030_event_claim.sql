-- 0030 事件认领：worker 先短事务认领一批事件，再在锁外执行 handler
--
-- 之前在一个长事务里 FOR UPDATE 锁住事件行、再调用 handler，
-- handler 通过另一条连接写 decision 时被事件外键的 KEY SHARE 锁住，形成自锁。
-- 改成 claimed_at 租约：认领后立刻提交，handler 在锁外执行；崩溃后 5 分钟可被重新认领。

ALTER TABLE domain_event ADD COLUMN claimed_at TIMESTAMPTZ;
ALTER TABLE domain_event ADD COLUMN claimed_by VARCHAR(48) NOT NULL DEFAULT '';

CREATE INDEX ix_domain_event_claim ON domain_event (claimed_at) WHERE processed_at IS NULL;
