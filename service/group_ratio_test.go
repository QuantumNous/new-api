package service

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// ResolveGroupRatio is the single precedence point for request billing. Keep
// this test close to the resolver so changes to either the legacy group-group
// ratio or the new per-user override cannot silently change precedence.
func TestResolveGroupRatioUserOverridePrecedence(t *testing.T) {
	require.NotNil(t, model.DB)
	require.NoError(t, model.DB.AutoMigrate(&model.UserGroupRatioOverride{}))

	originalGroupRatios := ratio_setting.GroupRatio2JSONString()
	originalGroupGroupRatios := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() {
		_ = ratio_setting.UpdateGroupRatioByJSONString(originalGroupRatios)
		_ = ratio_setting.UpdateGroupGroupRatioByJSONString(originalGroupGroupRatios)
		_ = model.DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&model.UserGroupRatioOverride{}).Error
	})

	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1.2,"vip":2}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"vip":{"default":0.9}}`))
	require.NoError(t, model.ReplaceUserGroupRatioOverrides("default", []model.UserGroupRatioOverride{
		{UserID: 1001, Ratio: 0.7},
	}))

	// A user override directly replaces the normal ratio, including a legacy
	// user-group special ratio; it must not be multiplied with either value.
	info := ResolveGroupRatio(1001, "vip", "default")
	require.InDelta(t, 0.7, info.GroupRatio, 0.0001)
	require.InDelta(t, 0.9, info.NormalGroupRatio, 0.0001)
	require.InDelta(t, 0.7, info.UserOverrideRatio, 0.0001)
	require.True(t, info.HasSpecialRatio)
	require.True(t, info.HasUserOverride)
	require.Equal(t, "user_override", info.RatioSource)

	// Without a per-user row, the pre-existing user-group special ratio is
	// unchanged.
	info = ResolveGroupRatio(1002, "vip", "default")
	require.InDelta(t, 0.9, info.GroupRatio, 0.0001)
	require.InDelta(t, 0.9, info.NormalGroupRatio, 0.0001)
	require.False(t, info.HasUserOverride)
	require.Equal(t, "group_override", info.RatioSource)

	// The same user can have an independent override for another billing group.
	info = ResolveGroupRatio(1001, "vip", "vip")
	require.InDelta(t, 2, info.GroupRatio, 0.0001)
	require.False(t, info.HasUserOverride)
	require.Equal(t, "group_ratio", info.RatioSource)

	// Ensure the JSON snapshots used above are valid and that this test does
	// not accidentally rely on map ordering when restoring global settings.
	var restored map[string]float64
	require.NoError(t, json.Unmarshal([]byte(originalGroupRatios), &restored))
}
