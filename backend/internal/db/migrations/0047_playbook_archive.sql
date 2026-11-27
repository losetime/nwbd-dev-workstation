-- 0047 流程版本收敛：合同实施 v1 停用，只保留 v2
UPDATE playbook SET status = '已停用'
WHERE id = 'pb_contract_v1' AND status = '已发布';
