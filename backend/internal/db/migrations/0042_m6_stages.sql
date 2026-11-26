-- 0042 M6：合同实施 11 阶段、可选阶段、项目策划执行者与技能模板
--
-- 1. 合同实施项目对齐官方项目策划任务书的 11 个阶段；硬件设计/采购生产/现场调试可选且暂时只能跳过。
-- 2. 里程碑/门禁增加「不适用」，用于被跳过的阶段。
-- 3. 删除周报任务类型；执行者改为项目策划执行者；任务类型可指定默认执行者。
-- 4. 新增 agent_skill，提示词/输出类型可在页面配置；任务产出增加归档状态。

-- ---------- 状态枚举 ----------
ALTER TABLE milestone DROP CONSTRAINT milestone_status_check;
ALTER TABLE milestone ADD CONSTRAINT milestone_status_check
    CHECK (status IN ('未开始', '进行中', '已完成', '已延期', '不适用'));

ALTER TABLE gate DROP CONSTRAINT gate_status_check;
ALTER TABLE gate ADD CONSTRAINT gate_status_check
    CHECK (status IN ('待评估', '通过', '驳回', '自动通过', '不适用'));

-- ---------- 阶段可选 ----------
ALTER TABLE playbook_stage ADD COLUMN optional BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE playbook_stage ADD COLUMN skip_only BOOLEAN NOT NULL DEFAULT false;

-- ---------- 任务类型默认执行者、归档状态 ----------
ALTER TABLE task_type ADD COLUMN executor_actor_id VARCHAR(26) REFERENCES actor (id);
ALTER TABLE task ADD COLUMN archive_status VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE task ADD COLUMN archive_error VARCHAR(500) NOT NULL DEFAULT '';

-- ---------- 合同实施 playbook v2 ----------
INSERT INTO playbook (id, project_type, version, status, gate_policy)
VALUES ('pb_contract_v2', '合同实施项目', 2, '已发布',
        '{"l1_max_amount":50,"l2_max_amount":200,"medium_stages":["测试出厂","交付试用"],"critical_stages":["合同验收","整改结项"],"high_risk_flags":["高风险"]}'::jsonb);

INSERT INTO playbook_stage (playbook_id, stage_key, name, sort_order, entry_criteria, exit_criteria, optional, skip_only) VALUES
('pb_contract_v2', '项目策划', '项目策划', 1, '{}', '{}', false, false),
('pb_contract_v2', '需求分析', '需求分析', 2, '{}', '{}', false, false),
('pb_contract_v2', '系统设计', '系统设计', 3, '{}', '{}', false, false),
('pb_contract_v2', '硬件设计', '硬件设计', 4, '{}', '{}', true, true),
('pb_contract_v2', '采购生产', '采购生产', 5, '{}', '{}', true, true),
('pb_contract_v2', '开发实现', '开发实现', 6, '{}', '{}', false, false),
('pb_contract_v2', '测试出厂', '测试出厂', 7, '{}', '{}', false, false),
('pb_contract_v2', '现场调试', '现场调试', 8, '{}', '{}', true, true),
('pb_contract_v2', '交付试用', '交付试用', 9, '{}', '{}', false, false),
('pb_contract_v2', '合同验收', '合同验收', 10, '{}', '{}', false, false),
('pb_contract_v2', '整改结项', '整改结项', 11, '{}', '{}', false, false);

-- 复制 v1 任务模板；测试定版改名测试出厂；新阶段暂不配置任务。
INSERT INTO playbook_task_template
    (id, playbook_id, stage_key, task_type_code, name, capability, estimate_hours, acceptance, skills, subtasks, sort_order)
SELECT substr(md5(random()::text || t.id), 1, 26), 'pb_contract_v2',
       CASE t.stage_key WHEN '测试定版' THEN '测试出厂' ELSE t.stage_key END,
       t.task_type_code, t.name, t.capability, t.estimate_hours, t.acceptance, t.skills, t.subtasks, t.sort_order
FROM playbook_task_template t
JOIN playbook p ON p.id = t.playbook_id
WHERE p.id = 'pb_contract_v1' AND p.status = '已发布';

-- ---------- 周报下线 ----------
DELETE FROM eval_case WHERE kind = 'weekly_report';
DELETE FROM task_type WHERE code = 'TT34';
UPDATE autonomy_setting SET actions = actions - 'weekly_report.create' WHERE scope = 'global';

-- ---------- 执行者与技能模板 ----------
UPDATE actor SET name = '项目策划执行者', updated_at = now()
WHERE id = 'agent_executor_0000001';
UPDATE agent_profile SET capabilities = '{project.plan}', updated_at = now()
WHERE actor_id = 'agent_executor_0000001';

UPDATE task_type SET executor_actor_id = 'agent_executor_0000001' WHERE code = 'TT01';

CREATE TABLE agent_skill (
    id               VARCHAR(26) PRIMARY KEY,
    code             VARCHAR(64) NOT NULL UNIQUE,
    name             VARCHAR(120) NOT NULL,
    kind             VARCHAR(16) NOT NULL DEFAULT 'execute',
    task_type_code   VARCHAR(16) REFERENCES task_type (code) ON DELETE CASCADE,
    output_kind      VARCHAR(24) NOT NULL DEFAULT 'markdown',
    prompt           TEXT NOT NULL DEFAULT '',
    context_config   JSONB NOT NULL DEFAULT '{}'::jsonb,
    version          INTEGER NOT NULL DEFAULT 1,
    enabled          BOOLEAN NOT NULL DEFAULT true,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (kind IN ('execute', 'review')),
    CHECK (output_kind IN ('markdown', 'docx_plan'))
);

CREATE UNIQUE INDEX ux_agent_skill_task_type ON agent_skill (task_type_code, kind)
    WHERE task_type_code IS NOT NULL;

INSERT INTO agent_skill (id, code, name, kind, task_type_code, output_kind, prompt, context_config, version)
VALUES ('01M8SKILLPROJECTPLAN0001', 'project.plan', '项目策划书', 'execute', 'TT01', 'docx_plan',
$prompt$你是诺维研发部的项目策划执行者。根据项目信息生成《项目策划任务书》的结构化内容。
只输出 JSON，不要 Markdown 代码块，不要解释。字段必须完整：
{
  "project_name": "", "project_code": "", "doc_no": "NW-PLAN-001", "version": "A",
  "prepared_by": "", "reviewed_by": "", "approved_by": "",
  "overview": "项目概述", "identifiers": "项目标识", "standards": ["引用标准"],
  "requirements": "技术要求", "indicators": "指标要求",
  "hardware": [{"name":"", "count":"", "config":""}],
  "software": [{"name":"", "count":"", "config":""}],
  "network": [{"name":"", "count":"", "config":""}],
  "staffing": [{"role":"商务专员","count":"0","days":"0"},{"role":"项目经理","count":"0","days":"0"},{"role":"UI","count":"0","days":"0"},{"role":"开发","count":"0","days":"0"},{"role":"测试","count":"0","days":"0"},{"role":"需求","count":"0","days":"0"},{"role":"实施","count":"0","days":"0"},{"role":"其他","count":"0","days":"0"}],
  "schedule": [{"stage":"项目策划","start":"YYYY-MM-DD","end":"YYYY-MM-DD","note":""}],
  "budget": [{"item":"硬件费用","amount":"0","note":""},{"item":"直接人工","amount":"0","note":""},{"item":"软件采购服务","amount":"0","note":""},{"item":"差旅费","amount":"0","note":""},{"item":"会议费（会场）","amount":"0","note":""},{"item":"专家咨询费","amount":"0","note":""},{"item":"实施费用（驻场）","amount":"0","note":""},{"item":"检测测试费","amount":"0","note":""},{"item":"外协费","amount":"0","note":""},{"item":"智能体费用","amount":"0","note":""},{"item":"其他直接支出","amount":"0","note":""}],
  "deliverables": [{"name":"", "unit":"", "count":"", "note":""}]
}
规则：进度计划必须覆盖项目全部阶段，日期用 YYYY-MM-DD；经费金额单位为元，不确定写 0；不要编造合同额和人员；标准只写项目适用的国标/行标；项目名称和代号必须与输入一致。$prompt$,
'{"include":["project","milestones","members","tasks","risks","knowledge"]}'::jsonb, 1);
