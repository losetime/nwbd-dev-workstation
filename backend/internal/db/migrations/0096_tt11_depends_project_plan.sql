-- TT11 总体技术方案文档前置依赖改为项目策划（TT01）。
UPDATE task_type
SET depends_on = '["TT01"]'::jsonb
WHERE code = 'TT11';
