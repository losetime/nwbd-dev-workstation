-- 0082 设计说明任务依赖总体技术方案
--
-- TT11 总体技术方案在需求规格说明书完成后启动；TT15 软件设计说明在总体技术方案完成后启动。
-- 只在依赖为空时补齐，避免覆盖后续人工调整。

UPDATE task_type
SET depends_on = '["TT08"]'::jsonb, updated_at = now()
WHERE code = 'TT11' AND COALESCE(depends_on, '[]'::jsonb) = '[]'::jsonb;

UPDATE task_type
SET depends_on = '["TT11"]'::jsonb, updated_at = now()
WHERE code = 'TT15' AND COALESCE(depends_on, '[]'::jsonb) = '[]'::jsonb;
