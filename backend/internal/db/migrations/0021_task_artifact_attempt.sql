-- 0021 产出归属执行轮次：执行结果只收「本次执行」产生的产出
--
-- 之前 task_artifact 只有上传时间，没有执行轮次，完成任务时只能把任务名下
-- 全部产出都写进 result_artifacts，历史遗留文件会跟着串到新一次结果里。
-- 这里补 attempt 列，按产出上传时间落在哪次「开始执行」事件之后来回填。

ALTER TABLE task_artifact ADD COLUMN attempt INT NOT NULL DEFAULT 0;

UPDATE task_artifact a
SET attempt = COALESCE((
    SELECT count(*)::int
    FROM task_event e
    WHERE e.task_id = a.task_id
      AND e.type IN ('attempt', 'reopen')
      AND e.created_at <= a.created_at
), 0);

CREATE INDEX ix_task_artifact_task_attempt ON task_artifact (task_id, attempt);
