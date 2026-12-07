-- 94：撤销 04 给 dms_ro 的全部授权（04 的回滚）。
-- 谁跑：以 newapi_app 登录，和 04 一样用 k8s/91-dms-ro-grant-job.yaml 跑（把 Job 里的文件名换成本文件）。
-- 跑完后在 PolarDB 控制台「账号管理」删账号 dms_ro；DMS 里的实例先删，否则 DMS 会一直报连不上。

ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE SELECT ON TABLES FROM dms_ro;

DO $$
DECLARE
  t record;
BEGIN
  FOR t IN
    SELECT c.relname FROM pg_class c
    WHERE c.relnamespace = 'public'::regnamespace AND c.relrowsecurity
  LOOP
    EXECUTE format('DROP POLICY IF EXISTS dms_ro_read_all ON public.%I', t.relname);
  END LOOP;
END
$$;

-- 表级和列级授权一起收回（REVOKE ALL ON 表 会同时收回列级授权）
DO $$
DECLARE
  t record;
BEGIN
  FOR t IN
    SELECT c.relname FROM pg_class c
    WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p', 'v', 'm')
  LOOP
    EXECUTE format('REVOKE ALL ON public.%I FROM dms_ro', t.relname);
  END LOOP;
END
$$;

REVOKE USAGE ON SCHEMA public FROM dms_ro;
REVOKE CONNECT ON DATABASE newapi FROM dms_ro;
