-- 0083 软件设计说明评审意见归零
--
-- TT17 绑定归零技能，并依赖 TT15 软件设计说明完成。

INSERT INTO task_type_skill (id, task_type_code, skill_name, sort_order)
VALUES ('tts' || substr(md5(random()::text), 1, 23), 'TT17', 'software-design-review-zeroing', 0)
ON CONFLICT (task_type_code, skill_name) DO NOTHING;

UPDATE task_type
SET depends_on = '["TT15"]'::jsonb, updated_at = now()
WHERE code = 'TT17' AND COALESCE(depends_on, '[]'::jsonb) = '[]'::jsonb;
