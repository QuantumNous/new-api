-- 02d：建 pool_usage_hourly（号池消耗统计的小时汇总表：按 整点 × key × 模型 × 来源 一行；
--   New API 主节点每 5 分钟从 pool_request_logs 重算 source = 0 的行，source = 1 是一次性补录脚本写的、任务永不覆盖；
--   号商 /api/supplier/usage[/export]、管理员 /api/pool/usage[/export] 读它）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（owner 是 newapi_app，New API 代码不建、不迁移这张表）。从 psql Pod 执行（RUNBOOK A4）。
-- 时机：02c 之后（汇总的来源是 pool_request_logs）。03 的默认权限（ALTER DEFAULT PRIVILEGES，12-02 晚版）已覆盖
--   newapi_app 新建的表，所以已经跑过 12-02 晚版 03 的库，跑完本文件 gateway_pool 自动有这张表的读写权限，03 不改、
--   不用重跑（重跑也无害）。跑完用 90 核对。
-- 先发 New API 再跑本文件也安全：汇总任务和接口先看表在不在，不在时任务跳过、列表空、合计 0、导出只有表头；
--   表建好后下一轮任务（≤ 5 分钟）自动开始汇总，首次回补 pool_request_logs 保留期内（30 天）的全部明细。
-- 可重复执行：表和索引都是 IF NOT EXISTS。
-- 不做清理：系统不自动删任何行（保留 5 年，由人工清理）；本文件也不删数据。
-- 来源：docs/vendor-pool-pg-contract.md 第 5.3 节 pool_usage_hourly 的 DDL 原文（12-03，见契约「变更记录」第 14 条）。
--   契约改了以契约为准，这里同步更新。

CREATE TABLE IF NOT EXISTS pool_usage_hourly (
    hour_start         timestamptz  NOT NULL,              -- 整点（UTC 存储；按北京时间合天在查询时做）
    channel_id         bigint       NOT NULL,              -- key = channels.id
    model              varchar(128) NOT NULL DEFAULT '',   -- pool_request_logs.model（我们的模型名）
    source             smallint     NOT NULL DEFAULT 0,    -- 0 = 日志汇总（定时任务写，会被重算覆盖）；1 = 补录（一次性脚本写，任务永不覆盖）
    supplier_id        bigint       NOT NULL,
    quota_group_id     bigint       NOT NULL DEFAULT 0,
    cloud_type         varchar(32)  NOT NULL DEFAULT '',   -- 汇总时从 channels 取（New API 判云类型的现有函数）
    region             varchar(64)  NOT NULL DEFAULT '',   -- 汇总时从 channels.pool_region 取
    requests           bigint       NOT NULL DEFAULT 0,
    success            bigint       NOT NULL DEFAULT 0,    -- outcome = 'ok'
    rate_limited       bigint       NOT NULL DEFAULT 0,    -- outcome = 'rate_limited'
    errors             bigint       NOT NULL DEFAULT 0,    -- 其余 outcome
    input_tokens       bigint       NOT NULL DEFAULT 0,
    output_tokens      bigint       NOT NULL DEFAULT 0,
    cache_read_tokens  bigint       NOT NULL DEFAULT 0,
    cache_write_tokens bigint       NOT NULL DEFAULT 0,
    list_cost_usd      double precision NOT NULL DEFAULT 0, -- = sum(pool_request_logs.list_cost_usd)，官方标价，不在 New API 里重算
    updated_at         timestamptz  NOT NULL DEFAULT now(),
    PRIMARY KEY (hour_start, channel_id, model, source)
);
CREATE INDEX IF NOT EXISTS idx_puh_supplier_hour ON pool_usage_hourly (supplier_id, hour_start);
