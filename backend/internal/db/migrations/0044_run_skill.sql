-- 0044 M7：执行记录记录技能包来源
--
-- 技能不固定版本，执行时取技能库当前发布版；
-- 这里记录本次实际使用的版本与 sha，便于追溯"这条产出是哪版技能做的"。

ALTER TABLE run ADD COLUMN skill_name VARCHAR(120) NOT NULL DEFAULT '';
ALTER TABLE run ADD COLUMN skill_version INTEGER;
ALTER TABLE run ADD COLUMN skill_sha VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE run ADD COLUMN sandbox_id VARCHAR(120) NOT NULL DEFAULT '';

CREATE INDEX ix_run_skill ON run (skill_name, skill_version);
