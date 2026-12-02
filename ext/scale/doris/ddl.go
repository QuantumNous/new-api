package doris

import "fmt"

// LogsTableDDL returns the Apache Doris DUPLICATE KEY DDL for usage logs with
// daily dynamic partitioning, ZSTD compression, inverted indexes, and NGRAM_BF
// indexes for LIKE queries.
func LogsTableDDL(totalDays int, replicationNum int, buckets int, storagePolicy string) string {
	policyProp := ""
	if storagePolicy != "" {
		policyProp = fmt.Sprintf(",\n    \"storage_policy\" = %q", storagePolicy)
	}
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS logs (
    event_time            DATETIME      NOT NULL COMMENT 'FROM_UNIXTIME(created_at)',
    user_id               INT           NOT NULL DEFAULT '0',
    type                  TINYINT       NOT NULL DEFAULT '0',
    created_at            BIGINT        NOT NULL DEFAULT '0',
    request_id            VARCHAR(64)   NOT NULL DEFAULT '',
    upstream_request_id   VARCHAR(128)  NOT NULL DEFAULT '',
    username              VARCHAR(64)   NOT NULL DEFAULT '',
    model_name            VARCHAR(128)  NOT NULL DEFAULT '',
    token_id              INT           NOT NULL DEFAULT '0',
    token_name            VARCHAR(128)  NOT NULL DEFAULT '',
    channel_id            INT           NOT NULL DEFAULT '0',
    `+"`group`"+`               VARCHAR(64)   NOT NULL DEFAULT '',
    node_name             VARCHAR(64)   NOT NULL DEFAULT '',
    quota                 BIGINT        NOT NULL DEFAULT '0',
    prompt_tokens         BIGINT        NOT NULL DEFAULT '0',
    completion_tokens     BIGINT        NOT NULL DEFAULT '0',
    cache_read_tokens     BIGINT        NOT NULL DEFAULT '0',
    cache_creation_tokens BIGINT        NOT NULL DEFAULT '0',
    use_time              INT           NOT NULL DEFAULT '0',
    is_stream             TINYINT       NOT NULL DEFAULT '0',
    ip                    VARCHAR(64)   NOT NULL DEFAULT '',
    content               STRING        NULL,
    other                 STRING        NULL,
    INDEX idx_inv_user_id     (user_id)             USING INVERTED,
    INDEX idx_inv_type        (type)                USING INVERTED,
    INDEX idx_inv_username    (username)            USING INVERTED,
    INDEX idx_ng_username     (username)            USING NGRAM_BF PROPERTIES("gram_size"="2", "bf_size"="256"),
    INDEX idx_inv_model_name  (model_name)          USING INVERTED,
    INDEX idx_ng_model_name   (model_name)          USING NGRAM_BF PROPERTIES("gram_size"="2", "bf_size"="256"),
    INDEX idx_inv_token_id    (token_id)            USING INVERTED,
    INDEX idx_inv_token_name  (token_name)          USING INVERTED,
    INDEX idx_inv_channel_id  (channel_id)          USING INVERTED,
    INDEX idx_inv_group       (`+"`group`"+`)             USING INVERTED,
    INDEX idx_inv_req_id      (request_id)          USING INVERTED,
    INDEX idx_inv_up_req_id   (upstream_request_id) USING INVERTED
)
ENGINE = OLAP
DUPLICATE KEY(event_time, user_id, type, created_at)
PARTITION BY RANGE(event_time) ()
DISTRIBUTED BY HASH(user_id) BUCKETS %d
PROPERTIES (
    "replication_num" = "%d",
    "compression" = "ZSTD",
    "compaction_policy" = "time_series",
    "dynamic_partition.enable" = "true",
    "dynamic_partition.time_unit" = "DAY",
    "dynamic_partition.start" = "-%d",
    "dynamic_partition.end" = "3",
    "dynamic_partition.prefix" = "p",
    "dynamic_partition.buckets" = "%d",
    "enable_single_replica_compaction" = "true"%s
);`, buckets, replicationNum, totalDays, buckets, policyProp)
}

// ColdStoragePolicyDDL creates a hot-to-cold cooldown policy (e.g., 30 days on
// NVMe, then cooldown to S3/OSS object storage for the remaining retention).
func ColdStoragePolicyDDL(policyName string, resourceName string, hotDays int) string {
	return fmt.Sprintf(`CREATE STORAGE POLICY IF NOT EXISTS %s
PROPERTIES (
    "storage_resource" = %q,
    "cooldown_ttl" = "%d"
);`, policyName, resourceName, hotDays*86400)
}

// MVQuotaHourlyDDL returns the async materialized view replacing primary-DB
// quota_data writes for /api/data/* and /api/data/flow* endpoints.
func MVQuotaHourlyDDL(replicationNum int) string {
	return fmt.Sprintf(`CREATE MATERIALIZED VIEW IF NOT EXISTS mv_quota_hourly
BUILD IMMEDIATE REFRESH AUTO ON SCHEDULE EVERY 1 MINUTE
PARTITION BY (event_day)
DISTRIBUTED BY HASH(user_id) BUCKETS 16
PROPERTIES (
    "replication_num" = "%d",
    "partition_sync_limit" = "2",
    "partition_sync_time_unit" = "DAY",
    "grace_period" = "60"
) AS
SELECT
    DATE_TRUNC(event_time, 'DAY')                  AS event_day,
    DATE_TRUNC(event_time, 'HOUR')                 AS hour_time,
    UNIX_TIMESTAMP(DATE_TRUNC(event_time, 'HOUR')) AS created_at,
    user_id,
    username,
    model_name,
    `+"`group`"+`                                        AS use_group,
    token_id,
    channel_id,
    node_name,
    COUNT(*)                                       AS `+"`count`"+`,
    SUM(quota)                                     AS quota,
    SUM(prompt_tokens + completion_tokens)         AS token_used,
    SUM(cache_read_tokens)                         AS cache_read_tokens,
    SUM(cache_creation_tokens)                     AS cache_creation_tokens
FROM logs
WHERE type = 2
GROUP BY 1, 2, 3, 4, 5, 6, 7, 8, 9, 10;`, replicationNum)
}

// QuotaModelHourlyDDL returns the standalone AGGREGATE KEY rollup table with
// 400-day retention so /api/rankings?period=year survives 90-day logs TTL.
func QuotaModelHourlyDDL(rankingDays int, replicationNum int) string {
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS quota_model_hourly (
    hour_time             DATETIME     NOT NULL,
    created_at            BIGINT       NOT NULL,
    model_name            VARCHAR(128) NOT NULL DEFAULT '',
    `+"`count`"+`               BIGINT       SUM DEFAULT '0',
    quota                 BIGINT       SUM DEFAULT '0',
    token_used            BIGINT       SUM DEFAULT '0',
    cache_read_tokens     BIGINT       SUM DEFAULT '0',
    cache_creation_tokens BIGINT       SUM DEFAULT '0'
)
ENGINE = OLAP
AGGREGATE KEY(hour_time, created_at, model_name)
PARTITION BY RANGE(hour_time) ()
DISTRIBUTED BY HASH(model_name) BUCKETS 8
PROPERTIES (
    "replication_num" = "%d",
    "compression" = "ZSTD",
    "dynamic_partition.enable" = "true",
    "dynamic_partition.time_unit" = "DAY",
    "dynamic_partition.start" = "-%d",
    "dynamic_partition.end" = "3",
    "dynamic_partition.prefix" = "p",
    "dynamic_partition.buckets" = "8"
);`, replicationNum, rankingDays)
}

// RoutineLoadLogsDDL returns the Doris Routine Load job ingesting Kafka JSON
// log events into the logs table in 5-second micro-batches.
func RoutineLoadLogsDDL(dbName string, kafkaBrokers string, topic string, groupID string) string {
	return fmt.Sprintf(`CREATE ROUTINE LOAD %s.rl_logs_v1 ON logs
COLUMNS (
    user_id, type, created_at, request_id, upstream_request_id,
    username, model_name, token_id, token_name, channel_id,
    `+"`group`"+`, node_name, quota, prompt_tokens, completion_tokens,
    cache_read_tokens, cache_creation_tokens, use_time, is_stream,
    ip, content, other,
    event_time = FROM_UNIXTIME(created_at)
)
PROPERTIES (
    "format" = "json",
    "desired_concurrent_number" = "16",
    "max_batch_interval" = "5",
    "max_batch_rows" = "200000",
    "max_batch_size" = "104857600",
    "max_error_number" = "1000",
    "strict_mode" = "false"
)
FROM KAFKA (
    "kafka_broker_list" = %q,
    "kafka_topic" = %q,
    "property.group.id" = %q,
    "property.kafka_default_offsets" = "OFFSET_END"
);`, dbName, kafkaBrokers, topic, groupID)
}
