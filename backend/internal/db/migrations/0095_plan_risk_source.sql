-- 策划书风险导入来源标记：source=manual 人工登记，source=plan 项目策划识别。
ALTER TABLE risk ADD COLUMN IF NOT EXISTS source VARCHAR(16) NOT NULL DEFAULT 'manual';
ALTER TABLE risk ADD COLUMN IF NOT EXISTS source_key VARCHAR(64);

CREATE UNIQUE INDEX IF NOT EXISTS ux_risk_project_source_key
    ON risk (project_id, source_key)
    WHERE source_key IS NOT NULL;
