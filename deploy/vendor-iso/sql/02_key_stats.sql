-- 02：建 key_stats（网关写；New API 只读，号商的渠道列表和 /api/supplier/summary 联表读它）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（owner 是 newapi_app，New API 代码不建、不迁移这张表）。从 psql Pod 执行（RUNBOOK A4）。
-- 时机：01 之后、03 之前。可重复执行：表已存在时 CREATE 跳过，后面的 ALTER 只补缺的列。
--   建表语句含 12-07 的上游原文七列（state_detail、last_error_*、model_blocks，新库）；12-07 之前建好的表跑 02e 补列。
-- 来源：docs/vendor-pool-pg-contract.md 第 5 节的 DDL 原文（12-01 晚对齐网关版，见契约「变更记录」第 2、5、6 条；
--   12-07 加列，第 17 条）。契约改了以契约为准，这里同步更新。
-- 上游错误原文只放在 state_detail、last_error_message、model_blocks 的 message 里（内容审核拦截类除外，契约第 5.4 节）；
--   state_reason 仍只放分类。不放凭证、prompt、回复、调用方身份。

CREATE TABLE IF NOT EXISTS key_stats (
    channel_id            BIGINT PRIMARY KEY,                       -- = channels.id
    state                 VARCHAR(16)  NOT NULL DEFAULT 'pending',  -- pending/active/cooling/dead/removed
    state_reason          VARCHAR(64)  NOT NULL DEFAULT '',         -- 只放分类（见下表）；上游原文在 state_detail（12-07）
    state_since           TIMESTAMPTZ  NOT NULL DEFAULT now(),
    active_at             TIMESTAMPTZ,                              -- 第一次进 active
    ended_at              TIMESTAMPTZ,                              -- 进 dead 或 removed
    cooldown_until        TIMESTAMPTZ,                              -- 此刻的值：冷却截止
    cooldown_count        BIGINT       NOT NULL DEFAULT 0,          -- 累计：进冷却的次数
    ramp_pct              INT          NOT NULL DEFAULT 0,          -- 此刻的值：当前台阶比例 0–100
    effective_tpm         BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：此刻实际可用的每分钟 token 上限（台阶与限流后自动调低叠加后）
    last_min_tokens       BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：上一分钟 token
    last_min_requests     BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：上一分钟请求数
    last_min_rate_limited BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：上一分钟被限流（429）的次数
    last_min_errors       BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：上一分钟其它错误的次数
    requests              BIGINT       NOT NULL DEFAULT 0,          -- 累计
    rate_limited          BIGINT       NOT NULL DEFAULT 0,          -- 累计
    errors_total          BIGINT       NOT NULL DEFAULT 0,          -- 累计：除限流外的其它错误次数
    input_tokens          BIGINT       NOT NULL DEFAULT 0,          -- 累计
    output_tokens         BIGINT       NOT NULL DEFAULT 0,          -- 累计
    cache_read_tokens     BIGINT       NOT NULL DEFAULT 0,          -- 累计
    cache_write_tokens    BIGINT       NOT NULL DEFAULT 0,          -- 累计
    list_cost_usd         NUMERIC(18,6) NOT NULL DEFAULT 0,         -- 累计：官方标价，不含折扣
    last_used_at          TIMESTAMPTZ,                              -- 最近一次被使用
    at_ms                 BIGINT       NOT NULL DEFAULT 0,          -- 最后一次写入的时间（毫秒）；不用来挡旧快照
    updated_at            TIMESTAMPTZ  NOT NULL DEFAULT now(),
    state_detail          TEXT         NOT NULL DEFAULT '',         -- 12-07：触发当前状态（冷却、判死）的那次失败的 error_message；回到生效时清空
    last_error_at         TIMESTAMPTZ,                              -- 12-07：最近一次失败的时间
    last_error_source     VARCHAR(16)  NOT NULL DEFAULT '',         -- 12-07：同 pool_request_logs.error_source（第 5.4 节）
    last_error_status     INT          NOT NULL DEFAULT 0,          -- 12-07：上游 HTTP 状态码，拿不到为 0
    last_error_message    TEXT         NOT NULL DEFAULT '',         -- 12-07：同 pool_request_logs.error_message（第 5.4 节）
    last_error_request_id VARCHAR(128) NOT NULL DEFAULT '',         -- 12-07：同 pool_request_logs.upstream_request_id
    model_blocks          JSONB        NOT NULL DEFAULT '{}'::jsonb -- 12-07：按模型临时停用，键是我们的模型名，格式见第 5.4 节
);

-- 12-01 之前按旧 DDL 建过表的库：补对齐网关加的四列（契约「变更记录」第 2 条）。表级授权自动覆盖新列。
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS effective_tpm         BIGINT NOT NULL DEFAULT 0;
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_min_requests     BIGINT NOT NULL DEFAULT 0;
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_min_rate_limited BIGINT NOT NULL DEFAULT 0;
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_min_errors       BIGINT NOT NULL DEFAULT 0;

-- 状态与原因（契约第 5 节，网关写，New API 照此显示；表外的原因原样透传给号商）：
--   pending  待验证                     原因为空
--   active   生效                       原因为空
--   cooling  冷却                       rate_limited / daily_limit / upstream_errors
--   dead     已死亡                     banned / unauthorized / billing / model_unavailable / admission_failed / cooling_exhausted / unsupported_type
--   removed  已下线                     removed
