-- 0085 TT34 绑定硬件采购清单技能
--
-- TT34「项目硬件采购清单」此前没绑技能，agent 执行会走通用模型裸跑；
-- 绑定后按技能契约执行：读 SRS/总体技术方案 → 编制采购计划 xlsx。
-- 只出计划（规格/数量/预算单价），比价与供应商确认单由采购部门回传。
INSERT INTO task_type_skill (id, task_type_code, skill_name, sort_order)
SELECT 'tts' || substr(md5(random()::text), 1, 23), 'TT34', 'hardware-procurement-list', 0
WHERE NOT EXISTS (
    SELECT 1 FROM task_type_skill
    WHERE task_type_code = 'TT34' AND skill_name = 'hardware-procurement-list'
);
