package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestShouldInitStandaloneRedis(t *testing.T) {
	t.Run("scale disabled initializes standalone", func(t *testing.T) {
		t.Setenv("SCALE_MODE", "false")
		t.Setenv("REDIS_CLUSTER_ADDRS", "127.0.0.1:6379")
		assert.True(t, shouldInitStandaloneRedis())
	})

	t.Run("scale enabled without cluster addrs initializes standalone", func(t *testing.T) {
		t.Setenv("SCALE_MODE", "true")
		t.Setenv("REDIS_CLUSTER_ADDRS", "")
		assert.True(t, shouldInitStandaloneRedis())
	})

	t.Run("scale enabled with cluster addrs skips standalone", func(t *testing.T) {
		t.Setenv("SCALE_MODE", "true")
		t.Setenv("REDIS_CLUSTER_ADDRS", "10.0.0.1:6379,10.0.0.2:6379")
		assert.False(t, shouldInitStandaloneRedis())
	})
}

func TestShutdownDuration(t *testing.T) {
	t.Setenv("SHUTDOWN_DRAIN_TIMEOUT_SECONDS", "45")
	assert.Equal(t, 45*time.Second, shutdownDuration("SHUTDOWN_DRAIN_TIMEOUT_SECONDS", 30))

	t.Setenv("SHUTDOWN_DRAIN_TIMEOUT_SECONDS", "0")
	assert.Equal(t, 30*time.Second, shutdownDuration("SHUTDOWN_DRAIN_TIMEOUT_SECONDS", 30))

	t.Setenv("SHUTDOWN_DRAIN_TIMEOUT_SECONDS", "-5")
	assert.Equal(t, 30*time.Second, shutdownDuration("SHUTDOWN_DRAIN_TIMEOUT_SECONDS", 30))
}

func TestHealthAndReadinessEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oldDB := model.DB
	oldRDB := common.RDB
	oldRedisEnabled := common.RedisEnabled
	t.Cleanup(func() {
		model.DB = oldDB
		common.RDB = oldRDB
		common.RedisEnabled = oldRedisEnabled
	})

	var shuttingDown atomic.Bool
	engine := gin.New()
	registerHealthRoutes(engine, &shuttingDown)

	doGet := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		engine.ServeHTTP(rec, req)
		return rec
	}

	t.Run("healthz returns 200 without dependencies", func(t *testing.T) {
		model.DB = nil
		common.RedisEnabled = false
		common.RDB = nil

		rec := doGet("/healthz")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"status":"ok"}`, rec.Body.String())
	})

	t.Run("readyz returns 503 when db is not initialized", func(t *testing.T) {
		model.DB = nil
		common.RedisEnabled = false
		common.RDB = nil

		rec := doGet("/readyz")
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Contains(t, rec.Body.String(), `"db":"not_initialized"`)
	})

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, dbErr := db.DB(); dbErr == nil {
			require.NoError(t, sqlDB.Close())
		}
	})
	model.DB = db

	t.Run("readyz returns 200 when db is healthy and redis disabled", func(t *testing.T) {
		common.RedisEnabled = false
		common.RDB = nil

		rec := doGet("/readyz")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"status":"ready","checks":{"db":"ok","redis":"disabled"}}`, rec.Body.String())
	})

	t.Run("readyz reflects redis health when enabled", func(t *testing.T) {
		mr := miniredis.RunT(t)
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })

		common.RedisEnabled = true
		common.RDB = client

		rec := doGet("/readyz")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"status":"ready","checks":{"db":"ok","redis":"ok"}}`, rec.Body.String())

		mr.Close()
		recDown := doGet("/readyz")
		assert.Equal(t, http.StatusServiceUnavailable, recDown.Code)
		assert.Contains(t, recDown.Body.String(), `"redis":"unhealthy"`)
	})

	t.Run("readyz returns 503 while shutting down", func(t *testing.T) {
		shuttingDown.Store(true)
		t.Cleanup(func() { shuttingDown.Store(false) })

		rec := doGet("/readyz")
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.JSONEq(t, `{"status":"shutting_down"}`, rec.Body.String())
	})
}
