-- 02b：建 group_stats（网关写；New API 只读，号商的配额组列表和 /api/supplier/summary 读它）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（owner 是 newapi_app，New API 代码不建、不迁移这张表）。从 psql Pod 执行（RUNBOOK A4）。
-- 时机：02 之后、03 之前（03 给 gateway_pool 授权这张表，表不在 03 会报错）。可重复执行：表已存在时 CREATE 跳过。
-- 来源：docs/vendor-pool-pg-contract.md 第 5 节 group_stats 的 DDL 原文（12-02 配额组，见契约「变更记录」12-02）。
--   契约改了以契约为准，这里同步更新。

CREATE TABLE IF NOT EXISTS group_stats (
    group_id              BIGINT        NOT NULL,                  -- = quota_groups.id
    model                 VARCHAR(255)  NOT NULL DEFAULT '*',      -- 我们的模型名；'*' = 全组（跨模型的日额度、组状态）
    ep                    VARCHAR(16)   NOT NULL DEFAULT 'rt',     -- rt = InvokeModel / 原厂等，mantle = Bedrock Mantle
    state                 VARCHAR(16)   NOT NULL DEFAULT 'active', -- active / cooling / disabled
    state_reason          VARCHAR(64)   NOT NULL DEFAULT '',       -- 只放分类（见下表），不放上游原文
    state_since           TIMESTAMPTZ   NOT NULL DEFAULT now(),
    cooldown_until        TIMESTAMPTZ,                             -- 此刻的值：冷却截止
    cooldown_count        BIGINT        NOT NULL DEFAULT 0,        -- 累计：进冷却的次数
    ramp_pct              INT           NOT NULL DEFAULT 0,        -- 此刻的值：当前台阶比例 0–100
    effective_tpm         BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：此刻实际可用的每分钟 token 上限
    last_min_tokens       BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：上一分钟加权 token
    last_min_requests     BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：上一分钟请求数
    last_min_rate_limited BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：上一分钟被限流（429）的次数
    last_min_errors       BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：上一分钟其它错误的次数
    day_tokens            BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：当日（UTC）加权 token
    day_usd               NUMERIC(18,6) NOT NULL DEFAULT 0,        -- 此刻的值：当日美元（官方标价）
    at_ms                 BIGINT        NOT NULL DEFAULT 0,        -- 最后一次写入的时间（毫秒）
    updated_at            TIMESTAMPTZ   NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, model, ep)
);

-- 累计用量不在 group_stats：New API 对 key_stats 按 channels.quota_group_id 求和。
-- 状态与原因（契约第 5 节，网关写，New API 原样显示）：
--   active    生效        原因为空
--   cooling   冷却        rate_limited / daily_limit
--   disabled  停用        group_disabled（quota_groups.status = 2）/ banned_alert 等
