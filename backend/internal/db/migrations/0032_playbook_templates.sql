-- 0032 给 playbook 补任务模板（M1：按阶段生成任务草案）
--
-- 合同实施 / 自研项目共用同一套阶段任务；售前项目单独一套。
-- 模板只描述“该阶段要做哪些类型的任务、预估工时、需要什么能力”，
-- 具体负责人由审批后的执行器按项目成员分配。

INSERT INTO playbook_task_template
    (id, playbook_id, stage_key, task_type_code, name, capability, estimate_hours, acceptance, skills, sort_order)
VALUES
    -- 合同实施 · 需求分析
    ('ptc_req_01', 'pb_contract_v1', '需求分析', 'TT07', '需求对接', 'doc.write', 16, '[]', '[]', 1),
    ('ptc_req_02', 'pb_contract_v1', '需求分析', 'TT08', '需求规格说明书文档', 'doc.write', 40, '[]', '[]', 2),
    ('ptc_req_03', 'pb_contract_v1', '需求分析', 'TT09', '需求规格说明书汇报PPT', 'doc.write', 8, '[]', '[]', 3),
    ('ptc_req_04', 'pb_contract_v1', '需求分析', 'TT10', '需求评审意见归零', 'review', 8, '[]', '[]', 4),
    -- 合同实施 · 系统设计
    ('ptc_des_01', 'pb_contract_v1', '系统设计', 'TT11', '总体技术方案文档', 'doc.write', 40, '[]', '[]', 1),
    ('ptc_des_02', 'pb_contract_v1', '系统设计', 'TT12', '总体技术方案汇报PPT', 'doc.write', 8, '[]', '[]', 2),
    ('ptc_des_03', 'pb_contract_v1', '系统设计', 'TT13', '总体技术方案评审意见归零', 'review', 8, '[]', '[]', 3),
    ('ptc_des_04', 'pb_contract_v1', '系统设计', 'TT15', '软件设计说明文档', 'doc.write', 40, '[]', '[]', 4),
    ('ptc_des_05', 'pb_contract_v1', '系统设计', 'TT16', '软件设计说明汇报PPT', 'doc.write', 8, '[]', '[]', 5),
    ('ptc_des_06', 'pb_contract_v1', '系统设计', 'TT17', '软件设计说明评审意见归零', 'review', 8, '[]', '[]', 6),
    -- 合同实施 · 开发实现
    ('ptc_dev_01', 'pb_contract_v1', '开发实现', 'TT18', '编码', 'impl', 120, '[]', '[]', 1),
    ('ptc_dev_02', 'pb_contract_v1', '开发实现', 'TT19', '自测试', 'impl', 40, '[]', '[]', 2),
    -- 合同实施 · 测试定版
    ('ptc_tst_01', 'pb_contract_v1', '测试定版', 'TT04', '软件测试计划文档', 'doc.write', 16, '[]', '[]', 1),
    ('ptc_tst_02', 'pb_contract_v1', '测试定版', 'TT20', '软件测试用例文档', 'doc.write', 24, '[]', '[]', 2),
    ('ptc_tst_03', 'pb_contract_v1', '测试定版', 'TT23', '出厂测试', 'impl', 40, '[]', '[]', 3),
    ('ptc_tst_04', 'pb_contract_v1', '测试定版', 'TT24', '软件出厂测试报告文档', 'doc.write', 16, '[]', '[]', 4),
    -- 合同实施 · 交付试用
    ('ptc_tri_01', 'pb_contract_v1', '交付试用', 'TT27', '驻场调试', 'impl', 40, '[]', '[]', 1),
    -- 合同实施 · 合同验收
    ('ptc_acc_01', 'pb_contract_v1', '合同验收', 'TT28', '验收测试', 'impl', 24, '[]', '[]', 1),
    ('ptc_acc_02', 'pb_contract_v1', '合同验收', 'TT30', '验收测试报告文档', 'doc.write', 16, '[]', '[]', 2),
    ('ptc_acc_03', 'pb_contract_v1', '合同验收', 'TT31', '研制总结报告文档', 'doc.write', 16, '[]', '[]', 3),
    ('ptc_acc_04', 'pb_contract_v1', '合同验收', 'TT32', '验收汇报PPT', 'doc.write', 8, '[]', '[]', 4),
    -- 合同实施 · 整改结项
    ('ptc_cls_01', 'pb_contract_v1', '整改结项', 'TT33', '验收意见归零', 'review', 8, '[]', '[]', 1),

    -- 自研 · 需求分析
    ('pts_req_01', 'pb_self_v1', '需求分析', 'TT07', '需求对接', 'doc.write', 16, '[]', '[]', 1),
    ('pts_req_02', 'pb_self_v1', '需求分析', 'TT08', '需求规格说明书文档', 'doc.write', 40, '[]', '[]', 2),
    ('pts_req_03', 'pb_self_v1', '需求分析', 'TT09', '需求规格说明书汇报PPT', 'doc.write', 8, '[]', '[]', 3),
    ('pts_req_04', 'pb_self_v1', '需求分析', 'TT10', '需求评审意见归零', 'review', 8, '[]', '[]', 4),
    -- 自研 · 系统设计
    ('pts_des_01', 'pb_self_v1', '系统设计', 'TT11', '总体技术方案文档', 'doc.write', 40, '[]', '[]', 1),
    ('pts_des_02', 'pb_self_v1', '系统设计', 'TT12', '总体技术方案汇报PPT', 'doc.write', 8, '[]', '[]', 2),
    ('pts_des_03', 'pb_self_v1', '系统设计', 'TT13', '总体技术方案评审意见归零', 'review', 8, '[]', '[]', 3),
    ('pts_des_04', 'pb_self_v1', '系统设计', 'TT15', '软件设计说明文档', 'doc.write', 40, '[]', '[]', 4),
    ('pts_des_05', 'pb_self_v1', '系统设计', 'TT16', '软件设计说明汇报PPT', 'doc.write', 8, '[]', '[]', 5),
    ('pts_des_06', 'pb_self_v1', '系统设计', 'TT17', '软件设计说明评审意见归零', 'review', 8, '[]', '[]', 6),
    -- 自研 · 开发实现
    ('pts_dev_01', 'pb_self_v1', '开发实现', 'TT18', '编码', 'impl', 120, '[]', '[]', 1),
    ('pts_dev_02', 'pb_self_v1', '开发实现', 'TT19', '自测试', 'impl', 40, '[]', '[]', 2),
    -- 自研 · 测试定版
    ('pts_tst_01', 'pb_self_v1', '测试定版', 'TT04', '软件测试计划文档', 'doc.write', 16, '[]', '[]', 1),
    ('pts_tst_02', 'pb_self_v1', '测试定版', 'TT20', '软件测试用例文档', 'doc.write', 24, '[]', '[]', 2),
    ('pts_tst_03', 'pb_self_v1', '测试定版', 'TT23', '出厂测试', 'impl', 40, '[]', '[]', 3),
    -- 自研 · 交付试用
    ('pts_tri_01', 'pb_self_v1', '交付试用', 'TT27', '驻场调试', 'impl', 40, '[]', '[]', 1),

    -- 售前
    ('ptp_01', 'pb_presale_v1', '需求对接', 'TT07', '需求对接', 'doc.write', 16, '[]', '[]', 1),
    ('ptp_02', 'pb_presale_v1', '评估验证', 'DT02', '售前评估', 'doc.write', 16, '[]', '[]', 1),
    ('ptp_03', 'pb_presale_v1', '持续跟进', 'TT02', '首次对接', 'doc.write', 8, '[]', '[]', 1)
ON CONFLICT (id) DO NOTHING;
