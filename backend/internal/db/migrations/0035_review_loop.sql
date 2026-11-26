-- 0035 M3：复核闭环
--
-- 执行者完成后进入「待复核」，复核者 agent 对照验收标准和产出给结论；
-- 低风险复核通过直接完成，高风险转「待确认」由项目经理确认；
-- 返工最多 2 轮，超过升级项目经理。

ALTER TABLE task ADD COLUMN review_status VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE task ADD COLUMN review_rounds INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task ADD COLUMN review_claimed_at TIMESTAMPTZ;
ALTER TABLE task ADD COLUMN reviewer_actor_id VARCHAR(26) REFERENCES actor (id);
ALTER TABLE task ADD COLUMN executor_feedback TEXT NOT NULL DEFAULT '';
ALTER TABLE task ADD COLUMN executor_summary TEXT NOT NULL DEFAULT '';

ALTER TABLE review ADD COLUMN round INTEGER NOT NULL DEFAULT 0;

CREATE INDEX ix_task_review ON task (review_status) WHERE review_status <> '';
