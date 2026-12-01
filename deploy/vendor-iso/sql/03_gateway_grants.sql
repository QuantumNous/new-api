-- 03：收回网关账号的建表权限，给网关开 New API 表的只读。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（channels 等表由 New API 启动迁移时建，owner 是 newapi_app，只有它能授权）。
-- 时机：New API 首次启动成功之后（RUNBOOK A2），以及 02 之后。
-- 不做 ALTER DEFAULT PRIVILEGES：New API 以后升级新建的表不应自动对网关可见。

-- 02 建完 key_stats 就收回。网关若要在运行时自己迁移 key_stats，见 RUNBOOK 待确认 Q5，届时再定。
REVOKE CREATE ON SCHEMA public FROM gateway_ro;

-- channels 列级 SELECT。列清单以 PR #2 的 docs/vendor-pool-pg-contract.md 为准，该文件还没出现（2026-12-01 查 aeb8bf1）。
-- TODO：把尖括号换成契约里网关要读的列名（逗号分隔）。没换就执行，这一行是语法错误，psql 会在这里停下，不会多授。
GRANT SELECT (<从 docs/vendor-pool-pg-contract.md 抄列名>) ON TABLE channels TO gateway_ro;

-- suppliers、pool_model_map：PR #2 aeb8bf1 里还没有这两张表。等 New API 换成带这两张表的镜像、启动迁移建表之后，
-- 以 newapi_app 再执行下面两行（契约若改成列级，照 channels 的写法改）：
-- GRANT SELECT ON TABLE suppliers TO gateway_ro;
-- GRANT SELECT ON TABLE pool_model_map TO gateway_ro;
