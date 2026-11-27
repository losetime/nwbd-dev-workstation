-- 0049 存量数据：把复核产生的 run 标记为 reviewer
-- 0048 只影响新记录，这里按 review.run_id 回填，执行监控里不再显示复核行。

UPDATE run SET executor_kind = 'reviewer'
WHERE executor_kind = 'agent'
  AND id IN (SELECT run_id FROM review WHERE COALESCE(run_id, '') <> '');
