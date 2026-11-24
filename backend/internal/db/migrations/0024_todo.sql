-- 0024 系统待办：项目自动创建后提醒研发部经理创建项目策划任务
--
-- 「我的待办」原来只聚合任务/困难/风险/审批，没有独立待办记录。
-- 这里加一张 todo 表，存放系统生成的待办（目前只有 project_plan 一种）。

CREATE TABLE todo (
    id         VARCHAR(26) PRIMARY KEY,
    user_id    VARCHAR(26) NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
    project_id VARCHAR(26) REFERENCES project (id) ON DELETE CASCADE,
    kind       VARCHAR(24) NOT NULL,
    title      VARCHAR(255) NOT NULL,
    status     VARCHAR(16) NOT NULL DEFAULT '待处理' CHECK (status IN ('待处理', '已完成')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    done_at    TIMESTAMPTZ,
    UNIQUE (user_id, kind, project_id)
);

CREATE INDEX ix_todo_user_status ON todo (user_id, status, created_at DESC);
