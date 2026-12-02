-- 03：给网关账号 gateway_pool 授权（列级 SELECT + 行级策略 + 两张只读表 + key_stats 读写）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（全部表的 owner；owner 不受行级策略影响）。从 psql Pod 执行（RUNBOOK A4）。
-- 时机：New API 启动迁移完成（channels、suppliers、pool_model_map、quota_groups、quota_group_limits 已建）且 02、02b 之后
--   （group_stats 由 02b 建，不在时本文件报错）。
-- 来源：docs/vendor-pool-pg-contract.md 第 6 节原文（12-01 晚对齐网关版：账号改名 gateway_pool，
--   channels 列级授权 14 列，含改名后的 declared_tpm_start、declared_rpm；行级只看非候补的供应商渠道；
--   12-02 配额组：channels 加 quota_group_id、pool_region 两列，quota_groups 指定列、quota_group_limits、group_stats 读写）。
--   可重复执行：GRANT 重复执行无副作用，策略先 DROP IF EXISTS 再建。
-- 账号名：12-01 前叫 gateway_ro。已经建过 gateway_ro 的库先由高权限账号执行
--   ALTER ROLE gateway_ro RENAME TO gateway_pool;
--   （授权跟着角色走；SCRAM 密码改名后仍有效，MD5 密码会被清空要重设），再跑本文件补新列授权。
-- 不做 ALTER DEFAULT PRIVILEGES：New API 以后加的列和表不自动对网关可见，要读新列时补列级 GRANT。

GRANT USAGE ON SCHEMA public TO gateway_pool;

-- channels：只给列，不给 base_url / setting / header_override / key_fingerprint / pool_standby 等
GRANT SELECT (id, supplier_id, type, key, status, models, settings, declared_tpm, declared_tpm_start, declared_rpm,
              daily_usd_limit, pool_rev, pool_removed_at, created_time) ON channels TO gateway_pool;
-- 行级：网关只看得到非候补的供应商渠道（owner newapi_app 不受影响）
ALTER TABLE channels ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS gateway_supplier_rows ON channels;
CREATE POLICY gateway_supplier_rows ON channels FOR SELECT TO gateway_pool USING (supplier_id > 0 AND pool_standby = false);

GRANT SELECT ON suppliers, pool_model_map TO gateway_pool;
-- key_stats：表级读写（含第 5 节全部列，含 12-01 新加的四列），不给 DELETE
GRANT SELECT, INSERT, UPDATE ON key_stats TO gateway_pool;

-- 配额组（12-02）：channels 的组归属和区域；quota_groups 只给限流要用的列和账号指纹（不给 name、account_label）
GRANT SELECT (quota_group_id, pool_region) ON channels TO gateway_pool;
GRANT SELECT (id, supplier_id, cloud_type, region, aws_api_type, account_fingerprint, declared_tpm, declared_tpm_start,
              declared_rpm, declared_tpd, daily_usd_limit, status) ON quota_groups TO gateway_pool;
GRANT SELECT ON quota_group_limits TO gateway_pool;
-- group_stats：表级读写，不给 DELETE（同 key_stats）
GRANT SELECT, INSERT, UPDATE ON group_stats TO gateway_pool;
