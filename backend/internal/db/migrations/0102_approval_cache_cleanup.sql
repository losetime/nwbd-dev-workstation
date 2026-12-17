-- 0102 清理审批缓存已废弃字段：不再支持人工刷新/载荷版本标记
ALTER TABLE approval_cache DROP COLUMN IF EXISTS last_manual_refresh_at;
ALTER TABLE approval_cache DROP COLUMN IF EXISTS payload_version;
