-- 90：只读核对授权。01–03（含 02、02b、02c、02d）跑完后执行，每一行 expected 应等于 actual。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi；以 newapi_app 登录（只读）。
-- 期望值来自 docs/vendor-pool-pg-contract.md 第 1、5、6 节（12-01 晚对齐网关版；12-02 加配额组；
--   12-02 晚放宽网关账号授权：全部表读写 + 默认权限，见契约「变更记录」第 11 条；
--   12-03 加 pool_request_logs 三项，见契约「变更记录」第 12 条、第 5.2 节；要求 02c 已跑；
--   12-03 加 pool_usage_hourly 一项，见契约「变更记录」第 14 条、第 5.3 节；要求 02d 已跑；
--   12-07 加上游报错原文的两项（两张表的新列），见契约「变更记录」第 20 条；要求 02e 已跑）。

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
SELECT 'gw schema USAGE', 'true', has_schema_privilege('gateway_pool', 'public', 'USAGE')::text
UNION ALL
SELECT 'tables in public where gw lacks SELECT/INSERT/UPDATE/DELETE', '0', count(*)::text
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p')
   AND CASE WHEN c.relkind IN ('r', 'p')
            THEN NOT (has_table_privilege('gateway_pool', c.oid, 'SELECT') AND has_table_privilege('gateway_pool', c.oid, 'INSERT')
                      AND has_table_privilege('gateway_pool', c.oid, 'UPDATE') AND has_table_privilege('gateway_pool', c.oid, 'DELETE'))
            ELSE false END
UNION ALL
SELECT 'tables in public where gw has TRUNCATE/REFERENCES/TRIGGER', '0', count(*)::text
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p')
   AND CASE WHEN c.relkind IN ('r', 'p') THEN has_table_privilege('gateway_pool', c.oid, 'TRUNCATE,REFERENCES,TRIGGER') ELSE false END
UNION ALL
SELECT 'sequences in public where gw lacks USAGE', '0', count(*)::text
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public' AND c.relkind = 'S'
   AND CASE WHEN c.relkind = 'S' THEN NOT has_sequence_privilege('gateway_pool', c.oid, 'USAGE') ELSE false END
UNION ALL
-- 上面三项的权限函数都包在 CASE 里：规划器可能先对别的 relkind 的行求值，has_sequence_privilege 碰到非序列会报
--   「"pg_toast_xxxxx" is not a sequence」（真实库上复现过），按 relkind 过滤后再调权限函数的地方一律这样写。
-- 默认权限：只对设置它的角色（应为建表的 newapi_app，即当前登录用户）以后建的对象生效
SELECT 'default privileges for gw set by current user (S = sequences, r = tables)',
       'S:SELECT/UPDATE/USAGE,r:DELETE/INSERT/SELECT/UPDATE',
       coalesce(string_agg(d.defaclobjtype::text || ':' || a.privs, ',' ORDER BY d.defaclobjtype::text COLLATE "C"), 'missing')
  FROM pg_default_acl d
  JOIN pg_namespace n ON n.oid = d.defaclnamespace AND n.nspname = 'public'
  CROSS JOIN LATERAL (
       SELECT string_agg(x.privilege_type, '/' ORDER BY x.privilege_type) AS privs
         FROM aclexplode(d.defaclacl) x
        WHERE x.grantee = (SELECT oid FROM pg_roles WHERE rolname = 'gateway_pool')) a
 WHERE pg_get_userbyid(d.defaclrole) = current_user AND d.defaclobjtype IN ('r', 'S') AND a.privs IS NOT NULL
UNION ALL
SELECT 'channels RLS enabled', 'true', relrowsecurity::text FROM pg_class WHERE oid = 'public.channels'::regclass
UNION ALL
SELECT 'policy gateway_supplier_rows', 'ALL {gateway_pool} ((supplier_id > 0) AND (pool_standby = false))',
       coalesce(max(cmd || ' ' || roles::text || ' ' || qual), 'missing')
  FROM pg_policies WHERE schemaname = 'public' AND tablename = 'channels' AND policyname = 'gateway_supplier_rows'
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
-- 12-03 号池请求日志（契约第 5.2 节）：表由 02c 以 newapi_app 建，授权靠 03 的默认权限，03 不为它改。
--   权限函数按 oid 调（表或序列不在时这几行是 missing，不会报错）。
SELECT 'pool_request_logs exists, owner', 'newapi_app',
       coalesce(max(tableowner::text), 'missing')
  FROM pg_tables WHERE schemaname = 'public' AND tablename = 'pool_request_logs'
UNION ALL
SELECT 'gw on pool_request_logs INSERT/SELECT/DELETE', 'true',
       coalesce(max((has_table_privilege('gateway_pool', c.oid, 'INSERT') AND has_table_privilege('gateway_pool', c.oid, 'SELECT')
                     AND has_table_privilege('gateway_pool', c.oid, 'DELETE'))::text), 'missing')
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public' AND c.relname = 'pool_request_logs' AND c.relkind IN ('r', 'p')
UNION ALL
SELECT 'gw on pool_request_logs_id_seq USAGE', 'true',
       coalesce(max(CASE WHEN c.relkind = 'S' THEN has_sequence_privilege('gateway_pool', c.oid, 'USAGE')::text END), 'missing')
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public' AND c.relname = 'pool_request_logs_id_seq' AND c.relkind = 'S'
UNION ALL
SELECT 'pool_request_logs unique index on log_id', 'uidx_prl_log_id',
       coalesce(max(indexname::text), 'missing')
  FROM pg_indexes WHERE schemaname = 'public' AND tablename = 'pool_request_logs'
   AND indexname = 'uidx_prl_log_id' AND indexdef LIKE 'CREATE UNIQUE INDEX%(log_id)%'
UNION ALL
-- 12-03 号池消耗统计（契约第 5.3 节）：表由 02d 以 newapi_app 建；表不在时这一行是 missing。
SELECT 'pool_usage_hourly exists, owner', 'newapi_app',
       coalesce(max(tableowner::text), 'missing')
  FROM pg_tables WHERE schemaname = 'public' AND tablename = 'pool_usage_hourly'
UNION ALL
-- 12-07 上游报错原文（契约「变更记录」第 20 条）：02e 给两张表补的列；没跑 02e 时为空或缺几项。
SELECT 'pool_request_logs 02e columns', 'error_message,error_source,kind,upstream_request_id',
       coalesce(string_agg(column_name::text, ',' ORDER BY column_name), '')
  FROM information_schema.columns
 WHERE table_schema = 'public' AND table_name = 'pool_request_logs'
   AND column_name IN ('kind', 'error_source', 'error_message', 'upstream_request_id')
UNION ALL
SELECT 'key_stats 02e columns',
       'last_error_at,last_error_message,last_error_request_id,last_error_source,last_error_status,model_blocks,state_detail',
       coalesce(string_agg(column_name::text, ',' ORDER BY column_name), '')
  FROM information_schema.columns
 WHERE table_schema = 'public' AND table_name = 'key_stats'
   AND column_name IN ('state_detail', 'last_error_at', 'last_error_source', 'last_error_status',
                       'last_error_message', 'last_error_request_id', 'model_blocks');
