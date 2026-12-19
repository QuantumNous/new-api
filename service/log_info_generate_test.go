package service

import (
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGenerateTextOtherInfoSeparatesGroupAndUserOverrides(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	relayInfo := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
		PriceData: types.PriceData{GroupRatioInfo: types.GroupRatioInfo{
			GroupRatio:        0.9,
			NormalGroupRatio:  0.9,
			GroupSpecialRatio: 0.9,
			HasSpecialRatio:   true,
			RatioSource:       "group_override",
		}},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 0.9, 1, 0, 1, 0, 0.9).Snapshot()
	_, hasUserRatio := other["user_group_ratio"]
	require.False(t, hasUserRatio, "legacy group override must not be logged as a user-exclusive ratio")
	require.Equal(t, 0.9, other["group_override_ratio"])
	require.Equal(t, 0.9, other["normal_group_ratio"])

	relayInfo.PriceData.GroupRatioInfo.HasUserOverride = true
	relayInfo.PriceData.GroupRatioInfo.UserOverrideRatio = 0.35
	relayInfo.PriceData.GroupRatioInfo.RatioSource = "user_override"
	other = GenerateTextOtherInfo(ctx, relayInfo, 1, 0.35, 1, 0, 1, 0, 0.9).Snapshot()
	require.Equal(t, 0.35, other["user_group_ratio"])
	require.Equal(t, 0.9, other["normal_group_ratio"])
}

func TestGenerateTextOtherInfoKeepsZeroNormalRatio(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	relayInfo := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
		PriceData: types.PriceData{GroupRatioInfo: types.GroupRatioInfo{
			GroupRatio:       0,
			NormalGroupRatio: 0,
		}},
	}

	other := GenerateTextOtherInfo(ctx, relayInfo, 1, 0, 1, 0, 1, 0, 0).Snapshot()
	require.Equal(t, 0.0, other["normal_group_ratio"])
}
