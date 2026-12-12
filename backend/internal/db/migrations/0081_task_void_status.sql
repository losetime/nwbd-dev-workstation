-- 0081 任务状态「已取消」改为「已废弃」，并记录废弃原因
--
-- 语义：任务作废后不再参与门禁 / 依赖存在性 / 进度统计等“是否还算数”的判断。
-- 废弃只由「前置依赖变更」流程产生，原因写入 void_reason，界面悬停状态标签即可查看。
-- 项目状态的「已取消」是独立概念，保持不变。
--
-- 顺序注意：必须先删旧约束（否则改值会违反旧 CHECK），改完数据再加新约束
--（否则新约束校验存量行会失败）。

ALTER TABLE task DROP CONSTRAINT IF EXISTS task_status_check;

ALTER TABLE task ADD COLUMN IF NOT EXISTS void_reason TEXT;

-- 存量数据：把历史「已取消」任务改为「已废弃」并补原因
UPDATE task
 SET status     = '已废弃',
     void_reason = COALESCE(void_reason, '前置依赖未满足，已废弃；依赖满足后由系统重新下发')
 WHERE status = '已取消';

ALTER TABLE task ADD CONSTRAINT task_status_check
    CHECK (status IN ('未开始', '进行中', '已完成', '已延期', '已废弃'));

-- 待补充输入请求增加「已关闭」：任务被废弃时关闭仍挂着的输入请求
ALTER TABLE task_skill_input_request DROP CONSTRAINT IF EXISTS task_skill_input_request_status_check;
ALTER TABLE task_skill_input_request ADD CONSTRAINT task_skill_input_request_status_check
    CHECK (status IN ('待补充', '已提交', '已关闭'));
