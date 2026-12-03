-- 92：以网关账号验证「读 channels、写 key_stats」真能执行。整段在一个事务里，最后 ROLLBACK，不留任何数据。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi；以 gateway_pool 登录。从 psql Pod 执行（MANUAL-useast V2）。
-- 时机：sql/01–03 之后；有供应商渠道（A5 我方 key）后跑，rows_visible 才大于 0。
-- 写入用的 channel_id = -1（key_stats 没有外键，-1 不会和真实渠道冲突）；语句是契约第 5 节三条写入语句原文，参数代入字面值。
-- 读用的是契约第 3 节推荐的全量读（只读未下线的行）。
-- 输出只有计数，不打印 key（明文或密文）。

\set ON_ERROR_STOP on
BEGIN;

-- 读：契约第 3 节推荐的全量读（LIMIT 0 只出表头，不出数据）
SELECT id, supplier_id, type, key, status, models, settings, declared_tpm, declared_tpm_start, declared_rpm,
       daily_usd_limit, pool_rev, pool_removed_at, created_time, COALESCE(base_url, '') AS base_url
  FROM channels WHERE pool_removed_at = 0 LIMIT 0;

-- 读：只出计数
SELECT count(id)                                       AS rows_visible,
       count(*) FILTER (WHERE pool_removed_at = 0)     AS rows_listed,
       count(*) FILTER (WHERE supplier_id = 0)         AS platform_rows_expect_0,
       count(*) FILTER (WHERE key LIKE 'enc:v1:%')     AS encrypted_keys,
       count(*) FILTER (WHERE key NOT LIKE 'enc:v1:%') AS plaintext_keys_expect_0,
       coalesce(max(pool_rev), 0)                      AS max_pool_rev
  FROM channels;

SELECT count(*) AS suppliers_visible FROM suppliers;
SELECT count(*) AS model_map_rows, count(*) FILTER (WHERE region = '*') AS model_map_fallback_rows FROM pool_model_map;

-- 写：状态即时写（契约第 5 节）
INSERT INTO key_stats (channel_id, state, state_reason, state_since, active_at, ended_at, at_ms, updated_at)
VALUES (-1, 'active', '', now(), now(), NULL, 1, now())
ON CONFLICT (channel_id) DO UPDATE SET
    state = EXCLUDED.state, state_reason = EXCLUDED.state_reason, state_since = EXCLUDED.state_since,
    active_at = COALESCE(key_stats.active_at, EXCLUDED.active_at),
    ended_at = EXCLUDED.ended_at, at_ms = EXCLUDED.at_ms, updated_at = now();

-- 写：累计值按增量加（契约第 5 节），跑两次模拟两个副本，走 ON CONFLICT 的 UPDATE 分支
INSERT INTO key_stats (channel_id, requests, rate_limited, errors_total, input_tokens, output_tokens,
    cache_read_tokens, cache_write_tokens, list_cost_usd, cooldown_count, last_used_at, at_ms, updated_at)
VALUES (-1, 1, 0, 0, 1, 1, 0, 0, 0.000001, 0, now(), 2, now())
ON CONFLICT (channel_id) DO UPDATE SET
    requests = key_stats.requests + EXCLUDED.requests,
    rate_limited = key_stats.rate_limited + EXCLUDED.rate_limited,
    errors_total = key_stats.errors_total + EXCLUDED.errors_total,
    input_tokens = key_stats.input_tokens + EXCLUDED.input_tokens,
    output_tokens = key_stats.output_tokens + EXCLUDED.output_tokens,
    cache_read_tokens = key_stats.cache_read_tokens + EXCLUDED.cache_read_tokens,
    cache_write_tokens = key_stats.cache_write_tokens + EXCLUDED.cache_write_tokens,
    list_cost_usd = key_stats.list_cost_usd + EXCLUDED.list_cost_usd,
    cooldown_count = key_stats.cooldown_count + EXCLUDED.cooldown_count,
    last_used_at = GREATEST(key_stats.last_used_at, EXCLUDED.last_used_at),
    at_ms = EXCLUDED.at_ms, updated_at = now();
INSERT INTO key_stats (channel_id, requests, rate_limited, errors_total, input_tokens, output_tokens,
    cache_read_tokens, cache_write_tokens, list_cost_usd, cooldown_count, last_used_at, at_ms, updated_at)
VALUES (-1, 1, 0, 0, 1, 1, 0, 0, 0.000001, 0, now(), 3, now())
ON CONFLICT (channel_id) DO UPDATE SET
    requests = key_stats.requests + EXCLUDED.requests,
    rate_limited = key_stats.rate_limited + EXCLUDED.rate_limited,
    errors_total = key_stats.errors_total + EXCLUDED.errors_total,
    input_tokens = key_stats.input_tokens + EXCLUDED.input_tokens,
    output_tokens = key_stats.output_tokens + EXCLUDED.output_tokens,
    cache_read_tokens = key_stats.cache_read_tokens + EXCLUDED.cache_read_tokens,
    cache_write_tokens = key_stats.cache_write_tokens + EXCLUDED.cache_write_tokens,
    list_cost_usd = key_stats.list_cost_usd + EXCLUDED.list_cost_usd,
    cooldown_count = key_stats.cooldown_count + EXCLUDED.cooldown_count,
    last_used_at = GREATEST(key_stats.last_used_at, EXCLUDED.last_used_at),
    at_ms = EXCLUDED.at_ms, updated_at = now();

-- 写：此刻的值覆盖写（契约第 5 节）
INSERT INTO key_stats (channel_id, ramp_pct, effective_tpm, last_min_tokens, last_min_requests,
    last_min_rate_limited, last_min_errors, cooldown_until, at_ms, updated_at)
VALUES (-1, 100, 1000, 10, 1, 0, 0, NULL, 4, now())
ON CONFLICT (channel_id) DO UPDATE SET
    ramp_pct = EXCLUDED.ramp_pct, effective_tpm = EXCLUDED.effective_tpm,
    last_min_tokens = EXCLUDED.last_min_tokens, last_min_requests = EXCLUDED.last_min_requests,
    last_min_rate_limited = EXCLUDED.last_min_rate_limited, last_min_errors = EXCLUDED.last_min_errors,
    cooldown_until = EXCLUDED.cooldown_until, at_ms = EXCLUDED.at_ms, updated_at = now();

SELECT state AS write_state_expect_active, requests AS write_requests_expect_2, ramp_pct AS write_ramp_expect_100,
       effective_tpm AS write_effective_tpm_expect_1000, last_min_requests AS write_last_min_requests_expect_1,
       at_ms AS write_at_ms_expect_4
  FROM key_stats WHERE channel_id = -1;

ROLLBACK;

SELECT count(*) AS leftover_rows_expect_0 FROM key_stats WHERE channel_id = -1;
