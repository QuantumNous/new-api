-- 03：给网关账号授权（列级 SELECT + 行级策略 + 两张只读表 + key_stats 读写）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（全部表的 owner；owner 不受行级策略影响）。从 psql Pod 执行（RUNBOOK A4）。
-- 时机：New API 首次启动迁移完成（channels、suppliers、pool_model_map 已建）且 02 之后。
-- 来源：PR #2 docs/vendor-pool-pg-contract.md 第 6 节原文（PR #2 提交 3330f3a）；
--   只多了一行 DROP POLICY IF EXISTS，让本文件可以重复执行。
-- 不做 ALTER DEFAULT PRIVILEGES：New API 以后加的列和表不自动对网关可见，要读新列时补列级 GRANT。

GRANT USAGE ON SCHEMA public TO gateway_ro;

-- channels：只给列，不给 base_url / setting / header_override 等
GRANT SELECT (id, supplier_id, type, key, status, models, settings, declared_tpm,
              pool_rev, pool_removed_at, created_time) ON channels TO gateway_ro;
-- 行级：网关只看得到供应商渠道（owner newapi_app 不受影响）
ALTER TABLE channels ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS gateway_supplier_rows ON channels;
CREATE POLICY gateway_supplier_rows ON channels FOR SELECT TO gateway_ro USING (supplier_id > 0);

GRANT SELECT ON suppliers, pool_model_map TO gateway_ro;
GRANT SELECT, INSERT, UPDATE ON key_stats TO gateway_ro;
