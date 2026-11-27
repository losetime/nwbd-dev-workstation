-- 0046 执行进度与日志：待办页的执行监控
--
-- progress_text 由 runner 心跳写入（沙箱最近一条有效日志），
-- log_tail 在结束时保留最后一段日志，workspace 删掉后还能排查。

ALTER TABLE run ADD COLUMN progress_text VARCHAR(300) NOT NULL DEFAULT '';
ALTER TABLE run ADD COLUMN log_tail TEXT NOT NULL DEFAULT '';
ALTER TABLE run ADD COLUMN heartbeat_at TIMESTAMPTZ;

CREATE INDEX ix_run_started ON run (started_at DESC);
