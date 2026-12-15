-- TT11 总体技术方案文档、TT34 项目硬件采购清单默认岗位改为项目经理。
UPDATE task_type
SET default_project_role = '项目经理'
WHERE code IN ('TT11', 'TT34');
