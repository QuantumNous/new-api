-- 02e：号池上游报错原文透传（2026-12-07）。给网关写的两张表补列，号商面板据此展示上游原文：
--   pool_request_logs 加 kind / error_source / error_message / upstream_request_id（每次尝试的错误来源、原文、上游请求 ID；
--   准入测试也写一行，kind = 'admit'）；key_stats 加 state_detail、last_error_*（最近一次出错）、model_blocks（按模型临时停用）。
-- 在哪跑：隔离区 PolarDB PG 16，库 newapi。
-- 谁跑：以 newapi_app 登录（两张表的 owner；New API 代码不建、不迁移这两张表）。从 psql Pod 执行（RUNBOOK A4）。
-- 时机：02 和 02c 之后；建议先跑本文件、再发网关、最后发 New API（任意顺序都安全：网关每次同步探测列在不在，
--   New API 读之前看列在不在，不在时新字段为空、按 kind 筛选的条件忽略）。网关账号是表级授权，新列自动可读写，03 不用重跑。
--   跑完用 90 核对（新增的两项应一致）。
-- 锁：PG 11 起加带常量默认值的列只改表元数据、不重写表，但要短暂拿排他锁；网关一直在写这两张表，所以先设 lock_timeout，
--   等不到锁就报错退出、不堵网关写入。报错就整段重跑一遍。
-- 可重复执行：全部是 ADD COLUMN IF NOT EXISTS。不加索引（按 kind、error_source 筛选都带 supplier_id / channel_id 和时间范围）。
-- 来源：docs/vendor-pool-pg-contract.md 第 5、5.2 节（12-07，见契约「变更记录」第 20 条）的工单 SQL 原文。
--   契约改了以契约为准，这里同步更新。
-- 原文里不放凭证、prompt、回复、调用方身份；内容审核拦截类不放上游原文（上游会回显用户输入）。

SET lock_timeout = '3s';

BEGIN;
ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS kind                varchar(16)  NOT NULL DEFAULT 'request';
ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS error_source        varchar(16)  NOT NULL DEFAULT '';
ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS error_message       text         NOT NULL DEFAULT '';
ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS upstream_request_id varchar(128) NOT NULL DEFAULT '';
COMMIT;

BEGIN;
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS state_detail          text         NOT NULL DEFAULT '';
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_at         timestamptz;
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_source     varchar(16)  NOT NULL DEFAULT '';
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_status     integer      NOT NULL DEFAULT 0;
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_message    text         NOT NULL DEFAULT '';
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_request_id varchar(128) NOT NULL DEFAULT '';
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS model_blocks          jsonb        NOT NULL DEFAULT '{}'::jsonb;
COMMIT;

RESET lock_timeout;
