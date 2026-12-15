-- 任务来源：manual = 人工下发，auto = 流程自动生成。
ALTER TABLE task ADD COLUMN IF NOT EXISTS source VARCHAR(16) NOT NULL DEFAULT 'auto';

-- 历史数据回填：无决定 ID、有下发人、且没有「按依赖下发」事件的任务视为人工下发。
UPDATE task t
SET source = 'manual'
WHERE COALESCE(t.decision_id, '') = ''
  AND COALESCE(t.created_by, '') <> ''
  AND NOT EXISTS (
      SELECT 1 FROM task_event e
      WHERE e.task_id = t.id AND e.type = 'dependency'
  );
