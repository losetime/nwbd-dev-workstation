-- 0072 模型名改由 NWBD_WS_MODEL_NAME 决定
--
-- 初始化数据里把三个智能体的 model_name 写死成了 deepseek-v4.1-flash，
-- 换模型网关（如公司百炼）时会覆盖环境变量，导致调用 404。
-- 清掉这个旧默认值，保留管理员显式改过的其它模型。

UPDATE agent_profile
SET model_name = '', updated_at = now()
WHERE model_name = 'deepseek-v4.1-flash';
