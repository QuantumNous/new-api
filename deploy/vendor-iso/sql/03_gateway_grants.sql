-- 03：给网关只读账号授权。
-- 在哪跑：隔离区 PolarDB PG 16，连 vendor_newapi 库。
-- 谁跑：执行人，以 vendor_newapi 身份登录（channels 表由 New API 启动时建，owner 是 vendor_newapi，只有它能授权）。
-- 时机：New API 首次启动成功之后（channels 表要先存在），以及 02 之后。
-- 结果：vendor_gateway_ro 对 channels 只 SELECT；对 key_stats SELECT/INSERT/UPDATE；其余表一律无权限。

\connect vendor_newapi

-- PG15+ 的 public schema 默认只给 PUBLIC USAGE；收回后只放行网关账号，防止以后新建的账号顺带能看表名。
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO vendor_gateway_ro;

GRANT SELECT ON TABLE channels TO vendor_gateway_ro;
GRANT SELECT, INSERT, UPDATE ON TABLE key_stats TO vendor_gateway_ro;

-- 不做 ALTER DEFAULT PRIVILEGES：New API 以后升级新建的表不应自动对网关可见。
