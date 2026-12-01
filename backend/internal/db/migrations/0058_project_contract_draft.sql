-- 0058 合同初稿下载地址
--
-- 03 合同审批表单里「合同初稿文件存放位置」会填合同初稿的直链下载地址；
-- 建项目时存下来，项目策划技能执行前由 runner 下载，作为任务输入。
ALTER TABLE project ADD COLUMN IF NOT EXISTS contract_draft_url TEXT NOT NULL DEFAULT '';
