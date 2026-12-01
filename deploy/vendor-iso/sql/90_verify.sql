-- 90：只读核对。01–03 跑完后执行，每一行 expected 应等于 actual。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi；newapi_app 或 gateway_ro 登录都可以（只读）。
-- suppliers / pool_model_map 还没建时，相关行不出现，不算失败。

SELECT 'db owner' AS item, 'newapi_app' AS expected, pg_get_userbyid(datdba)::text AS actual
  FROM pg_database WHERE datname = 'newapi'
UNION ALL
SELECT 'PUBLIC can connect newapi', 'false',
       EXISTS (SELECT 1 FROM pg_database d, aclexplode(coalesce(d.datacl, acldefault('d', d.datdba))) a
                WHERE d.datname = 'newapi' AND a.grantee = 0 AND a.privilege_type = 'CONNECT')::text
UNION ALL
SELECT 'channels owner', 'newapi_app', tableowner::text FROM pg_tables WHERE schemaname = 'public' AND tablename = 'channels'
UNION ALL
SELECT 'key_stats owner', 'gateway_ro', tableowner::text FROM pg_tables WHERE schemaname = 'public' AND tablename = 'key_stats'
UNION ALL
SELECT 'app key_stats SELECT', 'true', has_table_privilege('newapi_app', 'public.key_stats', 'SELECT')::text
UNION ALL
SELECT 'gw schema CREATE', 'false', has_schema_privilege('gateway_ro', 'public', 'CREATE')::text
UNION ALL
SELECT 'gw channels table-level SELECT', 'false', has_table_privilege('gateway_ro', 'public.channels', 'SELECT')::text
UNION ALL
SELECT 'gw channels some column SELECT', 'true', has_any_column_privilege('gateway_ro', 'public.channels', 'SELECT')::text
UNION ALL
SELECT 'gw channels INSERT/UPDATE/DELETE', 'false',
       (has_table_privilege('gateway_ro', 'public.channels', 'INSERT,UPDATE,DELETE')
        OR has_any_column_privilege('gateway_ro', 'public.channels', 'INSERT,UPDATE'))::text
UNION ALL
SELECT 'gw key_stats SELECT,INSERT,UPDATE', 'true',
       (has_table_privilege('gateway_ro', 'public.key_stats', 'SELECT')
        AND has_table_privilege('gateway_ro', 'public.key_stats', 'INSERT')
        AND has_table_privilege('gateway_ro', 'public.key_stats', 'UPDATE'))::text
UNION ALL
SELECT 'gw ' || c.relname || ' SELECT', 'true', has_table_privilege('gateway_ro', c.oid, 'SELECT')::text
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public' AND c.relname IN ('suppliers', 'pool_model_map')
UNION ALL
SELECT 'gw users SELECT', 'false', has_any_column_privilege('gateway_ro', 'public.users', 'SELECT')::text
UNION ALL
SELECT 'gw tokens SELECT', 'false', has_any_column_privilege('gateway_ro', 'public.tokens', 'SELECT')::text
UNION ALL
SELECT 'gw other tables with any privilege', '0', count(*)::text
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public'
   AND c.relkind IN ('r', 'p', 'v', 'm')
   AND c.relname NOT IN ('channels', 'key_stats', 'suppliers', 'pool_model_map')
   AND (has_table_privilege('gateway_ro', c.oid, 'SELECT,INSERT,UPDATE,DELETE,TRUNCATE')
        OR has_any_column_privilege('gateway_ro', c.oid, 'SELECT,INSERT,UPDATE'));

-- 网关能读的 channels 列：与 docs/vendor-pool-pg-contract.md 的清单逐个对照。
SELECT column_name AS gateway_ro_readable_channels_column
  FROM information_schema.column_privileges
 WHERE grantee = 'gateway_ro' AND table_schema = 'public' AND table_name = 'channels' AND privilege_type = 'SELECT'
 ORDER BY column_name;
