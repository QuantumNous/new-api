package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInitChannelCacheKeepsPreviousSnapshotOnScanError(t *testing.T) {
	setupChannelStatusTest(t)
	common.MemoryCacheEnabled = true

	channel := Channel{
		Name:   "stable-cache",
		Key:    "key",
		Status: common.ChannelStatusEnabled,
		Models: "test-model",
		Group:  "default",
	}
	require.NoError(t, channel.Insert())
	InitChannelCache()

	// A valid JSON value with the wrong field type makes the scan fail without
	// relying on a database-specific invalid-JSON error.
	require.NoError(t, DB.Exec(fmt.Sprintf(
		"INSERT INTO channels (id, type, %s, status, name, models, %s, channel_info, settings) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		commonKeyCol, commonGroupCol,
	), 999, 1, "broken-key", common.ChannelStatusEnabled, "broken-channel", "broken-model", "default", `{"is_multi_key":"invalid"}`, "").Error)

	InitChannelCache()

	cached, err := CacheGetChannel(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, channel.Id, cached.Id)

	_, err = CacheGetChannel(999)
	assert.Error(t, err)

	got, err := GetRandomSatisfiedChannel("default", "test-model", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, channel.Id, got.Id)
}

func TestGetRandomSatisfiedChannelFallsBackToDatabaseOnCacheMiss(t *testing.T) {
	setupChannelStatusTest(t)
	common.MemoryCacheEnabled = true
	channelCacheRefreshInFlight.Store(false)

	channel := Channel{
		Name:   "fallback-cache",
		Key:    "key",
		Status: common.ChannelStatusEnabled,
		Models: "test-model",
		Group:  "default",
	}
	require.NoError(t, channel.Insert())

	channelSyncLock.Lock()
	group2model2channels = nil
	channelsIDM = nil
	channelSyncLock.Unlock()

	got, err := GetRandomSatisfiedChannel("default", "test-model", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, channel.Id, got.Id)

	require.Eventually(t, func() bool {
		channelSyncLock.RLock()
		defer channelSyncLock.RUnlock()
		return isChannelIDInList(group2model2channels["default"]["test-model"], channel.Id)
	}, time.Second, 20*time.Millisecond)
}

func TestGetRandomSatisfiedChannelFallbackRejectsDisabledChannel(t *testing.T) {
	setupChannelStatusTest(t)
	common.MemoryCacheEnabled = true
	channelCacheRefreshInFlight.Store(false)

	highPriority := int64(10)
	disabled := Channel{
		Name:     "fallback-disabled",
		Key:      "key",
		Status:   common.ChannelStatusEnabled,
		Models:   "test-model",
		Group:    "default",
		Priority: &highPriority,
	}
	require.NoError(t, disabled.Insert())

	enabled := Channel{
		Name:   "fallback-enabled",
		Key:    "key",
		Status: common.ChannelStatusEnabled,
		Models: "test-model",
		Group:  "default",
	}
	require.NoError(t, enabled.Insert())

	// UpdateChannelStatus writes the channel status before the deferred ability
	// update, so the disabled high-priority channel can keep an enabled ability.
	// Priority selection must skip it and still reach the enabled channel.
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", disabled.Id).
		Update("status", common.ChannelStatusAutoDisabled).Error)

	channelSyncLock.Lock()
	group2model2channels = nil
	channelsIDM = nil
	channelSyncLock.Unlock()

	got, err := GetRandomSatisfiedChannel("default", "test-model", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, enabled.Id, got.Id)

	// The database fallback refreshes the cache asynchronously. Wait for that
	// worker before the next test replaces the shared cache and fixtures.
	t.Cleanup(func() {
		require.Eventually(t, func() bool {
			return !channelCacheRefreshInFlight.Load()
		}, 5*time.Second, 10*time.Millisecond)
	})
}

func TestCacheGetChannelInfoFallsBackToDatabase(t *testing.T) {
	setupChannelStatusTest(t)
	common.MemoryCacheEnabled = true

	channel := Channel{
		Name:   "uncached-polling",
		Key:    "key-a\nkey-b",
		Status: common.ChannelStatusEnabled,
		Models: "test-model",
		Group:  "default",
		ChannelInfo: ChannelInfo{
			IsMultiKey:           true,
			MultiKeySize:         2,
			MultiKeyMode:         constant.MultiKeyModePolling,
			MultiKeyPollingIndex: 0,
		},
	}
	require.NoError(t, channel.Insert())

	channelSyncLock.Lock()
	channelsIDM = nil
	channelSyncLock.Unlock()

	// GetChannel's database fallback returns channels that a stale cache does
	// not contain yet; polling key selection must still resolve them.
	key, index, err := channel.GetNextEnabledKey()
	require.Nil(t, err)
	assert.Equal(t, "key-a", key)
	assert.Equal(t, 0, index)
}

func TestGetNextEnabledKeyRotatesAcrossDatabaseFallbackCalls(t *testing.T) {
	setupChannelStatusTest(t)
	common.MemoryCacheEnabled = true

	channel := Channel{
		Name:   "uncached-polling-rotation",
		Key:    "key-a\nkey-b",
		Status: common.ChannelStatusEnabled,
		Models: "test-model",
		Group:  "default",
		ChannelInfo: ChannelInfo{
			IsMultiKey:           true,
			MultiKeySize:         2,
			MultiKeyMode:         constant.MultiKeyModePolling,
			MultiKeyPollingIndex: 0,
		},
	}
	require.NoError(t, channel.Insert())

	channelSyncLock.Lock()
	channelsIDM = nil
	channelSyncLock.Unlock()

	firstKey, firstIndex, err := channel.GetNextEnabledKey()
	require.Nil(t, err)
	assert.Equal(t, "key-a", firstKey)
	assert.Equal(t, 0, firstIndex)

	// The next request falls back to the database again; the persisted cursor
	// must make it pick the following key instead of repeating key-a.
	reloaded, loadErr := GetChannelById(channel.Id, true)
	require.NoError(t, loadErr)
	secondKey, secondIndex, err := reloaded.GetNextEnabledKey()
	require.Nil(t, err)
	assert.Equal(t, "key-b", secondKey)
	assert.Equal(t, 1, secondIndex)
}

func TestCacheUpdateChannelStatusRestoresEnabledChannel(t *testing.T) {
	setupChannelStatusTest(t)
	common.MemoryCacheEnabled = true

	channel := Channel{
		Name:   "enable-cache",
		Key:    "key",
		Status: common.ChannelStatusAutoDisabled,
		Models: "test-model",
		Group:  "default",
	}
	require.NoError(t, channel.Insert())
	InitChannelCache()

	got, err := GetRandomSatisfiedChannel("default", "test-model", 0, nil)
	require.NoError(t, err)
	require.Nil(t, got)

	CacheUpdateChannelStatus(channel.Id, common.ChannelStatusEnabled)

	got, err = GetRandomSatisfiedChannel("default", "test-model", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, channel.Id, got.Id)
}
