-- 02c：建 pool_request_logs（号池请求日志：网关每次在号池候选上真正发了请求就写一行；New API 只读，
--   号商 /api/supplier/logs、管理员 /api/pool/logs 读它）。不进 New API 的 logs 表（那张表跟计费、用户额度绑定）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（owner 是 newapi_app，New API 代码不建、不迁移这张表）。从 psql Pod 执行（RUNBOOK A4）。
-- 时机：02b 之后、03 之前。03 的默认权限（ALTER DEFAULT PRIVILEGES，12-02 晚版）已覆盖 newapi_app 新建的表和序列，
--   所以已经跑过 12-02 晚版 03 的库，跑完本文件 gateway_pool 自动有这张表的 SELECT/INSERT/UPDATE/DELETE 和
--   pool_request_logs_id_seq 的 USAGE/SELECT/UPDATE，03 不改、不用重跑（重跑也无害）。跑完用 90 核对。
-- 先发 New API 再跑本文件也安全：New API 读之前看表在不在，不在时日志列表空、统计全 0。
-- 可重复执行：表和索引都是 IF NOT EXISTS；已建好的表由下面的 ADD COLUMN IF NOT EXISTS 补上 log_id（12-03 晚，审查发现重试会重复写）。
--   建表语句含 12-07 的 kind、error_source、error_message、upstream_request_id 四列（新库）；12-07 之前建好的表跑 02e 补列。
-- 来源：docs/vendor-pool-pg-contract.md 第 5.2 节 pool_request_logs 的 DDL 原文（12-03，见契约「变更记录」第 12 条；
--   12-07 加列，第 20 条）。契约改了以契约为准，这里同步更新。
-- 不写的东西（硬约束）：key 值或任何凭据片段、prompt / 回复、调用方身份。上游错误原文 12-07 起写进 error_message，
--   内容审核拦截类除外（契约第 5.4 节）。保留 30 天由网关删。

CREATE TABLE IF NOT EXISTS pool_request_logs (
    id                 bigserial PRIMARY KEY,
    log_id             uuid,                               -- 网关入队时为每行生成，重试沿用同一个；唯一索引 + ON CONFLICT DO NOTHING 防重试重复写
    created_at         timestamptz  NOT NULL,              -- 这次尝试开始的时间
    request_id         varchar(64)  NOT NULL DEFAULT '',   -- 网关请求 ID（同一请求的多次尝试相同）
    attempt            integer      NOT NULL DEFAULT 1,    -- 本请求里第几次尝试（从 1 起）
    channel_id         bigint       NOT NULL,              -- = channels.id（key 编号，不是 key 值）
    supplier_id        bigint       NOT NULL,              -- 写入时这把 key 的 channels.supplier_id（网关快照里的）
    quota_group_id     bigint       NOT NULL DEFAULT 0,    -- 写入时的 channels.quota_group_id，0 = 不在组
    pool               varchar(64)  NOT NULL DEFAULT '',   -- 号池名
    model              varchar(128) NOT NULL DEFAULT '',   -- 我们的模型名（号池候选上的 model）
    upstream_model     varchar(160) NOT NULL DEFAULT '',   -- 发给上游的模型标识（pool_model_map 查出来的）
    stream             boolean      NOT NULL DEFAULT false,
    outcome            varchar(32)  NOT NULL,              -- pool.Outcome：ok / rate_limited / auth_failed / billing / upstream / client_error / banned / model_unavailable / daily_limit / model_legacy ...
    error_type         varchar(48)  NOT NULL DEFAULT '',   -- 网关错误分类（provider.CallError.Type/Reason），只放分类；原文在 error_message（12-07）
    upstream_status    integer      NOT NULL DEFAULT 0,    -- 上游 HTTP 状态码，拿不到为 0
    latency_ms         integer      NOT NULL DEFAULT 0,    -- 这次尝试总耗时
    ttft_ms            integer      NOT NULL DEFAULT 0,    -- 流式首字耗时；非流式 0
    input_tokens       bigint       NOT NULL DEFAULT 0,    -- 未命中缓存的输入
    output_tokens      bigint       NOT NULL DEFAULT 0,
    cache_read_tokens  bigint       NOT NULL DEFAULT 0,
    cache_write_tokens bigint       NOT NULL DEFAULT 0,
    list_cost_usd      double precision NOT NULL DEFAULT 0, -- 与 key_stats.list_cost_usd 同一价表算的官方标价，不是账单
    finish_reason      varchar(32)  NOT NULL DEFAULT '',
    kind                varchar(16)  NOT NULL DEFAULT 'request', -- 12-07：request 真实流量；admit 准入测试
    error_source        varchar(16)  NOT NULL DEFAULT '',        -- 12-07：成功为空；取值见第 5.4 节
    error_message       text         NOT NULL DEFAULT '',        -- 12-07：上游原文或业务层的说明，见第 5.4 节
    upstream_request_id varchar(128) NOT NULL DEFAULT ''         -- 12-07：上游响应头里的请求 ID，拿不到为空
);
CREATE INDEX IF NOT EXISTS idx_prl_supplier_time ON pool_request_logs (supplier_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_prl_channel_time  ON pool_request_logs (channel_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_prl_time          ON pool_request_logs (created_at);
CREATE INDEX IF NOT EXISTS idx_prl_request       ON pool_request_logs (request_id);

-- 12-03 晚补：log_id 去重。已建好、还没有 log_id 的表在这里补列（可空，旧行为 NULL，唯一索引不挡 NULL）。
ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS log_id uuid;
CREATE UNIQUE INDEX IF NOT EXISTS uidx_prl_log_id ON pool_request_logs (log_id);
