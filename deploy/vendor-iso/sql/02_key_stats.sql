-- 02：建 key_stats（网关建、网关读写；New API 只读，号商的 /api/vendor/key_stats、/api/vendor/summary 联表读它）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 gateway_ro 登录（表 owner 是网关账号）。从隔离区集群里的一次性 psql Pod 执行（RUNBOOK A4）。
-- 时机：01 之后（要先有 schema public 的 CREATE）。
--
-- 表结构是网关仓库的副本，不是这里定义的：
--   tipsy-llm-gateway 分支 origin/feat/vendor-pool-base，文件 internal/pool/key_stats.sql，
--   提交 b4aee24（2026-12-01），文件 sha256 前 12 位 2f1d7bf5e4b6。
--   New API 侧（PR #2 aeb8bf1 model/channel_vendor.go）读的列与下面一致。
-- 以 PR #2 的 docs/vendor-pool-pg-contract.md 为准；该文件还没出现（2026-12-01 查 aeb8bf1）。
-- TODO：契约文件出现后，若列或建表方式（网关启动时自建 / 这里手工建）不同，以契约为准改本文件，再执行。

CREATE TABLE IF NOT EXISTS key_stats (
    channel_id         BIGINT PRIMARY KEY,               -- = channels.id
    state              VARCHAR(16)  NOT NULL DEFAULT 'pending', -- pending/active/cooling/dead/retired
    state_reason       VARCHAR(64)  NOT NULL DEFAULT '',  -- 只放分类，不放上游原文
    state_since        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    active_at          TIMESTAMPTZ,
    ended_at           TIMESTAMPTZ,
    cooldown_until     TIMESTAMPTZ,
    cooldown_count     BIGINT       NOT NULL DEFAULT 0,
    ramp_pct           INT          NOT NULL DEFAULT 0,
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

-- New API 只读。
GRANT SELECT ON TABLE key_stats TO newapi_app;
