-- 0023 移除本地开发账号，统一使用钉钉真实用户
--
-- 本地开发登录（dev_local）已下线：账号从人员表删除，页头「切换用户」也只列
-- 钉钉通讯录同步来的真实员工。历史项目如果没有别的创建人，created_by 置空。

UPDATE project
SET created_by = NULL
WHERE created_by IN (SELECT id FROM app_user WHERE dingtalk_userid = 'dev_local');

DELETE FROM app_user WHERE dingtalk_userid = 'dev_local';
