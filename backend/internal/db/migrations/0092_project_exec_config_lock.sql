-- 项目配置确认记录：部门经理确认项目启动时固化当前执行配置并锁定任务跳过。
ALTER TABLE project ADD COLUMN IF NOT EXISTS exec_confirmed_at TIMESTAMP WITH TIME ZONE;
ALTER TABLE project ADD COLUMN IF NOT EXISTS exec_confirmed_by VARCHAR(26);
ALTER TABLE project
    ADD CONSTRAINT project_exec_confirmed_by_fkey
    FOREIGN KEY (exec_confirmed_by) REFERENCES app_user(id);
