-- 0040 M5 自动拆分、派单与估算校准
--
-- playbook_task_template.subtasks：模板级子任务清单，阶段开启时可按策略自动拆。
-- 任务类型完成索引：估算校准与效能看板按类型汇总历史工时。

ALTER TABLE playbook_task_template
    ADD COLUMN subtasks JSONB NOT NULL DEFAULT '[]'::jsonb;

-- 模板校准是平台级动作，不挂在具体项目上。
ALTER TABLE autonomy_action ALTER COLUMN project_id DROP NOT NULL;

UPDATE playbook_task_template
SET subtasks = $json$["收集依据与资料","完成初稿","自检章节与数据","提交复核"]$json$::jsonb
WHERE capability = 'doc.write' AND subtasks = '[]'::jsonb;

UPDATE playbook_task_template
SET subtasks = $json$["确认实现方案","完成开发与自测","联调验证","提交复核"]$json$::jsonb
WHERE capability = 'impl' AND subtasks = '[]'::jsonb;

UPDATE playbook_task_template
SET subtasks = $json$["对照验收标准逐项检查","记录问题与结论","确认关闭条件"]$json$::jsonb
WHERE capability = 'review' AND subtasks = '[]'::jsonb;

CREATE INDEX ix_task_done_type ON task (task_type_code, finished_at DESC)
    WHERE status = '已完成';

CREATE INDEX ix_task_owner_open ON task (owner_id, status)
    WHERE status IN ('未开始', '进行中', '已延期');
