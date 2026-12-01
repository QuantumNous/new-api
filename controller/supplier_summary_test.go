package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
)

func TestBuildSupplierSummary(t *testing.T) {
	now := int64(1_000_000)
	ended := now - 3600
	views := []supplierKeyView{
		{PoolStatus: "active", Status: common.ChannelStatusEnabled, TPMLimit: 1000, RampPercent: 50, TPMUsedLastMinute: 250, CreatedAt: now - 100},
		{PoolStatus: "active", Status: common.ChannelStatusManuallyDisabled, TPMLimit: 9000, RampPercent: 100, CreatedAt: now - 2*86400},
		{PoolStatus: "dead", Status: common.ChannelStatusEnabled, EndedAt: &ended, AliveSeconds: 600, CreatedAt: now - 7200},
		{PoolStatus: "dead", Status: common.ChannelStatusEnabled, EndedAt: &ended, AliveSeconds: 0, CreatedAt: now - 7200},
		{PoolStatus: "removed", Status: common.ChannelStatusManuallyDisabled, CreatedAt: now - 2*86400},
		{PoolStatus: "active", Status: common.ChannelStatusEnabled, RampPercent: 100, CreatedAt: now - 2*86400},
		{PoolStatus: "active", Status: common.ChannelStatusManuallyDisabled, CreatedAt: now - 2*86400},
		{PoolStatus: "standby", Status: common.ChannelStatusEnabled, TPMLimit: 7000, CreatedAt: now - 2*86400},
		// effective_tpm wins over tpm_limit × ramp when the gateway wrote it.
		{PoolStatus: "active", Status: common.ChannelStatusEnabled, TPMLimit: 400, RampPercent: 100, EffectiveTPM: 150, TPMUsedLastMinute: 75, CreatedAt: now - 2*86400},
		{PoolStatus: "active", Status: common.ChannelStatusManuallyDisabled, TPMLimit: 400, EffectiveTPM: 400, CreatedAt: now - 2*86400},
	}
	summary := buildSupplierSummary(views, 800, now)
	assert.Equal(t, map[string]int64{"pending": 0, "active": 6, "cooling": 0, "dead": 2, "removed": 1, "standby": 1}, summary.Keys)
	assert.Equal(t, int64(1400), summary.CapacityTPMDeclared, "a disabled or standby key adds no capacity")
	assert.Equal(t, int64(1), summary.KeysWithoutLimit, "only enabled active keys without tpm_limit count")
	// 1000 × 50 / 100 + 0 + 150 (effective_tpm, not 400 × 100 / 100)
	assert.Equal(t, int64(650), summary.CapacityTPMCurrent)
	assert.InDelta(t, 325.0/650.0, summary.Utilization, 1e-9)
	assert.Zero(t, summary.GapTPM, "over target means no gap")
	assert.False(t, summary.NeedMoreKeys)
	assert.Equal(t, int64(150), (&views[8]).capacityTPMCurrent())
	assert.Equal(t, int64(500), (&views[0]).capacityTPMCurrent(), "no effective_tpm yet")
	assert.Equal(t, supplierLast24h{Added: 3, Died: 2, AvgAliveSeconds: 300}, summary.Last24h)

	empty := buildSupplierSummary(nil, 100, now)
	assert.Zero(t, empty.Utilization)
	assert.Equal(t, int64(100), empty.GapTPM)
	assert.True(t, empty.NeedMoreKeys)
}
