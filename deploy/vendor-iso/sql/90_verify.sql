-- 90：只读核对。01–03 跑完后执行，每一行的 expected 列与 actual 列应一致。
-- 在哪跑：隔离区 PolarDB PG 16，连 vendor_newapi 库；任一能登录本库的账号都可以跑（只读）。

\connect vendor_newapi

SELECT 'db owner' AS item, 'vendor_newapi' AS expected,
       pg_get_userbyid(datdba)::text AS actual
  FROM pg_database WHERE datname = 'vendor_newapi'
UNION ALL
SELECT 'channels owner', 'vendor_newapi', tableowner::text FROM pg_tables WHERE schemaname = 'public' AND tablename = 'channels'
UNION ALL
SELECT 'key_stats owner', 'vendor_newapi', tableowner::text FROM pg_tables WHERE schemaname = 'public' AND tablename = 'key_stats'
UNION ALL
SELECT 'gw channels SELECT', 'true', has_table_privilege('vendor_gateway_ro', 'public.channels', 'SELECT')::text
UNION ALL
SELECT 'gw channels UPDATE', 'false', has_table_privilege('vendor_gateway_ro', 'public.channels', 'UPDATE')::text
UNION ALL
SELECT 'gw channels INSERT', 'false', has_table_privilege('vendor_gateway_ro', 'public.channels', 'INSERT')::text
UNION ALL
SELECT 'gw channels DELETE', 'false', has_table_privilege('vendor_gateway_ro', 'public.channels', 'DELETE')::text
UNION ALL
SELECT 'gw key_stats SELECT', 'true', has_table_privilege('vendor_gateway_ro', 'public.key_stats', 'SELECT')::text
UNION ALL
SELECT 'gw key_stats INSERT', 'true', has_table_privilege('vendor_gateway_ro', 'public.key_stats', 'INSERT')::text
UNION ALL
SELECT 'gw key_stats UPDATE', 'true', has_table_privilege('vendor_gateway_ro', 'public.key_stats', 'UPDATE')::text
UNION ALL
SELECT 'gw key_stats DELETE', 'false', has_table_privilege('vendor_gateway_ro', 'public.key_stats', 'DELETE')::text
UNION ALL
SELECT 'gw users SELECT', 'false', has_table_privilege('vendor_gateway_ro', 'public.users', 'SELECT')::text
UNION ALL
SELECT 'gw tokens SELECT', 'false', has_table_privilege('vendor_gateway_ro', 'public.tokens', 'SELECT')::text
UNION ALL
SELECT 'gw other tables with any privilege', '0',
       count(*)::text
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public'
   AND c.relkind IN ('r', 'p', 'v', 'm')
   AND c.relname NOT IN ('channels', 'key_stats')
   AND has_table_privilege('vendor_gateway_ro', c.oid, 'SELECT,INSERT,UPDATE,DELETE');
