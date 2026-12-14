-- 0088 TT20 绑定软件测试细则技能
--
-- TT20（软件测试用例文档）交付"测试用例集及评审记录"，按 GJB 438C-2021 模板
-- 生成可执行测试用例（用例标识、测试步骤、判断准则、记录表单）。
-- 输入契约见技能 SKILL.md：必需上游是归零后的 SRS（TT10 产出的
-- "需求规格说明书（评审修改版）"，upstream 取件用 match=需求规格说明书 精确命中）。
INSERT INTO task_type_skill (id, task_type_code, skill_name, sort_order)
SELECT 'tts' || substr(md5(random()::text), 1, 23), 'TT20', 'software-test-detailed-rules', 0
WHERE NOT EXISTS (
    SELECT 1 FROM task_type_skill
    WHERE task_type_code = 'TT20' AND skill_name = 'software-test-detailed-rules'
);
