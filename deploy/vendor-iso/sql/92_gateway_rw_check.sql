-- 92：以网关账号验证「读 channels、写 key_stats」真能执行。整段在一个事务里，最后 ROLLBACK，不留任何数据。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi；以 gateway_ro 登录。从 psql Pod 执行（MANUAL-useast V2）。
-- 时机：sql/01–03 之后；有供应商渠道（A5 我方 key）后跑，rows_visible 才大于 0。
-- 写入用的 channel_id = -1（key_stats 没有外键，-1 不会和真实渠道冲突）；语句是契约第 5 节的两条 upsert 原文。
-- 输出只有计数，不打印 key（明文或密文）。

\set ON_ERROR_STOP on
BEGIN;

-- 读：网关增量拉取用的 11 列都能选（LIMIT 0 只出表头，不出数据）
SELECT id, supplier_id, type, key, status, models, settings, declared_tpm, pool_rev, pool_removed_at, created_time
  FROM channels ORDER BY pool_rev LIMIT 0;

-- 读：只出计数
SELECT count(id)                                       AS rows_visible,
       count(*) FILTER (WHERE supplier_id = 0)         AS platform_rows_expect_0,
       count(*) FILTER (WHERE key LIKE 'enc:v1:%')     AS encrypted_keys,
       count(*) FILTER (WHERE key NOT LIKE 'enc:v1:%') AS plaintext_keys_expect_0,
       coalesce(max(pool_rev), 0)                      AS max_pool_rev
  FROM channels;

SELECT count(*) AS suppliers_visible FROM suppliers;
SELECT count(*) AS model_map_rows FROM pool_model_map;

-- 写：状态即时写（契约第 5 节）
INSERT INTO key_stats (channel_id, state, state_reason, state_since, active_at, ended_at, cooldown_until, updated_at)
VALUES (-1, 'active', '', now(), now(), NULL, NULL, now())
ON CONFLICT (channel_id) DO UPDATE SET
    state = EXCLUDED.state, state_reason = EXCLUDED.state_reason, state_since = EXCLUDED.state_since,
    active_at = COALESCE(key_stats.active_at, EXCLUDED.active_at),
    ended_at = EXCLUDED.ended_at, cooldown_until = EXCLUDED.cooldown_until, updated_at = now();

-- 写：累计值绝对值（契约第 5 节），走 ON CONFLICT 的 UPDATE 分支
INSERT INTO key_stats (channel_id, cooldown_count, ramp_pct, last_min_tokens, requests, rate_limited, errors_total,
    input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, list_cost_usd, last_used_at, at_ms, updated_at)
VALUES (-1, 0, 100, 10, 1, 0, 0, 1, 1, 0, 0, 0.000001, now(), 1, now())
ON CONFLICT (channel_id) DO UPDATE SET
    cooldown_count = EXCLUDED.cooldown_count, ramp_pct = EXCLUDED.ramp_pct, last_min_tokens = EXCLUDED.last_min_tokens,
    requests = EXCLUDED.requests, rate_limited = EXCLUDED.rate_limited, errors_total = EXCLUDED.errors_total,
    input_tokens = EXCLUDED.input_tokens, output_tokens = EXCLUDED.output_tokens,
    cache_read_tokens = EXCLUDED.cache_read_tokens, cache_write_tokens = EXCLUDED.cache_write_tokens,
    list_cost_usd = EXCLUDED.list_cost_usd, last_used_at = EXCLUDED.last_used_at,
    at_ms = EXCLUDED.at_ms, updated_at = now()
WHERE key_stats.at_ms <= EXCLUDED.at_ms;

SELECT state AS write_state_expect_active, ramp_pct AS write_ramp_expect_100, requests AS write_requests_expect_1
  FROM key_stats WHERE channel_id = -1;

ROLLBACK;

SELECT count(*) AS leftover_rows_expect_0 FROM key_stats WHERE channel_id = -1;
