-- 0052 合同实施流程：项目策划阶段补齐 TT02–TT06
--
-- 业务确认：项目策划阶段包含 TT01–TT06。
-- 同时把 TT04 从「测试出厂」移除，避免同一任务在两个阶段重复生成。
-- 只改当前发布版 v2；v1 已停用，不动。

DELETE FROM playbook_task_template
WHERE playbook_id = 'pb_contract_v2' AND task_type_code = 'TT04' AND stage_key <> '项目策划';

INSERT INTO playbook_task_template
    (id, playbook_id, stage_key, task_type_code, name, capability, estimate_hours, sort_order)
VALUES
    ('ptc_v2_plan_02', 'pb_contract_v2', '项目策划', 'TT02', '首次对接',            'doc.write', 8,  2),
    ('ptc_v2_plan_03', 'pb_contract_v2', '项目策划', 'TT03', '软件开发计划文档',    'doc.write', 16, 3),
    ('ptc_v2_plan_04', 'pb_contract_v2', '项目策划', 'TT04', '软件测试计划文档',    'doc.write', 16, 4),
    ('ptc_v2_plan_05', 'pb_contract_v2', '项目策划', 'TT05', '配置管理计划文档',    'doc.write', 8,  5),
    ('ptc_v2_plan_06', 'pb_contract_v2', '项目策划', 'TT06', '质量保证计划文档',    'doc.write', 8,  6)
ON CONFLICT (id) DO UPDATE SET
    stage_key = EXCLUDED.stage_key,
    name = EXCLUDED.name,
    estimate_hours = EXCLUDED.estimate_hours,
    sort_order = EXCLUDED.sort_order;
