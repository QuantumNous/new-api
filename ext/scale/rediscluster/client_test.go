package rediscluster

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildUniversalOptionsIncludesSentinelCredentials(t *testing.T) {
	t.Setenv("REDIS_CLUSTER_USERNAME", " cluster-user ")
	t.Setenv("REDIS_CLUSTER_PASSWORD", " cluster-pass ")
	t.Setenv("REDIS_SENTINEL_MASTER", " mymaster ")
	t.Setenv("REDIS_SENTINEL_USERNAME", " sentinel-user ")
	t.Setenv("REDIS_SENTINEL_PASSWORD", " sentinel-pass ")
	t.Setenv("REDIS_POOL_SIZE", "64")
	t.Setenv("REDIS_MIN_IDLE_CONNS", "16")

	addrs := []string{"sentinel-1:26379", "sentinel-2:26379"}
	opts := buildUniversalOptions(addrs)
	require.NotNil(t, opts)

	assert.Equal(t, addrs, opts.Addrs)
	assert.Equal(t, "cluster-user", opts.Username)
	assert.Equal(t, " cluster-pass ", opts.Password)
	assert.Equal(t, "mymaster", opts.MasterName)
	assert.Equal(t, "sentinel-user", opts.SentinelUsername)
	assert.Equal(t, " sentinel-pass ", opts.SentinelPassword)
	assert.Equal(t, 64, opts.PoolSize)
	assert.Equal(t, 16, opts.MinIdleConns)
	assert.Equal(t, time.Second, opts.ReadTimeout)
	assert.Equal(t, time.Second, opts.WriteTimeout)
	assert.Equal(t, 3*time.Second, opts.DialTimeout)
}

func TestNewClientEmptyAddrsReturnsNil(t *testing.T) {
	client, err := NewClient(nil)
	require.NoError(t, err)
	assert.Nil(t, client)
}
