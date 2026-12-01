-- 0057 通知与待办分工：通知只保留一次性事件
--
-- 待补充、复核待确认、门禁驳回、执行失败、逾期、待确认提议都在「我的待办」里，
-- 不再写站内通知，避免铃铛和待办重复。
-- 归档通知只保留“已归档成功”，kind 统一为 task_archive_success。

DELETE FROM notification
WHERE kind IN ('skill_input', 'review', 'gate', 'execution', 'overdue', 'decision', 'skill_failed');

DELETE FROM notification
WHERE kind IN ('plan_archive', 'skill_archive')
  AND (title LIKE '%待归档%' OR title LIKE '%待审批%');

UPDATE notification
SET kind = 'task_archive_success'
WHERE kind IN ('plan_archive', 'skill_archive');
