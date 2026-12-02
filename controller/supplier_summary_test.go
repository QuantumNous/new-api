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
	summary := buildSupplierSummary(views, nil, 800, now)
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

	empty := buildSupplierSummary(nil, nil, 100, now)
	assert.Zero(t, empty.Utilization)
	assert.Equal(t, int64(100), empty.GapTPM)
	assert.True(t, empty.NeedMoreKeys)
}

func TestBuildSupplierSummaryQuotaGroups(t *testing.T) {
	now := int64(1_000_000)
	on := common.ChannelStatusEnabled
	views := []supplierKeyView{
		// Not in a group: as before.
		{PoolStatus: "active", Status: on, TPMLimit: 1000, RampPercent: 100},
		{PoolStatus: "active", Status: on},
		// Group 1 declares 1500 for three keys declaring 3000: 1500 once.
		{PoolStatus: "active", Status: on, TPMLimit: 1000, RampPercent: 100, QuotaGroupId: 1},
		{PoolStatus: "active", Status: on, TPMLimit: 1000, RampPercent: 100, QuotaGroupId: 1},
		{PoolStatus: "active", Status: on, TPMLimit: 1000, RampPercent: 50, QuotaGroupId: 1},
		{PoolStatus: "cooling", Status: on, TPMLimit: 9000, QuotaGroupId: 1},
		// Group 2 declares nothing: Σ, and its key without a limit is without a limit.
		{PoolStatus: "active", Status: on, TPMLimit: 300, RampPercent: 100, QuotaGroupId: 2},
		{PoolStatus: "active", Status: on, QuotaGroupId: 2},
		// Group 3 declares 800 and has keys bounded by it alone; the gateway reports 600 now.
		{PoolStatus: "active", Status: on, QuotaGroupId: 3},
		{PoolStatus: "active", Status: on, TPMLimit: 100, RampPercent: 100, QuotaGroupId: 3},
		// Group 4 is disabled: nothing.
		{PoolStatus: "active", Status: on, TPMLimit: 5000, RampPercent: 100, QuotaGroupId: 4},
		// Group 5 is not known (another supplier's, or deleted): counted as no group.
		{PoolStatus: "active", Status: on, TPMLimit: 70, RampPercent: 100, QuotaGroupId: 5},
	}
	groups := map[int]summaryGroup{
		1: {DeclaredTPM: 1500, Enabled: true},
		2: {Enabled: true},
		3: {DeclaredTPM: 800, EffectiveTPM: 600, Enabled: true},
		4: {DeclaredTPM: 5000, Enabled: false},
	}
	summary := buildSupplierSummary(views, groups, 0, now)
	// 1000 + 0 | min(1500, 3000) | 300 + 0 | 800 (a key bounded by the group alone) | 0 | 70
	assert.Equal(t, int64(1000+1500+300+800+70), summary.CapacityTPMDeclared)
	assert.Equal(t, int64(2), summary.KeysWithoutLimit, "the ungrouped key and group 2's; not group 3's")
	// 1000 | min(1500, 1000+1000+500) | 300 | min(600, ∞) | 0 | 70
	assert.Equal(t, int64(1000+1500+300+600+70), summary.CapacityTPMCurrent)

	without := buildSupplierSummary(views, nil, 0, now)
	assert.Equal(t, int64(1000+3000+300+100+5000+70), without.CapacityTPMDeclared, "no groups: every key adds its own")
}
