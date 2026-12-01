-- 0055 对话消息元数据：记录本轮走快速回答还是工作区执行
ALTER TABLE task_message ADD COLUMN IF NOT EXISTS meta JSONB NOT NULL DEFAULT '{}'::jsonb;
