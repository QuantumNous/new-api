-- 01：收紧库 newapi 的默认权限，给网关账号开连接和 schema 用法。
-- 在哪跑：隔离区 PolarDB PG 16（pc-0xir7cuuq82lulka1），库 newapi。
-- 谁跑：以 newapi_app 登录（库 owner，PolarDB 控制台建库时把所有者选成 newapi_app，RUNBOOK N6）。
--       从隔离区集群里的一次性 psql Pod 执行（RUNBOOK A4），PG 不开公网。
-- 时机：N6 之后任意时刻；RUNBOOK 里放在 A4 第一条。
-- 账号和库本身在 PolarDB 控制台建（账号管理 / 数据库管理），不在这里建，密码不经过 SQL。
-- 网关账号 12-01 晚改名 gateway_pool（原 gateway_ro；契约「变更记录」第 7 条）。

-- 默认 PUBLIC 能连任何库：收回，只放行网关账号（newapi_app 是 owner，本来就能连）。
REVOKE ALL ON DATABASE newapi FROM PUBLIC;
GRANT CONNECT ON DATABASE newapi TO gateway_pool;

-- PG15+ 的 public schema 归 pg_database_owner（即 newapi_app），PUBLIC 默认只有 USAGE：收回，只给网关账号。
-- 报「must be owner of schema public」时：改用 PolarDB 高权限账号执行本段。
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO gateway_pool;
