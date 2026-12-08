-- 任务类型的前置任务：前置全部完成后，后续阶段的任务可以提前生成。
ALTER TABLE task_type ADD COLUMN IF NOT EXISTS depends_on jsonb NOT NULL DEFAULT '[]'::jsonb;

CREATE INDEX IF NOT EXISTS ix_task_type_depends_on
    ON task_type USING gin (depends_on);

-- TT20/TT21 在需求规格说明书完成后即可开始；TT22 等测试用例和大纲都完成后再归零。
UPDATE task_type SET depends_on = '["TT08"]'::jsonb WHERE code IN ('TT20', 'TT21');
UPDATE task_type SET depends_on = '["TT20", "TT21"]'::jsonb WHERE code = 'TT22';
