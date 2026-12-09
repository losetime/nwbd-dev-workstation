-- 0071 任务类型支持「任务模板」文件
--
-- 需求：需求对接（TT07）任务下发时，提醒负责人先下载需求分析模板。
-- 模板存放在 Nextcloud 组文件夹「研发工作台文件模板」下，路径相对该组文件夹。
--
-- 回滚：ALTER TABLE task_type DROP COLUMN IF EXISTS template_path;

ALTER TABLE task_type ADD COLUMN IF NOT EXISTS template_path VARCHAR(512) NOT NULL DEFAULT '';

UPDATE task_type
SET template_path = '研发工作台文件模板/软件需求分析-模板.docx'
WHERE code = 'TT07' AND COALESCE(template_path, '') = '';
