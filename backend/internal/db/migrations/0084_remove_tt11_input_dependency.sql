-- 0084 移除 TT11 的跨阶段文件依赖
--
-- TT11 的合同/需求分析由技能输入契约带入；需求阶段完成由阶段门禁保证。
-- 任务前置只保留真正的任务顺序，TT15/TT17 的同阶段依赖不动。

UPDATE task_type
SET depends_on = '[]'::jsonb, updated_at = now()
WHERE code = 'TT11' AND depends_on = '["TT08"]'::jsonb;
