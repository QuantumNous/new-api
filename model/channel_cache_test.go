package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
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

	channel := Channel{
		Name:   "fallback-disabled",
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

	// A disable committed between GetChannel's ability read and channel read
	// leaves the ability enabled while the channel row is already disabled.
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", channel.Id).
		Update("status", common.ChannelStatusAutoDisabled).Error)

	got, err := GetRandomSatisfiedChannel("default", "test-model", 0, nil)
	require.NoError(t, err)
	require.Nil(t, got)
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
