-- 0100 TT01 项目策划默认绑定真实策划技能
INSERT INTO task_type_skill (id, task_type_code, skill_name, sort_order)
SELECT 'tts' || substr(md5(random()::text), 1, 23), 'TT01', 'project-plan-writer', 0
WHERE NOT EXISTS (
    SELECT 1 FROM task_type_skill
    WHERE task_type_code = 'TT01' AND skill_name = 'project-plan-writer'
);
