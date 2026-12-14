-- 0088 TT33 验收意见归零技能绑定
--
-- TT33 使用通用归零框架的验收意见归零技能；技能包需先上传到技能库。
-- 平台按 task_type_skill 找到 acceptance-review-zeroing，再下载执行。

INSERT INTO task_type_skill (id, task_type_code, skill_name, sort_order)
VALUES ('tts' || substr(md5(random()::text), 1, 23), 'TT33', 'acceptance-review-zeroing', 0)
ON CONFLICT (task_type_code, skill_name) DO NOTHING;
