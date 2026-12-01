-- 99：整体回滚（删库删账号，不可恢复）。
-- 这是生产删除操作：执行前要用户明确批准，并确认 New API Deployment 已缩到 0 或已删除（否则连接占着库删不掉）。
-- 在哪跑：隔离区 PolarDB PG 16，连 postgres 库，用高权限账号。
-- 只在「整体放弃夜A、库里没有要保留的号商 key」时用；只想回到部署前状态而保留数据时不要跑这个文件。

-- 断开残留连接（高权限账号能断普通账号的连接）。
SELECT pg_terminate_backend(pid)
  FROM pg_stat_activity
 WHERE datname = 'vendor_newapi' AND pid <> pg_backend_pid();

DROP DATABASE IF EXISTS vendor_newapi;
DROP ROLE IF EXISTS vendor_gateway_ro;
DROP ROLE IF EXISTS vendor_newapi;
