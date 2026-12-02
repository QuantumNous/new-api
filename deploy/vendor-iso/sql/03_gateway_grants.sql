-- 03：给网关账号 gateway_pool 授权（public 下全部表和序列可读写 + 默认权限 + channels 行级策略）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（全部表的 owner；owner 不受行级策略影响）。从 psql Pod 执行（RUNBOOK A4）。
--   ALTER DEFAULT PRIVILEGES 只对执行它的角色以后建的对象生效，所以必须以建表的 newapi_app 执行，不能换高权限账号。
-- 时机：New API 启动迁移完成（channels、suppliers、pool_model_map、quota_groups、quota_group_limits 已建）且 02、02b 之后
--   （key_stats、group_stats 由 02、02b 建，跑得早了这两张表拿不到授权；之后建的表靠默认权限也会自动带上）。
-- 来源：docs/vendor-pool-pg-contract.md 第 6 节原文。
--   12-02 晚用户定：网关账号给所有读写授权，不再按表按列收紧（契约「变更记录」第 11 条）。
--   之前是 channels、quota_groups 列级 SELECT，suppliers、pool_model_map、quota_group_limits 只读，key_stats、group_stats 不能 DELETE。
-- 可重复执行：GRANT、ALTER DEFAULT PRIVILEGES 重复执行无副作用，策略先 DROP IF EXISTS 再建。
-- 已经跑过旧版 03 的库：以 newapi_app 直接重跑本文件即可。旧的列级授权留着无害（表级授权已覆盖），不用 REVOKE；
--   行级策略由只管 SELECT 换成 FOR ALL。
-- 不给 TRUNCATE、REFERENCES、TRIGGER，不给 schema 的 CREATE，不给 BYPASSRLS。
-- 账号名：12-01 前叫 gateway_ro。已经建过 gateway_ro 的库先由高权限账号执行
--   ALTER ROLE gateway_ro RENAME TO gateway_pool;
--   （授权跟着角色走；SCRAM 密码改名后仍有效，MD5 密码会被清空要重设），再跑本文件。

GRANT USAGE ON SCHEMA public TO gateway_pool;

-- 12-02 晚用户定：网关账号对库里全部表可读写，不再按表按列收紧；以后加表加列不用再补授权
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO gateway_pool;
GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA public TO gateway_pool;
-- 以后新建的表和序列自动带同样的授权（只对执行这两句的角色之后建的对象生效，所以必须以建表的 newapi_app 执行）
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO gateway_pool;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO gateway_pool;

-- channels 的行过滤保留：这是数据约定，不是权限收紧。网关的全量读语句不带这个条件，靠它只看到非候补的供应商渠道
-- （owner newapi_app 不受影响）。FOR ALL：读、改、删都只作用于这批行，新插入的行也要满足这个条件
ALTER TABLE channels ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS gateway_supplier_rows ON channels;
CREATE POLICY gateway_supplier_rows ON channels FOR ALL TO gateway_pool USING (supplier_id > 0 AND pool_standby = false);
