-- 0092 首次对接（TT02）与需求对接（TT07）合并为「需求分析」
--
-- 合并口径（2026-12-15 确认）：
--   * 任务保留 TT07 编码——technical-proposal 技能上游 from:[TT07]、任务包取件
--     latestArtifactOfType(...TT07)、项目文档自动带入均挂 TT07，零改动；
--   * TT02 停用不再生成（字典行保留，历史任务行不受影响；执行配置只查启用类型）；
--   * 技能换成 requirements-analysis：一次执行产出三件——首次对接汇报PPT、
--     需求分析问题清单（摘自 PPT 问题清单章节）、需求分析报告（答复后生成）；
--   * 工时维持 TT07 模板的 16h（原 TT02 的 8h 随模板删除消失）；
--   * pb_contract_v1 已停用，不处理。

-- 1) 字典：TT07 改名并更新归档说明；TT02 停用
UPDATE task_type
SET name = '需求分析',
    archive_note = '首次对接汇报PPT、需求分析问题清单、需求分析报告'
WHERE code = 'TT07' AND name = '需求对接';

UPDATE task_type SET enabled = FALSE WHERE code = 'TT02' AND enabled = TRUE;

-- 2) 技能绑定：TT07 -> requirements-analysis（幂等：先改现有行，没有再插）
UPDATE task_type_skill
SET skill_name = 'requirements-analysis'
WHERE task_type_code = 'TT07' AND skill_name = 'software-requirements-analysis';

INSERT INTO task_type_skill (id, task_type_code, skill_name, sort_order)
SELECT 'tts' || substr(md5(random()::text), 1, 23), 'TT07', 'requirements-analysis', 0
WHERE NOT EXISTS (
    SELECT 1 FROM task_type_skill WHERE task_type_code = 'TT07'
);

-- 3) 流程模板
-- 合同实施 v2（已发布）：删「项目策划/首次对接」，需求分析阶段的模板改名
DELETE FROM playbook_task_template
WHERE playbook_id = 'pb_contract_v2' AND task_type_code = 'TT02';

UPDATE playbook_task_template
SET name = '需求分析'
WHERE playbook_id = 'pb_contract_v2' AND task_type_code = 'TT07';

-- 自研：改名（本就没有 TT02 模板）
UPDATE playbook_task_template
SET name = '需求分析'
WHERE playbook_id = 'pb_self_v1' AND task_type_code = 'TT07';

-- 售前：删「持续跟进/首次对接」，需求对接阶段的模板改名
DELETE FROM playbook_task_template
WHERE playbook_id = 'pb_presale_v1' AND task_type_code = 'TT02';

UPDATE playbook_task_template
SET name = '需求分析'
WHERE playbook_id = 'pb_presale_v1' AND task_type_code = 'TT07';
