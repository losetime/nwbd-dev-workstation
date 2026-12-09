-- 0067 采购生产阶段：正常启动并接入钉钉采购审批
--
-- 背景：采购生产原先 optional + skip_only，流程管家每次都跳过；TT34 任务类型与模板
-- 只存在于某台环境的数据库里（系统管理页面手工建的），新环境不可复现。
--
-- 本迁移做三件事：
--   1. 幂等补齐 TT34「项目硬件采购清单」任务类型；
--   2. 为已发布且含「采购生产」的 playbook 幂等补齐任务模板；
--   3. 采购生产改为正常阶段（可选=false、只能跳过=false）。
--
-- 回滚：
--   UPDATE playbook_stage SET optional = true, skip_only = true WHERE stage_key = '采购生产';
--   DELETE FROM playbook_task_template WHERE stage_key = '采购生产' AND task_type_code = 'TT34';
--   DELETE FROM task_type WHERE code = 'TT34';  -- 仅当确认无历史任务引用

-- ---------- 1. 任务类型 ----------
INSERT INTO task_type
    (code, name, group_name, archive_stage, archive_folder, archive_note, sort_order, enabled, default_project_role)
VALUES
    ('TT34', '项目硬件采购清单', '项目任务', '六 采购与外包', '采购与外包', '采购清单、比价与采购审批材料', 134, true, '研发')
ON CONFLICT (code) DO UPDATE
SET enabled = true,
    default_project_role = COALESCE(NULLIF(task_type.default_project_role, ''), EXCLUDED.default_project_role);

-- ---------- 2. 任务模板 ----------
INSERT INTO playbook_task_template
    (id, playbook_id, stage_key, task_type_code, name, capability, estimate_hours, acceptance, skills, subtasks, sort_order)
SELECT
    substr(md5(p.id || ':' || s.stage_key || ':TT34'), 1, 26),
    p.id, s.stage_key, 'TT34', '项目硬件采购清单', '', 8, '[]'::jsonb, '[]'::jsonb, '[]'::jsonb, 1
FROM playbook p
JOIN playbook_stage s ON s.playbook_id = p.id
WHERE p.status = '已发布'
  AND s.stage_key = '采购生产'
  AND NOT EXISTS (
      SELECT 1 FROM playbook_task_template t
      WHERE t.playbook_id = p.id AND t.stage_key = s.stage_key AND t.task_type_code = 'TT34'
  );

-- ---------- 3. 阶段改为正常启动 ----------
UPDATE playbook_stage s
SET optional = false, skip_only = false
FROM playbook p
WHERE p.id = s.playbook_id
  AND p.status = '已发布'
  AND s.stage_key = '采购生产';
