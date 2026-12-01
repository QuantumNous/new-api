-- 02：建 key_stats（网关写；New API 只读，号商的渠道列表和 /api/supplier/summary 联表读它）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（owner 是 newapi_app，New API 代码不建、不迁移这张表）。从 psql Pod 执行（RUNBOOK A4）。
-- 时机：01 之后、03 之前。
-- 来源：PR #2 docs/vendor-pool-pg-contract.md 第 5 节的 DDL 原文（PR #2 提交 3330f3a，2026-12-01）。
--   契约改了以契约为准，这里同步更新。

CREATE TABLE IF NOT EXISTS key_stats (
    channel_id         BIGINT PRIMARY KEY,                       -- = channels.id
    state              VARCHAR(16)  NOT NULL DEFAULT 'pending',  -- pending/active/cooling/dead/retired
    state_reason       VARCHAR(64)  NOT NULL DEFAULT '',         -- 只放分类（rate_limited/auth_failed/billing/unsupported_type…），不放上游原文
    state_since        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    active_at          TIMESTAMPTZ,                              -- 第一次进 active
    ended_at           TIMESTAMPTZ,                              -- 进 dead 或 retired
    cooldown_until     TIMESTAMPTZ,
    cooldown_count     BIGINT       NOT NULL DEFAULT 0,
    ramp_pct           INT          NOT NULL DEFAULT 0,          -- 当前台阶比例 0–100
    last_min_tokens    BIGINT       NOT NULL DEFAULT 0,          -- 上一分钟 token
    requests           BIGINT       NOT NULL DEFAULT 0,
    rate_limited       BIGINT       NOT NULL DEFAULT 0,
    errors_total       BIGINT       NOT NULL DEFAULT 0,          -- 除限流外的其它错误次数
    input_tokens       BIGINT       NOT NULL DEFAULT 0,
    output_tokens      BIGINT       NOT NULL DEFAULT 0,
    cache_read_tokens  BIGINT       NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT       NOT NULL DEFAULT 0,
    list_cost_usd      NUMERIC(18,6) NOT NULL DEFAULT 0,         -- 官方标价，不含折扣
    last_used_at       TIMESTAMPTZ,                              -- 最近一次被使用
    at_ms              BIGINT       NOT NULL DEFAULT 0,          -- 累计值快照时间（毫秒）；旧快照不覆盖新的
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT now()
);
