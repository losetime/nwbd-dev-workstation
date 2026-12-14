-- 0087 项目代码仓库配置
--
-- 背景：编码/自测试任务要求先绑定平台侧代码仓库，仓库地址是事实来源；
-- 本地目录只是某台机器上的 clone。未绑定仓库时不允许开始编码任务，MCP 也不展示任务包。
--
-- repo_url       平台登记的仓库地址（支持 git@host:group/repo.git、https://、ssh://）
-- default_branch 默认分支，默认 main
--
-- 兼容性：默认空仓库地址 + main 分支，存量项目行为不变。

ALTER TABLE project ADD COLUMN IF NOT EXISTS repo_url TEXT NOT NULL DEFAULT '';
ALTER TABLE project ADD COLUMN IF NOT EXISTS default_branch VARCHAR(100) NOT NULL DEFAULT 'main';
