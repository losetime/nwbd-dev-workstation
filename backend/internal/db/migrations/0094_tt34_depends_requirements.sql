-- TT34 项目硬件采购清单前置依赖改为需求分析（TT07）。
UPDATE task_type
SET depends_on = '["TT07"]'::jsonb
WHERE code = 'TT34';
