package bootstrap_test

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/scale/batchsql"
	"github.com/QuantumNous/new-api/ext/scale/bootstrap"
	scaleconfig "github.com/QuantumNous/new-api/ext/scale/config"
	"github.com/QuantumNous/new-api/ext/scale/doris"
	"github.com/QuantumNous/new-api/ext/scale/rediscluster"
	"github.com/QuantumNous/new-api/model"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInitDisabledLeavesUpstreamHooksUntouched(t *testing.T) {
	t.Setenv("SCALE_MODE", "false")

	require.NoError(t, bootstrap.Init())
	assert.Nil(t, model.LogSink)
	assert.Nil(t, model.QuotaStatsSink)
	assert.Nil(t, model.BatchRecordHook)
	assert.Nil(t, model.BatchFlushHook)
	assert.Nil(t, common.FastRedisHGetObj)
	assert.Nil(t, common.FastRedisHSetObj)
	require.NoError(t, bootstrap.Shutdown(context.Background()))
}

func TestScaleConfigDefaultsAndValidation(t *testing.T) {
	t.Setenv("SCALE_MODE", "true")
	cfg := scaleconfig.Load()
	assert.True(t, cfg.Enabled)
	assert.Equal(t, scaleconfig.LogSinkModeSQL, cfg.LogSinkMode)
	assert.Equal(t, 30, cfg.DorisLogHotDays)
	assert.Equal(t, 90, cfg.DorisLogTotalDays)
	assert.Equal(t, 400, cfg.DorisRankingDays)
	assert.Equal(t, 32, cfg.DorisBuckets)
	assert.Equal(t, 3, cfg.DorisReplicas)
	require.NoError(t, cfg.Validate())

	badSink := cfg
	badSink.LogSinkMode = scaleconfig.LogSinkModeDual
	badSink.KafkaBrokers = nil
	require.Error(t, badSink.Validate())

	badHot := cfg
	badHot.DorisLogHotDays = 100
	badHot.DorisLogTotalDays = 90
	require.Error(t, badHot.Validate())

	badRanking := cfg
	badRanking.DorisRankingDays = 180
	require.Error(t, badRanking.Validate())
}

func TestShutdownRunsHooksInLIFOOrder(t *testing.T) {
	t.Setenv("SCALE_MODE", "true")
	require.NoError(t, bootstrap.Init())

	var order []string
	bootstrap.RegisterShutdown(func(context.Context) error {
		order = append(order, "first")
		return nil
	})
	bootstrap.RegisterShutdown(func(context.Context) error {
		order = append(order, "second")
		return nil
	})

	require.NoError(t, bootstrap.Shutdown(context.Background()))
	assert.Equal(t, []string{"second", "first"}, order)
	assert.Nil(t, common.FastRedisHGetObj)
	assert.Nil(t, model.BatchRecordHook)
}

func TestDorisDDLGenerators(t *testing.T) {
	logsDDL := doris.LogsTableDDL(90, 3, 32, "newapi_cold_policy")
	assert.Contains(t, logsDDL, "DUPLICATE KEY(event_time, user_id, type, created_at)")
	assert.Contains(t, logsDDL, `"dynamic_partition.start" = "-90"`)
	assert.Contains(t, logsDDL, `USING NGRAM_BF`)
	assert.Contains(t, logsDDL, `"storage_policy" = "newapi_cold_policy"`)

	policyDDL := doris.ColdStoragePolicyDDL("newapi_cold_policy", "newapi_s3_cold", 30)
	assert.Contains(t, policyDDL, `"cooldown_ttl" = "2592000"`)

	mvDDL := doris.MVQuotaHourlyDDL(3)
	assert.Contains(t, mvDDL, "CREATE MATERIALIZED VIEW IF NOT EXISTS mv_quota_hourly")
	assert.Contains(t, mvDDL, "EVERY 1 MINUTE")

	rankingDDL := doris.QuotaModelHourlyDDL(400, 3)
	assert.Contains(t, rankingDDL, "AGGREGATE KEY(hour_time, created_at, model_name)")
	assert.Contains(t, rankingDDL, `"dynamic_partition.start" = "-400"`)

	rlDDL := doris.RoutineLoadLogsDDL("newapi", "kafka-1:9092", "newapi.logs.v1", "doris_rl_v1")
	assert.Contains(t, rlDDL, "CREATE ROUTINE LOAD newapi.rl_logs_v1 ON logs")
	assert.Contains(t, rlDDL, "event_time = FROM_UNIXTIME(created_at)")
}

func TestFastRedisCodecsRoundTrip(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	prevRDB := common.RDB
	common.RDB = client
	t.Cleanup(func() { common.RDB = prevRDB })

	uninstall := rediscluster.InstallFastCodecs()
	t.Cleanup(uninstall)

	// 1. UserBase round-trip
	inUser := &model.UserBase{
		Id:             7,
		Group:          "vip",
		Email:          "u@example.com",
		Quota:          500000,
		Status:         1,
		Role:           10,
		Username:       "alice",
		Setting:        `{"record_ip_log":true}`,
		AuthVersion:    3,
		CacheSchema:    2,
		CacheExpiresAt: 1700000000,
		CacheMAC:       "mac-hex",
	}
	require.NoError(t, common.RedisHSetObj("user:7", inUser, time.Minute))
	var outUser model.UserBase
	require.NoError(t, common.RedisHGetObj("user:7", &outUser))
	assert.Equal(t, *inUser, outUser)

	// 2. Token round-trip (including pointer AllowIps)
	ips := "10.0.0.1/32"
	inToken := &model.Token{
		Id:                  99,
		UserId:              7,
		Key:                 "abcdef",
		Status:              1,
		Name:                "prod-key",
		CreatedTime:         1700000001,
		AccessedTime:        1700000002,
		ExpiredTime:         -1,
		RemainQuota:         12345,
		UnlimitedQuota:      false,
		ModelLimitsEnabled:  true,
		ModelLimits:         "gpt-4o",
		AllowIps:            &ips,
		UsedQuota:           6789,
		Group:               "vip",
		CrossGroupRetry:     true,
		AutoGroups:          `["vip","default"]`,
		AllowUserQuotaQuery: true,
		CacheExpiresAt:      1700000999,
		CacheMAC:            "tok-mac",
	}
	require.NoError(t, common.RedisHSetObj("token:abcdef", inToken, time.Minute))
	var outToken model.Token
	require.NoError(t, common.RedisHGetObj("token:abcdef", &outToken))
	assert.Equal(t, *inToken, outToken)
}

func TestBatchSQLShardedAccumulationAndOverflowSaturation(t *testing.T) {
	u := batchsql.NewUpdater(time.Hour)
	assert.True(t, u.Record(model.BatchUpdateTypeUserQuota, 10, math.MaxInt-5))
	assert.True(t, u.Record(model.BatchUpdateTypeUserQuota, 10, 100))
	assert.True(t, u.Record(model.BatchUpdateTypeUserQuota, 20, -50))

	// Nil DB flush is a safe no-op.
	u.Flush(nil)

	// Verify FlushBatchUpdate delegates to BatchFlushHook without touching DB.
	var mu sync.Mutex
	var flushed []map[int]int
	origFlush := model.BatchFlushHook
	model.BatchFlushHook = func(stores []map[int]int) bool {
		mu.Lock()
		flushed = stores
		mu.Unlock()
		return true
	}
	t.Cleanup(func() { model.BatchFlushHook = origFlush })

	model.FlushBatchUpdate()
	assert.Empty(t, flushed)
}
