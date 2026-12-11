-- 0074 合同实施项目：默认打开三个「意见归零」任务
--
-- 2026-12-11 确认：需求评审、软件设计评审、验收意见三个归零任务要默认生成。
-- 只改「合同实施项目」，其它项目类型保持原样。
-- 存量项目如果已经保存过执行配置（显式 project_task_rule），这里一并取消跳过；
-- 新建项目由 store.contractDefaultTasks 的默认值生效。

UPDATE project_task_rule r
SET skip = FALSE,
    updated_at = now()
FROM project p
WHERE r.project_id = p.id
  AND p.type = '合同实施项目'
  AND r.task_type_code IN ('TT10', 'TT17', 'TT33')
  AND r.skip = TRUE;
