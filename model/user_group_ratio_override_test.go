package model

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var migrateUserGroupRatioOverrideOnce sync.Once

func ensureUserGroupRatioOverrideTable(t *testing.T) {
	t.Helper()
	var err error
	migrateUserGroupRatioOverrideOnce.Do(func() {
		err = DB.AutoMigrate(&UserGroupRatioOverride{})
	})
	require.NoError(t, err)
}

func resetUserGroupRatioOverrideTestState(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&UserGroupRatioOverride{}).Error)
	clearUserGroupRatioOverrideCache()
}

func clearUserGroupRatioOverrideCache() {
	userGroupRatioOverrideCache.Lock()
	userGroupRatioOverrideCache.entries = make(map[string]userGroupRatioOverrideCacheEntry)
	userGroupRatioOverrideCache.Unlock()
}

func TestUserGroupRatioOverrideReplaceAndCacheInvalidation(t *testing.T) {
	ensureUserGroupRatioOverrideTable(t)
	resetUserGroupRatioOverrideTestState(t)
	t.Cleanup(func() { resetUserGroupRatioOverrideTestState(t) })

	require.NoError(t, ReplaceUserGroupRatioOverrides("default", []UserGroupRatioOverride{
		{UserID: 123, Ratio: 0.7},
	}))

	ratio, exists, err := GetUserGroupRatioOverride(123, "default")
	require.NoError(t, err)
	require.True(t, exists)
	require.InDelta(t, 0.7, ratio, 0.0001)

	// Replacing the group must invalidate the already-populated cache entry.
	require.NoError(t, ReplaceUserGroupRatioOverrides("default", []UserGroupRatioOverride{
		{UserID: 123, Ratio: 0.85},
	}))
	ratio, exists, err = GetUserGroupRatioOverride(123, "default")
	require.NoError(t, err)
	require.True(t, exists)
	require.InDelta(t, 0.85, ratio, 0.0001)

	// An override for one billing group must not affect another group.
	_, exists, err = GetUserGroupRatioOverride(123, "vip")
	require.NoError(t, err)
	require.False(t, exists)

	require.NoError(t, ReplaceUserGroupRatioOverrides("default", nil))
	_, exists, err = GetUserGroupRatioOverride(123, "default")
	require.NoError(t, err)
	require.False(t, exists)
}

func TestSyncGroupRatioOverridesDeletesAndMigrates(t *testing.T) {
	ensureUserGroupRatioOverrideTable(t)
	resetUserGroupRatioOverrideTestState(t)
	t.Cleanup(func() { resetUserGroupRatioOverrideTestState(t) })

	require.NoError(t, ReplaceUserGroupRatioOverrides("vip", []UserGroupRatioOverride{
		{UserID: 7, Ratio: 0.4},
	}))
	require.NoError(t, ReplaceUserGroupRatioOverrides("default", []UserGroupRatioOverride{
		{UserID: 8, Ratio: 0.5},
	}))

	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		_, err := syncGroupRatioOverrides(tx, `{"vip":1,"default":1}`, `{"default":1}`)
		return err
	}))
	_, exists, err := GetUserGroupRatioOverride(7, "vip")
	require.NoError(t, err)
	require.False(t, exists)
	ratio, exists, err := GetUserGroupRatioOverride(8, "default")
	require.NoError(t, err)
	require.True(t, exists)
	require.InDelta(t, 0.5, ratio, 0.0001)

	require.NoError(t, ReplaceUserGroupRatioOverrides("vip", []UserGroupRatioOverride{
		{UserID: 7, Ratio: 0.4},
	}))
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		_, err := syncGroupRatioOverrides(tx, `{"vip":1,"default":1}`, `{"vip-plus":1,"default":1}`)
		return err
	}))
	clearUserGroupRatioOverrideCache()
	_, exists, err = GetUserGroupRatioOverride(7, "vip")
	require.NoError(t, err)
	require.False(t, exists)
	ratio, exists, err = GetUserGroupRatioOverride(7, "vip-plus")
	require.NoError(t, err)
	require.True(t, exists)
	require.InDelta(t, 0.4, ratio, 0.0001)

	require.NoError(t, DB.Create(&UserGroupRatioOverride{UserID: 9, BillingGroup: "vip", Ratio: 0.1}).Error)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		_, err := syncGroupRatioOverrides(tx, `{"vip-plus":1,"default":1}`, `{"vip":1,"default":1}`)
		return err
	}))
	clearUserGroupRatioOverrideCache()
	_, exists, err = GetUserGroupRatioOverride(9, "vip")
	require.NoError(t, err)
	require.False(t, exists)
	ratio, exists, err = GetUserGroupRatioOverride(7, "vip")
	require.NoError(t, err)
	require.True(t, exists)
	require.InDelta(t, 0.4, ratio, 0.0001)
}
