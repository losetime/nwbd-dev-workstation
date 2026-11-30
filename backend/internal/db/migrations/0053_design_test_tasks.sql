-- 0053 合同实施流程：系统设计补 TT14，测试出厂补 TT21/22/25/26/29
--
-- TT14 是人写的设计草稿大纲，排在 TT15 正式设计说明之前。
-- 测试出厂按：大纲 → 大纲评审归零 → 用例 → 出厂测试 → 报告 → 报告PPT → 评审归零 → 三方测试配合。

UPDATE playbook_task_template SET sort_order = 5
WHERE playbook_id = 'pb_contract_v2' AND stage_key = '系统设计' AND task_type_code = 'TT15';
UPDATE playbook_task_template SET sort_order = 6
WHERE playbook_id = 'pb_contract_v2' AND stage_key = '系统设计' AND task_type_code = 'TT16';
UPDATE playbook_task_template SET sort_order = 7
WHERE playbook_id = 'pb_contract_v2' AND stage_key = '系统设计' AND task_type_code = 'TT17';

INSERT INTO playbook_task_template
    (id, playbook_id, stage_key, task_type_code, name, capability, estimate_hours, sort_order)
VALUES
    ('ptc_v2_des_14', 'pb_contract_v2', '系统设计', 'TT14', '软件设计（含数据库设计）', 'doc.write', 40, 4)
ON CONFLICT (id) DO UPDATE SET
    stage_key = EXCLUDED.stage_key,
    name = EXCLUDED.name,
    estimate_hours = EXCLUDED.estimate_hours,
    sort_order = EXCLUDED.sort_order;

UPDATE playbook_task_template SET sort_order = 3
WHERE playbook_id = 'pb_contract_v2' AND stage_key = '测试出厂' AND task_type_code = 'TT20';
UPDATE playbook_task_template SET sort_order = 4
WHERE playbook_id = 'pb_contract_v2' AND stage_key = '测试出厂' AND task_type_code = 'TT23';
UPDATE playbook_task_template SET sort_order = 5
WHERE playbook_id = 'pb_contract_v2' AND stage_key = '测试出厂' AND task_type_code = 'TT24';

INSERT INTO playbook_task_template
    (id, playbook_id, stage_key, task_type_code, name, capability, estimate_hours, sort_order)
VALUES
    ('ptc_v2_test_21', 'pb_contract_v2', '测试出厂', 'TT21', '软件测试大纲汇报PPT',     'doc.write', 8, 1),
    ('ptc_v2_test_22', 'pb_contract_v2', '测试出厂', 'TT22', '软件测试大纲评审意见归零', 'review',    8, 2),
    ('ptc_v2_test_25', 'pb_contract_v2', '测试出厂', 'TT25', '软件出厂测试报告汇报PPT',  'doc.write', 8, 6),
    ('ptc_v2_test_26', 'pb_contract_v2', '测试出厂', 'TT26', '软件出厂评审意见归零',     'review',    8, 7),
    ('ptc_v2_test_29', 'pb_contract_v2', '测试出厂', 'TT29', '三方测试配合',             'review',    8, 8)
ON CONFLICT (id) DO UPDATE SET
    stage_key = EXCLUDED.stage_key,
    name = EXCLUDED.name,
    capability = EXCLUDED.capability,
    estimate_hours = EXCLUDED.estimate_hours,
    sort_order = EXCLUDED.sort_order;
