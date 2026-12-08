-- 项目岗位约束同步到新口径：项目经理 / UI / 研发 / 测试 / 质量
ALTER TABLE project_member DROP CONSTRAINT IF EXISTS project_member_project_role_check;
ALTER TABLE project_member ADD CONSTRAINT project_member_project_role_check
    CHECK (project_role IN ('项目经理', 'UI', '研发', '测试', '质量'));
