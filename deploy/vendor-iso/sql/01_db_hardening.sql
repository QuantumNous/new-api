-- 01：收紧库 newapi 的默认权限，给网关账号开 schema 用法。
-- 在哪跑：隔离区 PolarDB PG 16（pc-0xir7cuuq82lulka1），库 newapi。
-- 谁跑：以 newapi_app 登录（库 owner，PolarDB 控制台建库时把所有者选成 newapi_app，RUNBOOK N6）。
--       从隔离区集群里的一次性 psql Pod 执行（RUNBOOK A4），PG 不开公网。
-- 时机：N6 建完账号和库之后、02 之前；早于或晚于 New API 首次启动都可以。
-- 账号和库本身在 PolarDB 控制台建（账号管理 / 数据库管理），不在这里建，密码不经过 SQL。

-- 默认 PUBLIC 能连任何库：收回，只放行网关账号（newapi_app 是 owner，本来就能连）。
REVOKE ALL ON DATABASE newapi FROM PUBLIC;
GRANT CONNECT ON DATABASE newapi TO gateway_ro;

-- PG15+ 的 public schema 归 pg_database_owner（即 newapi_app），PUBLIC 默认只有 USAGE：收回，只给网关账号。
-- 报「must be owner of schema public」时：改用 PolarDB 高权限账号执行本段，或在控制台给 newapi_app 授 schema 权限。
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO gateway_ro;

-- 临时：让网关账号在 02 里建 key_stats（key_stats 由网关建、归网关账号所有）。03 第一行收回。
GRANT CREATE ON SCHEMA public TO gateway_ro;
