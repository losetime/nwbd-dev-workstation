-- 合同验收阶段：研制总结、验收汇报排在验收测试和验收报告之前。
UPDATE playbook_task_template
SET sort_order = CASE task_type_code
    WHEN 'TT31' THEN 1
    WHEN 'TT32' THEN 2
    WHEN 'TT28' THEN 3
    WHEN 'TT30' THEN 4
    ELSE sort_order
END
WHERE stage_key = '合同验收'
  AND task_type_code IN ('TT31', 'TT32', 'TT28', 'TT30');

-- 统一为「任务缺少负责人」：旧的提前启动待加人迁移过来。
DELETE FROM todo t
USING todo d
WHERE t.kind = 'early_start_blocked'
  AND d.kind = 'task_missing_owner'
  AND t.user_id = d.user_id
  AND COALESCE(t.project_id, '') = COALESCE(d.project_id, '');

UPDATE todo
SET kind = 'task_missing_owner',
    title = replace(title, '提前启动待加人：', '任务缺少负责人：')
WHERE kind = 'early_start_blocked';
