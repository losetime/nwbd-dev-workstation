-- 0028 流程即数据：playbook（项目类型 → 阶段 → 门禁 → 任务模板）
--
-- 第一版从现有阶段模板导入，版本化；项目创建时锁定版本，后续流程调整不影响老项目。
-- 任务模板先留空，M1 再按阶段补齐；门禁策略给默认值。

CREATE TABLE playbook (
    id           VARCHAR(26) PRIMARY KEY,
    project_type VARCHAR(32) NOT NULL,
    version      INTEGER NOT NULL,
    status       VARCHAR(16) NOT NULL DEFAULT '草稿' CHECK (status IN ('草稿', '已发布', '已停用')),
    gate_policy  JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by   VARCHAR(26),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ,
    UNIQUE (project_type, version)
);

CREATE TABLE playbook_stage (
    playbook_id    VARCHAR(26) NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
    stage_key      VARCHAR(64) NOT NULL,
    name           VARCHAR(64) NOT NULL,
    sort_order     INTEGER NOT NULL,
    entry_criteria JSONB NOT NULL DEFAULT '{}'::jsonb,
    exit_criteria  JSONB NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (playbook_id, stage_key)
);

CREATE TABLE playbook_task_template (
    id             VARCHAR(26) PRIMARY KEY,
    playbook_id    VARCHAR(26) NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
    stage_key      VARCHAR(64) NOT NULL,
    task_type_code VARCHAR(16) NOT NULL,
    name           VARCHAR(128) NOT NULL DEFAULT '',
    capability     VARCHAR(32) NOT NULL DEFAULT '',
    estimate_hours NUMERIC(8, 2) NOT NULL DEFAULT 0,
    acceptance     JSONB NOT NULL DEFAULT '[]'::jsonb,
    skills         JSONB NOT NULL DEFAULT '[]'::jsonb,
    sort_order     INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX ix_playbook_type ON playbook (project_type, version DESC);
CREATE INDEX ix_playbook_template_stage ON playbook_task_template (playbook_id, stage_key);

-- 门禁默认策略：L1 自动、L2 项目经理、L3 部门经理、L4 禁止
INSERT INTO playbook (id, project_type, version, status, gate_policy, published_at) VALUES
    ('pb_contract_v1', '合同实施项目', 1, '已发布',
     '{"l1_max_amount":50,"l2_max_amount":200,"high_risk_flags":["高风险"],"critical_stages":["合同验收","整改结项"],"medium_stages":["测试定版","交付试用"]}'::jsonb,
     now()),
    ('pb_self_v1', '自研项目', 1, '已发布',
     '{"l1_max_amount":50,"l2_max_amount":200,"high_risk_flags":["高风险"],"critical_stages":[],"medium_stages":["测试定版","交付试用"]}'::jsonb,
     now()),
    ('pb_presale_v1', '售前项目', 1, '已发布',
     '{"l1_max_amount":50,"l2_max_amount":200,"high_risk_flags":["高风险"],"critical_stages":[],"medium_stages":[]}'::jsonb,
     now()),
    ('pb_aftersale_v1', '售后项目', 1, '已发布',
     '{"l1_max_amount":50,"l2_max_amount":200,"high_risk_flags":["高风险"],"critical_stages":[],"medium_stages":[]}'::jsonb,
     now())
ON CONFLICT (id) DO NOTHING;

INSERT INTO playbook_stage (playbook_id, stage_key, name, sort_order) VALUES
    ('pb_contract_v1', '项目策划', '项目策划', 1),
    ('pb_contract_v1', '需求分析', '需求分析', 2),
    ('pb_contract_v1', '系统设计', '系统设计', 3),
    ('pb_contract_v1', '开发实现', '开发实现', 4),
    ('pb_contract_v1', '测试定版', '测试定版', 5),
    ('pb_contract_v1', '交付试用', '交付试用', 6),
    ('pb_contract_v1', '合同验收', '合同验收', 7),
    ('pb_contract_v1', '整改结项', '整改结项', 8),
    ('pb_self_v1', '项目策划', '项目策划', 1),
    ('pb_self_v1', '需求分析', '需求分析', 2),
    ('pb_self_v1', '系统设计', '系统设计', 3),
    ('pb_self_v1', '开发实现', '开发实现', 4),
    ('pb_self_v1', '测试定版', '测试定版', 5),
    ('pb_self_v1', '交付试用', '交付试用', 6),
    ('pb_presale_v1', '需求对接', '需求对接', 1),
    ('pb_presale_v1', '评估验证', '评估验证', 2),
    ('pb_presale_v1', '持续跟进', '持续跟进', 3)
ON CONFLICT (playbook_id, stage_key) DO NOTHING;
