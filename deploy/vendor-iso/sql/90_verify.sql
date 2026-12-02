-- 90：只读核对授权。01–03 跑完后执行，每一行 expected 应等于 actual。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi；以 newapi_app 登录（只读）。
-- 期望值来自 docs/vendor-pool-pg-contract.md 第 1、5、6 节（12-01 晚对齐网关版；12-02 加配额组）。

SELECT 'db owner' AS item, 'newapi_app' AS expected, pg_get_userbyid(datdba)::text AS actual
  FROM pg_database WHERE datname = 'newapi'
UNION ALL
SELECT 'PUBLIC can connect newapi', 'false',
       EXISTS (SELECT 1 FROM pg_database d, aclexplode(coalesce(d.datacl, acldefault('d', d.datdba))) a
                WHERE d.datname = 'newapi' AND a.grantee = 0 AND a.privilege_type = 'CONNECT')::text
UNION ALL
SELECT 'owner of channels,group_stats,key_stats,pool_model_map,quota_group_limits,quota_groups,suppliers',
       'newapi_app,newapi_app,newapi_app,newapi_app,newapi_app,newapi_app,newapi_app',
       string_agg(tableowner::text, ',' ORDER BY tablename)
  FROM pg_tables WHERE schemaname = 'public'
   AND tablename IN ('channels', 'suppliers', 'pool_model_map', 'key_stats', 'quota_groups', 'quota_group_limits', 'group_stats')
UNION ALL
SELECT 'internal supplier exists', '1', count(*)::text FROM suppliers WHERE code = 'internal'
UNION ALL
SELECT 'gw bypass RLS', 'false', rolbypassrls::text FROM pg_roles WHERE rolname = 'gateway_pool'
UNION ALL
SELECT 'gw schema CREATE', 'false', has_schema_privilege('gateway_pool', 'public', 'CREATE')::text
UNION ALL
SELECT 'gw channels table-level SELECT', 'false', has_table_privilege('gateway_pool', 'public.channels', 'SELECT')::text
UNION ALL
SELECT 'gw channels readable columns',
       'created_time,daily_usd_limit,declared_rpm,declared_tpm,declared_tpm_start,id,key,models,pool_region,pool_removed_at,pool_rev,quota_group_id,settings,status,supplier_id,type',
       coalesce(string_agg(column_name::text, ',' ORDER BY column_name), '')
  FROM information_schema.column_privileges
 WHERE grantee = 'gateway_pool' AND table_schema = 'public' AND table_name = 'channels' AND privilege_type = 'SELECT'
UNION ALL
SELECT 'gw channels INSERT/UPDATE/DELETE', 'false',
       (has_table_privilege('gateway_pool', 'public.channels', 'INSERT,UPDATE,DELETE')
        OR has_any_column_privilege('gateway_pool', 'public.channels', 'INSERT,UPDATE'))::text
UNION ALL
SELECT 'channels RLS enabled', 'true', relrowsecurity::text FROM pg_class WHERE oid = 'public.channels'::regclass
UNION ALL
SELECT 'policy gateway_supplier_rows', 'SELECT {gateway_pool} ((supplier_id > 0) AND (pool_standby = false))',
       coalesce(max(cmd || ' ' || roles::text || ' ' || qual), 'missing')
  FROM pg_policies WHERE schemaname = 'public' AND tablename = 'channels' AND policyname = 'gateway_supplier_rows'
UNION ALL
SELECT 'gw suppliers / pool_model_map SELECT', 'true',
       (has_table_privilege('gateway_pool', 'public.suppliers', 'SELECT')
        AND has_table_privilege('gateway_pool', 'public.pool_model_map', 'SELECT'))::text
UNION ALL
SELECT 'gw suppliers / pool_model_map write', 'false',
       (has_table_privilege('gateway_pool', 'public.suppliers', 'INSERT,UPDATE,DELETE')
        OR has_table_privilege('gateway_pool', 'public.pool_model_map', 'INSERT,UPDATE,DELETE'))::text
UNION ALL
SELECT 'gw key_stats SELECT,INSERT,UPDATE', 'true',
       (has_table_privilege('gateway_pool', 'public.key_stats', 'SELECT')
        AND has_table_privilege('gateway_pool', 'public.key_stats', 'INSERT')
        AND has_table_privilege('gateway_pool', 'public.key_stats', 'UPDATE'))::text
UNION ALL
SELECT 'gw key_stats DELETE', 'false', has_table_privilege('gateway_pool', 'public.key_stats', 'DELETE')::text
UNION ALL
SELECT 'gw quota_groups table-level SELECT', 'false', has_table_privilege('gateway_pool', 'public.quota_groups', 'SELECT')::text
UNION ALL
SELECT 'gw quota_groups readable columns',
       'account_fingerprint,aws_api_type,cloud_type,daily_usd_limit,declared_rpm,declared_tpd,declared_tpm,declared_tpm_start,id,region,status,supplier_id',
       coalesce(string_agg(column_name::text, ',' ORDER BY column_name), '')
  FROM information_schema.column_privileges
 WHERE grantee = 'gateway_pool' AND table_schema = 'public' AND table_name = 'quota_groups' AND privilege_type = 'SELECT'
UNION ALL
SELECT 'gw quota_groups / quota_group_limits write', 'false',
       (has_table_privilege('gateway_pool', 'public.quota_groups', 'INSERT,UPDATE,DELETE')
        OR has_any_column_privilege('gateway_pool', 'public.quota_groups', 'INSERT,UPDATE')
        OR has_table_privilege('gateway_pool', 'public.quota_group_limits', 'INSERT,UPDATE,DELETE'))::text
UNION ALL
SELECT 'gw quota_group_limits SELECT', 'true', has_table_privilege('gateway_pool', 'public.quota_group_limits', 'SELECT')::text
UNION ALL
SELECT 'gw group_stats SELECT,INSERT,UPDATE', 'true',
       (has_table_privilege('gateway_pool', 'public.group_stats', 'SELECT')
        AND has_table_privilege('gateway_pool', 'public.group_stats', 'INSERT')
        AND has_table_privilege('gateway_pool', 'public.group_stats', 'UPDATE'))::text
UNION ALL
SELECT 'gw group_stats DELETE', 'false', has_table_privilege('gateway_pool', 'public.group_stats', 'DELETE')::text
UNION ALL
SELECT 'gw users / tokens SELECT', 'false',
       (has_any_column_privilege('gateway_pool', 'public.users', 'SELECT')
        OR has_any_column_privilege('gateway_pool', 'public.tokens', 'SELECT'))::text
UNION ALL
SELECT 'channels old limit columns (rpm_limit,tpm_start) gone', '0', count(*)::text
  FROM information_schema.columns
 WHERE table_schema = 'public' AND table_name = 'channels' AND column_name IN ('rpm_limit', 'tpm_start')
UNION ALL
SELECT 'key_stats aligned columns', 'effective_tpm,last_min_errors,last_min_rate_limited,last_min_requests',
       coalesce(string_agg(column_name::text, ',' ORDER BY column_name), '')
  FROM information_schema.columns
 WHERE table_schema = 'public' AND table_name = 'key_stats'
   AND column_name IN ('effective_tpm', 'last_min_requests', 'last_min_rate_limited', 'last_min_errors')
UNION ALL
SELECT 'pool_model_map unique (model,cloud_type,region)', 'idx_pool_model_map_model_cloud_region',
       coalesce(string_agg(indexname::text, ',' ORDER BY indexname), '')
  FROM pg_indexes
 WHERE schemaname = 'public' AND tablename = 'pool_model_map' AND indexdef LIKE 'CREATE UNIQUE INDEX%'
   AND indexname <> 'pool_model_map_pkey'
UNION ALL
SELECT 'gw other tables with any privilege', '0', count(*)::text
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public'
   AND c.relkind IN ('r', 'p', 'v', 'm')
   AND c.relname NOT IN ('channels', 'key_stats', 'suppliers', 'pool_model_map', 'quota_groups', 'quota_group_limits', 'group_stats')
   AND (has_table_privilege('gateway_pool', c.oid, 'SELECT,INSERT,UPDATE,DELETE,TRUNCATE')
        OR has_any_column_privilege('gateway_pool', c.oid, 'SELECT,INSERT,UPDATE'));
