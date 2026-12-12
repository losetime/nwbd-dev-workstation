-- 0079 技能输入清单
--
-- 保存最近一次解析出的技能输入清单（平台已提供 / 上游带入 / 待上传），
-- 任务详情按这份快照展示，避免只说一句“请补充文件”。

ALTER TABLE task
    ADD COLUMN IF NOT EXISTS input_requirements JSONB NOT NULL DEFAULT '[]'::jsonb;
