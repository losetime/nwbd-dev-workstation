-- 0076 编码/自测试任务改为人工执行，并解绑文档技能
--
-- 2026-12-11 确认：
-- 1. TT18 编码、TT19 自测试的产出是代码/测试结果，不是文档；原 TT18 绑定的
--    nwbd-doc-red-title 会生成 Word，必须解绑。
-- 2. 这两类任务默认人工执行（本地 devagent 或人工完成），避免线上执行器抢跑。
-- 3. 存量未完成任务同步改为人工执行，并清掉从任务类型带下来的技能绑定。

DELETE FROM task_type_skill WHERE task_type_code IN ('TT18', 'TT19');

UPDATE task
SET execution_mode = 'human', updated_at = now()
WHERE task_type_code IN ('TT18', 'TT19')
  AND execution_mode = 'agent'
  AND status IN ('未开始', '进行中', '已延期');

DELETE FROM task_skill s
USING task t
WHERE s.task_id = t.id
  AND t.task_type_code IN ('TT18', 'TT19')
  AND s.source = 'type';
