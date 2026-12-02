package bootstrap

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/scale/batchsql"
	scaleconfig "github.com/QuantumNous/new-api/ext/scale/config"
	"github.com/QuantumNous/new-api/ext/scale/rediscluster"
	"github.com/QuantumNous/new-api/ext/scale/replica"
	"github.com/QuantumNous/new-api/model"
)

var (
	mu            sync.Mutex
	activeConfig  scaleconfig.Config
	initialized   bool
	shutdownHooks []func(context.Context) error
)

// Init wires optional high-scale extensions (Redis Cluster + reflection-free
// hash codecs, 64-shard batched SQL updater, PostgreSQL/MySQL read replicas)
// when SCALE_MODE=true. When SCALE_MODE is false (default), Init is a strict
// no-op so upstream main behavior remains 100% intact.
func Init() error {
	mu.Lock()
	defer mu.Unlock()

	cfg := scaleconfig.Load()
	if !cfg.Enabled {
		activeConfig = cfg
		initialized = false
		return nil
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	// 1. Optional Redis Cluster upgrade.
	if len(cfg.RedisClusterAddrs) > 0 {
		client, err := rediscluster.NewClient(cfg.RedisClusterAddrs)
		if err != nil {
			return err
		}
		if client != nil {
			if prev := common.RDB; prev != nil {
				_ = prev.Close()
			}
			common.RDB = client
			common.RedisEnabled = true
			shutdownHooks = append(shutdownHooks, func(context.Context) error {
				return client.Close()
			})
		}
	}

	// 2. Reflection-free Redis hash codecs for UserBase and Token.
	uninstallCodecs := rediscluster.InstallFastCodecs()
	shutdownHooks = append(shutdownHooks, func(context.Context) error {
		uninstallCodecs()
		return nil
	})

	// 3. 64-shard multi-row batch SQL updater (replaces serial per-ID loop).
	flushInterval := time.Duration(common.GetEnvOrDefault("SCALE_BATCH_INTERVAL_SECONDS", 2)) * time.Second
	updater := batchsql.NewUpdater(flushInterval)
	prevRecordHook := model.BatchRecordHook
	prevFlushHook := model.BatchFlushHook
	model.BatchRecordHook = updater.Record
	model.BatchFlushHook = func(stores []map[int]int) bool {
		return updater.FlushStores(model.DB, stores)
	}
	updater.Start()
	shutdownHooks = append(shutdownHooks, func(ctx context.Context) error {
		model.BatchRecordHook = prevRecordHook
		model.BatchFlushHook = prevFlushHook
		return updater.Shutdown(ctx)
	})

	// 4. Optional Read Replica pool.
	if len(cfg.SQLReadReplicaDSNs) > 0 {
		closeReplica, err := replica.Init(cfg.SQLReadReplicaDSNs)
		if err != nil {
			return err
		}
		if closeReplica != nil {
			shutdownHooks = append(shutdownHooks, closeReplica)
		}
	}

	activeConfig = cfg
	initialized = true
	common.SysLog(common.LogText(
		"scale extension enabled: log_sink_mode=%s doris_retention=%dd/%dd ranking_retention=%dd redis_cluster=%v read_replicas=%d",
		cfg.LogSinkMode, cfg.DorisLogHotDays, cfg.DorisLogTotalDays, cfg.DorisRankingDays,
		len(cfg.RedisClusterAddrs) > 0, len(cfg.SQLReadReplicaDSNs),
	))
	return nil
}

// RegisterShutdown registers a cleanup callback executed in LIFO order during
// graceful server shutdown.
func RegisterShutdown(fn func(context.Context) error) {
	if fn == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	shutdownHooks = append(shutdownHooks, fn)
}

// Shutdown drains and closes all initialized scale extension resources.
func Shutdown(ctx context.Context) error {
	mu.Lock()
	if !initialized && len(shutdownHooks) == 0 {
		mu.Unlock()
		return nil
	}
	hooks := shutdownHooks
	shutdownHooks = nil
	initialized = false
	mu.Unlock()

	var errs []error
	for i := len(hooks) - 1; i >= 0; i-- {
		if err := hooks[i](ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
