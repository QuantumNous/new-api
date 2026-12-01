-- 02：建 key_stats 表（网关写、New API 只读）。
-- 在哪跑：隔离区 PolarDB PG 16，连 vendor_newapi 库。
-- 谁跑：执行人，以 vendor_newapi 身份登录（表 owner 必须是 vendor_newapi，03 里的授权才由它发出）。
-- 时机：01 之后任意时刻；可以早于 New API 首次启动（与 New API 自己的表不冲突）。
-- 表结构原样取自网关仓库 tipsy-llm-gateway 分支 origin/feat/vendor-pool-base
--   文件 internal/pool/key_stats.sql，提交 b4aee24（2026-12-01），文件 sha256 前 12 位 2f1d7bf5e4b6。
--   网关侧改表结构时以那边为准，这里同步更新。

\connect vendor_newapi

-- key_stats：网关写、New API 只读（号商页面按 channels.owner_id 联表只看自己的）。
-- 建在隔离区 PG 里 New API 的同一个库；网关账号对本表 SELECT/INSERT/UPDATE，对 channels 只 SELECT。
-- 口径：token 四列与 internal/ledger Attempt 同名字段一致；累计值是绝对值，每 30 秒覆盖写。
CREATE TABLE IF NOT EXISTS key_stats (
    channel_id         BIGINT PRIMARY KEY,               -- = channels.id
    state              VARCHAR(16)  NOT NULL DEFAULT 'pending', -- pending/active/cooling/dead/retired
    state_reason       VARCHAR(64)  NOT NULL DEFAULT '',  -- 只放分类（rate_limited/auth_failed/billing/unsupported_type…），不放上游原文
    state_since        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    active_at          TIMESTAMPTZ,                       -- 第一次进 active
    ended_at           TIMESTAMPTZ,                       -- 进 dead 或 retired
    cooldown_until     TIMESTAMPTZ,
    cooldown_count     BIGINT       NOT NULL DEFAULT 0,
    ramp_pct           INT          NOT NULL DEFAULT 0,   -- 当前台阶比例 0–100
    last_min_tokens    BIGINT       NOT NULL DEFAULT 0,
    requests           BIGINT       NOT NULL DEFAULT 0,
    rate_limited       BIGINT       NOT NULL DEFAULT 0,
    input_tokens       BIGINT       NOT NULL DEFAULT 0,
    output_tokens      BIGINT       NOT NULL DEFAULT 0,
    cache_read_tokens  BIGINT       NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT       NOT NULL DEFAULT 0,
    list_cost_usd      NUMERIC(18,6) NOT NULL DEFAULT 0,
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT now()
);

ALTER TABLE key_stats OWNER TO vendor_newapi;
