-- 0099 项目编号唯一约束只约束未隐藏项目
-- 隐藏（软删除）的旧项目不再阻塞同编号新项目创建；把新项目隐藏后也可以恢复旧项目。
DROP INDEX IF EXISTS ux_project_code;
CREATE UNIQUE INDEX IF NOT EXISTS ux_project_code ON project (code)
    WHERE code <> '' AND deleted_at IS NULL;
