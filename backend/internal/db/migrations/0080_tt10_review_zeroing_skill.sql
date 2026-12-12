-- 0080 TT10 绑定需求评审意见归零技能
--
-- 归零技能负责把评审意见逐条形成归零表；任务下发时复制该绑定。

INSERT INTO task_type_skill (id, task_type_code, skill_name, sort_order)
SELECT 'tts' || substr(md5(random()::text), 1, 23), 'TT10', 'requirements-review-zeroing', 0
WHERE NOT EXISTS (
    SELECT 1 FROM task_type_skill
    WHERE task_type_code = 'TT10' AND skill_name = 'requirements-review-zeroing'
);
