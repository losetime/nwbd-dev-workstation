-- 0086 阶段阻塞/并行可配置
--
-- 背景：采购生产阶段不阻塞开发实施及后续阶段——它是一条并行支线，
-- 在 start_after 指定阶段（系统设计）完成后自动启动，不占用 current_stage，
-- 不参与后续阶段门禁；其余阶段保持既有串行门禁行为（blocking 默认 TRUE）。
--
-- 字段：
--   blocking    TRUE  = 阻塞后续阶段（串行门禁，现有行为）
--               FALSE = 并行支线，不阻塞后续阶段
--   start_after 并行支线的启动时机：start_after 指定阶段完成后自动启动；
--               留空表示默认取该阶段的前一个阶段。
--
-- 兼容性：默认 TRUE + 空 start_after，现有阶段数据行为不变；
-- 本迁移只新增字段并配置「采购生产」，不修改其他已有阶段数据。

ALTER TABLE playbook_stage ADD COLUMN IF NOT EXISTS blocking BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE playbook_stage ADD COLUMN IF NOT EXISTS start_after VARCHAR(64) NOT NULL DEFAULT '';

UPDATE playbook_stage
SET blocking = FALSE, start_after = '系统设计'
WHERE stage_key = '采购生产';
