-- 90：只读核对授权。01–03 跑完后执行，每一行 expected 应等于 actual。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi；以 newapi_app 登录（只读）。
-- 期望值来自 PR #2 docs/vendor-pool-pg-contract.md 第 1、6 节（PR #2 提交 3330f3a）。

SELECT 'db owner' AS item, 'newapi_app' AS expected, pg_get_userbyid(datdba)::text AS actual
  FROM pg_database WHERE datname = 'newapi'
UNION ALL
SELECT 'PUBLIC can connect newapi', 'false',
       EXISTS (SELECT 1 FROM pg_database d, aclexplode(coalesce(d.datacl, acldefault('d', d.datdba))) a
                WHERE d.datname = 'newapi' AND a.grantee = 0 AND a.privilege_type = 'CONNECT')::text
UNION ALL
SELECT 'owner of channels,key_stats,pool_model_map,suppliers', 'newapi_app,newapi_app,newapi_app,newapi_app',
       string_agg(tableowner::text, ',' ORDER BY tablename)
  FROM pg_tables WHERE schemaname = 'public' AND tablename IN ('channels', 'suppliers', 'pool_model_map', 'key_stats')
UNION ALL
SELECT 'internal supplier exists', '1', count(*)::text FROM suppliers WHERE code = 'internal'
UNION ALL
SELECT 'gw bypass RLS', 'false', rolbypassrls::text FROM pg_roles WHERE rolname = 'gateway_ro'
UNION ALL
SELECT 'gw schema CREATE', 'false', has_schema_privilege('gateway_ro', 'public', 'CREATE')::text
UNION ALL
SELECT 'gw channels table-level SELECT', 'false', has_table_privilege('gateway_ro', 'public.channels', 'SELECT')::text
UNION ALL
SELECT 'gw channels readable columns',
       'created_time,declared_tpm,id,key,models,pool_removed_at,pool_rev,settings,status,supplier_id,type',
       coalesce(string_agg(column_name::text, ',' ORDER BY column_name), '')
  FROM information_schema.column_privileges
 WHERE grantee = 'gateway_ro' AND table_schema = 'public' AND table_name = 'channels' AND privilege_type = 'SELECT'
UNION ALL
SELECT 'gw channels INSERT/UPDATE/DELETE', 'false',
       (has_table_privilege('gateway_ro', 'public.channels', 'INSERT,UPDATE,DELETE')
        OR has_any_column_privilege('gateway_ro', 'public.channels', 'INSERT,UPDATE'))::text
UNION ALL
SELECT 'channels RLS enabled', 'true', relrowsecurity::text FROM pg_class WHERE oid = 'public.channels'::regclass
UNION ALL
SELECT 'policy gateway_supplier_rows', 'SELECT {gateway_ro} (supplier_id > 0)',
       coalesce(max(cmd || ' ' || roles::text || ' ' || qual), 'missing')
  FROM pg_policies WHERE schemaname = 'public' AND tablename = 'channels' AND policyname = 'gateway_supplier_rows'
UNION ALL
SELECT 'gw suppliers / pool_model_map SELECT', 'true',
       (has_table_privilege('gateway_ro', 'public.suppliers', 'SELECT')
        AND has_table_privilege('gateway_ro', 'public.pool_model_map', 'SELECT'))::text
UNION ALL
SELECT 'gw suppliers / pool_model_map write', 'false',
       (has_table_privilege('gateway_ro', 'public.suppliers', 'INSERT,UPDATE,DELETE')
        OR has_table_privilege('gateway_ro', 'public.pool_model_map', 'INSERT,UPDATE,DELETE'))::text
UNION ALL
SELECT 'gw key_stats SELECT,INSERT,UPDATE', 'true',
       (has_table_privilege('gateway_ro', 'public.key_stats', 'SELECT')
        AND has_table_privilege('gateway_ro', 'public.key_stats', 'INSERT')
        AND has_table_privilege('gateway_ro', 'public.key_stats', 'UPDATE'))::text
UNION ALL
SELECT 'gw key_stats DELETE', 'false', has_table_privilege('gateway_ro', 'public.key_stats', 'DELETE')::text
UNION ALL
SELECT 'gw users / tokens SELECT', 'false',
       (has_any_column_privilege('gateway_ro', 'public.users', 'SELECT')
        OR has_any_column_privilege('gateway_ro', 'public.tokens', 'SELECT'))::text
UNION ALL
SELECT 'gw other tables with any privilege', '0', count(*)::text
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public'
   AND c.relkind IN ('r', 'p', 'v', 'm')
   AND c.relname NOT IN ('channels', 'key_stats', 'suppliers', 'pool_model_map')
   AND (has_table_privilege('gateway_ro', c.oid, 'SELECT,INSERT,UPDATE,DELETE,TRUNCATE')
        OR has_any_column_privilege('gateway_ro', c.oid, 'SELECT,INSERT,UPDATE'));
