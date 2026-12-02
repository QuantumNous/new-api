package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const (
	LogSinkModeSQL       = "sql"
	LogSinkModeDual      = "dual"
	LogSinkModeKafkaOnly = "kafka_only"
)

// Config holds all high-scale extension settings for refact_main.
// When Enabled is false (default), all upstream paths run unmodified.
type Config struct {
	Enabled bool

	// Logging & Apache Doris settings.
	LogSinkMode        string
	DorisDSN           string
	DorisLogHotDays    int
	DorisLogTotalDays  int
	DorisRankingDays   int
	DorisBuckets       int
	DorisReplicas      int
	DorisColdResource  string

	// Kafka settings.
	KafkaBrokers     []string
	KafkaLogTopic    string
	KafkaLedgerTopic string

	// Redis Cluster & PostgreSQL Read Replicas.
	RedisClusterAddrs  []string
	SQLReadReplicaDSNs []string
}

// Load reads scale extension configuration from environment variables.
func Load() Config {
	sinkMode := strings.ToLower(strings.TrimSpace(os.Getenv("LOG_SINK_MODE")))
	if sinkMode == "" {
		sinkMode = LogSinkModeSQL
	}
	logTopic := strings.TrimSpace(os.Getenv("KAFKA_LOG_TOPIC"))
	if logTopic == "" {
		logTopic = "newapi.logs.v1"
	}
	ledgerTopic := strings.TrimSpace(os.Getenv("KAFKA_LEDGER_TOPIC"))
	if ledgerTopic == "" {
		ledgerTopic = "newapi.quota_ledger.v1"
	}
	coldResource := strings.TrimSpace(os.Getenv("DORIS_COLD_RESOURCE"))
	if coldResource == "" {
		coldResource = "newapi_s3_cold"
	}
	return Config{
		Enabled:            common.GetEnvOrDefaultBool("SCALE_MODE", false),
		LogSinkMode:        sinkMode,
		DorisDSN:           strings.TrimSpace(os.Getenv("DORIS_DSN")),
		DorisLogHotDays:    common.GetEnvOrDefault("DORIS_LOG_HOT_DAYS", 30),
		DorisLogTotalDays:  common.GetEnvOrDefault("DORIS_LOG_TOTAL_DAYS", 90),
		DorisRankingDays:   common.GetEnvOrDefault("DORIS_RANKING_DAYS", 400),
		DorisBuckets:       common.GetEnvOrDefault("DORIS_LOG_BUCKETS", 32),
		DorisReplicas:      common.GetEnvOrDefault("DORIS_REPLICATION_NUM", 3),
		DorisColdResource:  coldResource,
		KafkaBrokers:       splitCSV(os.Getenv("KAFKA_BROKERS")),
		KafkaLogTopic:      logTopic,
		KafkaLedgerTopic:   ledgerTopic,
		RedisClusterAddrs:  splitCSV(os.Getenv("REDIS_CLUSTER_ADDRS")),
		SQLReadReplicaDSNs: splitCSV(os.Getenv("SQL_READ_REPLICA_DSNS")),
	}
}

// Validate verifies scale configuration invariants when SCALE_MODE=true.
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	switch c.LogSinkMode {
	case LogSinkModeSQL, LogSinkModeDual, LogSinkModeKafkaOnly:
	default:
		return fmt.Errorf("invalid LOG_SINK_MODE %q: must be sql, dual, or kafka_only", c.LogSinkMode)
	}
	if (c.LogSinkMode == LogSinkModeDual || c.LogSinkMode == LogSinkModeKafkaOnly) && len(c.KafkaBrokers) == 0 {
		return errors.New("KAFKA_BROKERS is required when LOG_SINK_MODE is dual or kafka_only")
	}
	if c.DorisLogHotDays <= 0 || c.DorisLogTotalDays <= 0 {
		return errors.New("DORIS_LOG_HOT_DAYS and DORIS_LOG_TOTAL_DAYS must be positive")
	}
	if c.DorisLogHotDays > c.DorisLogTotalDays {
		return fmt.Errorf("DORIS_LOG_HOT_DAYS (%d) cannot exceed DORIS_LOG_TOTAL_DAYS (%d)", c.DorisLogHotDays, c.DorisLogTotalDays)
	}
	if c.DorisRankingDays < 365 {
		return fmt.Errorf("DORIS_RANKING_DAYS (%d) must be at least 365 to support yearly rankings", c.DorisRankingDays)
	}
	if c.DorisBuckets <= 0 || c.DorisReplicas <= 0 {
		return errors.New("DORIS_LOG_BUCKETS and DORIS_REPLICATION_NUM must be positive")
	}
	return nil
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := make([]string, 0)
	for part := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
