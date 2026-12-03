package rediscluster

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

// buildUniversalOptions constructs redis.UniversalOptions from environment
// variables, including Sentinel ACL credentials when Sentinel mode is used.
func buildUniversalOptions(addrs []string) *redis.UniversalOptions {
	poolSize := common.GetEnvOrDefault("REDIS_POOL_SIZE", 128)
	minIdle := common.GetEnvOrDefault("REDIS_MIN_IDLE_CONNS", 32)
	return &redis.UniversalOptions{
		Addrs:            addrs,
		Username:         strings.TrimSpace(os.Getenv("REDIS_CLUSTER_USERNAME")),
		Password:         os.Getenv("REDIS_CLUSTER_PASSWORD"),
		MasterName:       strings.TrimSpace(os.Getenv("REDIS_SENTINEL_MASTER")),
		SentinelUsername: strings.TrimSpace(os.Getenv("REDIS_SENTINEL_USERNAME")),
		SentinelPassword: os.Getenv("REDIS_SENTINEL_PASSWORD"),
		PoolSize:         poolSize,
		MinIdleConns:     minIdle,
		ReadTimeout:      time.Second,
		WriteTimeout:     time.Second,
		DialTimeout:      3 * time.Second,
	}
}

// NewClient builds a redis.UniversalClient (Cluster when len(addrs) > 1,
// standalone when len(addrs) == 1) with production-tuned pool and timeouts.
func NewClient(addrs []string) (redis.UniversalClient, error) {
	if len(addrs) == 0 {
		return nil, nil
	}
	client := redis.NewUniversalClient(buildUniversalOptions(addrs))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping redis cluster (%v): %w", addrs, err)
	}
	return client, nil
}
