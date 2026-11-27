-- 0048 执行记录区分复核与等待输入
--
-- 复核也写 run，之前和执行混在一起；等待补充输入之前复用「失败」状态。
-- 这里补两个状态：reviewer（复核记录）、等待输入（缺输入暂停，不算失败）。

ALTER TABLE run DROP CONSTRAINT IF EXISTS run_status_check;
ALTER TABLE run ADD CONSTRAINT run_status_check
    CHECK (status IN ('排队', '运行中', '成功', '失败', '取消', '等待输入'));

ALTER TABLE run DROP CONSTRAINT IF EXISTS run_executor_kind_check;
ALTER TABLE run ADD CONSTRAINT run_executor_kind_check
    CHECK (executor_kind IN ('human', 'agent', 'external', 'reviewer'));

-- 存量：错误信息以「等待补充输入」开头的记录改回等待输入
UPDATE run SET status = '等待输入'
WHERE status = '失败' AND COALESCE(error, '') LIKE '等待补充输入%';
