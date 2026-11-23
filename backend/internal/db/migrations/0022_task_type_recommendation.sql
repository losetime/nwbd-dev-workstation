-- 0022 任务类型推荐平台 / 模型
--
-- 智能体管理里给任务类型绑定推荐平台（opencode / codex / claude-code / cursor）
-- 与推荐模型（deepseek / gpt / claude…）。下发任务时快照到任务上，
-- 本地开始执行时由客户端上报实际平台/模型，不一致时提示用户确认后再继续。

ALTER TABLE task_type
    ADD COLUMN recommended_platform VARCHAR(32) NOT NULL DEFAULT '',
    ADD COLUMN recommended_model    VARCHAR(64) NOT NULL DEFAULT '';

ALTER TABLE task
    ADD COLUMN recommended_platform VARCHAR(32) NOT NULL DEFAULT '',
    ADD COLUMN recommended_model    VARCHAR(64) NOT NULL DEFAULT '';

-- 已下发任务按下发时的类型回填一次；之后类型再改不影响老任务
UPDATE task t
SET recommended_platform = tt.recommended_platform,
    recommended_model    = tt.recommended_model
FROM task_type tt
WHERE t.task_type_code = tt.code;
