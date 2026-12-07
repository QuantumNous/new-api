-- 04：给 DMS 用的只读账号 dms_ro 授权（库 newapi 的 public 下全部表可读，带密钥的列除外）。
-- 在哪跑：隔离区 PolarDB PG 16（pc-0xir7cuuq82lulka1），库 newapi。
-- 谁跑：以 newapi_app 登录（全部表的 owner）。用 k8s/91-dms-ro-grant-job.yaml 的一次性 Job 跑，
--   Job 从 Secret vendor-newapi 的 SQL_DSN 取连接，密码不经过人手。
--   ALTER DEFAULT PRIVILEGES 只对执行它的角色以后建的对象生效，所以必须以建表的 newapi_app 执行。
-- 前提：dms_ro 已在 PolarDB 控制台「账号管理」建好（普通账号；密码只在控制台和 DMS 登记表单里出现）。
-- 用途：dms_ro 是美西站 DMS（dms-us-west-1.aliyun.com）登记这个实例用的登录账号，查询走 DMS 的审批和权限。
-- 可重复执行：GRANT、REVOKE、ALTER DEFAULT PRIVILEGES 重复执行无副作用，策略先 DROP IF EXISTS 再建。
--   New API 加了表或列之后重跑一次即可；加了新的密钥列，先把它补进下面的 deny 列表再跑。
-- 不给写权限，不给序列，不给 schema 的 CREATE，不给 BYPASSRLS。
-- 回滚：以 newapi_app 跑 94_dms_ro_revoke.sql，然后在 PolarDB 控制台删账号 dms_ro。

GRANT CONNECT ON DATABASE newapi TO dms_ro;
GRANT USAGE ON SCHEMA public TO dms_ro;

DO $$
DECLARE
  -- 带明文或密钥材料的列：不给 dms_ro 读（12-07 用户定）。
  -- 表不存在或列不存在时跳过，不报错。
  deny text[] := ARRAY[
    'tokens.key',                         -- 号商 / 用户访问令牌明文，可直接拿来调用
    'users.password',                     -- 登录密码哈希
    'users.access_token',                 -- 旧版面板访问令牌明文
    'channels.key',                       -- 上游 key（号池 key 是密文，其他渠道可能是明文）
    'channels.pool_egress',               -- 出口代理配置（密文，可能含代理凭据）
    'channels.header_override',           -- 可能含 Authorization 等请求头
    'options.value',                      -- 系统设置值，含 Stripe / OAuth / SMTP 等密钥
    'custom_oauth_providers.client_secret',
    'login_encryption_keys.private_key_pem',
    'two_fas.secret',                     -- TOTP 种子
    'two_fa_backup_codes.code_hash',
    'user_access_tokens.token_hash',
    'user_sessions.refresh_hash',
    'user_sessions.previous_refresh_hash',
    'auth_flows.token_hash',
    'redemptions.key'                     -- 兑换码明文，可直接兑换额度
  ];
  t record;
  cols text;
BEGIN
  FOR t IN
    SELECT c.relname, c.relrowsecurity, pg_get_userbyid(c.relowner) AS owner
    FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p', 'v', 'm')
    ORDER BY c.relname
  LOOP
    IF t.owner <> current_user THEN
      RAISE WARNING '跳过 %：owner 是 %，不是 %', t.relname, t.owner, current_user;
      CONTINUE;
    END IF;

    SELECT string_agg(quote_ident(a.attname), ', ' ORDER BY a.attnum) INTO cols
    FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
    WHERE c.relname = t.relname AND c.relnamespace = 'public'::regnamespace
      AND a.attnum > 0 AND NOT a.attisdropped
      AND (t.relname || '.' || a.attname) <> ALL (deny);

    IF EXISTS (SELECT 1 FROM unnest(deny) d WHERE split_part(d, '.', 1) = t.relname) THEN
      -- 有密钥列的表：先收回表级 SELECT（防止以前授过），再逐列授权；以后新加的列默认读不到
      EXECUTE format('REVOKE ALL ON public.%I FROM dms_ro', t.relname);
      IF cols IS NOT NULL THEN
        EXECUTE format('GRANT SELECT (%s) ON public.%I TO dms_ro', cols, t.relname);
      END IF;
      RAISE NOTICE '列级 %', t.relname;
    ELSE
      EXECUTE format('GRANT SELECT ON public.%I TO dms_ro', t.relname);
    END IF;

    -- 开了行级安全的表（目前是 channels，03 给网关加的），没有策略的角色一行都看不到：给 dms_ro 一条只读全表的策略
    IF t.relrowsecurity THEN
      EXECUTE format('DROP POLICY IF EXISTS dms_ro_read_all ON public.%I', t.relname);
      EXECUTE format('CREATE POLICY dms_ro_read_all ON public.%I FOR SELECT TO dms_ro USING (true)', t.relname);
      RAISE NOTICE '行级策略 %', t.relname;
    END IF;
  END LOOP;
END
$$;

-- 以后 newapi_app 新建的表自动可读（整表）。新表里要是有密钥列，要补进上面的 deny 列表后重跑本文件
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO dms_ro;
