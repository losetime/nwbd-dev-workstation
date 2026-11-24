-- 0025 项目来源：平台自建 / 钉钉审批
--
-- 手工新建的项目来源为「平台自建」；03 合同审批自动建的项目来源为「钉钉审批」。
-- 已有关联合同实例的项目回填为钉钉审批，其余保留平台自建。

ALTER TABLE project
    ADD COLUMN source VARCHAR(16) NOT NULL DEFAULT '平台自建'
        CHECK (source IN ('平台自建', '钉钉审批'));

UPDATE project
SET source = '钉钉审批'
WHERE COALESCE(dt_contract_instance_id, '') <> '';
