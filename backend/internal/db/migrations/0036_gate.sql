-- 0036 M3.2 阶段门禁
--
-- gate 每个项目每个阶段一条，记录出口条件评估结果；
-- 项目策划补上必需任务模板（TT01），让门禁可以通用评估，而不是写死规则。

ALTER TABLE gate ADD COLUMN updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

CREATE UNIQUE INDEX ux_gate_project_stage ON gate (project_id, stage_key);

INSERT INTO playbook_task_template
    (id, playbook_id, stage_key, task_type_code, name, capability, estimate_hours, acceptance, skills, sort_order)
VALUES
    ('ptc_plan_01', 'pb_contract_v1', '项目策划', 'TT01', '项目策划', 'doc.write', 8, '[]', '[]', 1),
    ('pts_plan_01', 'pb_self_v1', '项目策划', 'TT01', '项目策划', 'doc.write', 8, '[]', '[]', 1)
ON CONFLICT (id) DO NOTHING;
