package service

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSubscriptionSettleTables(t *testing.T) {
	t.Helper()
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.SubscriptionPreConsumeRecord{}))
	t.Cleanup(func() {
		model.DB.Exec("DELETE FROM subscription_pre_consume_records")
		model.DB.Exec("DELETE FROM subscription_plans")
		_ = model.PurgeSubscriptionPlanCache()
	})
}

func seedSubscriptionPlanAndInstance(t *testing.T, userID int, total int64, used int64, allowWalletOverflow bool, endOffset time.Duration) *model.UserSubscription {
	t.Helper()
	plan := &model.SubscriptionPlan{
		Title:               fmt.Sprintf("Plan-%d", total),
		DurationUnit:        model.SubscriptionDurationDay,
		DurationValue:       1,
		TotalAmount:         total,
		QuotaResetPeriod:    model.SubscriptionResetNever,
		AllowWalletOverflow: common.GetPointer(allowWalletOverflow),
		Enabled:             true,
	}
	require.NoError(t, model.DB.Create(plan).Error)

	now := model.GetDBTimestamp()
	sub := &model.UserSubscription{
		UserId:              userID,
		PlanId:              plan.Id,
		AmountTotal:         total,
		AmountUsed:          used,
		StartTime:           now,
		EndTime:             now + int64(endOffset.Seconds()),
		Status:              "active",
		AllowWalletOverflow: allowWalletOverflow,
	}
	require.NoError(t, model.DB.Create(sub).Error)
	return sub
}

func newBillingTestContext(t *testing.T) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c
}

func TestSettleUserSubscriptionDelta(t *testing.T) {
	setupSubscriptionSettleTables(t)

	const userID = 901
	seedUser(t, userID, 0)

	t.Run("finite plan records the full overrun and floors refunds", func(t *testing.T) {
		sub := seedSubscriptionPlanAndInstance(t, userID, 100, 0, false, time.Hour)

		steps := []struct {
			name        string
			delta       int64
			wantApplied int64
			wantUsed    int64
		}{
			{name: "normal charge", delta: 40, wantApplied: 40, wantUsed: 40},
			{name: "charge past total", delta: 75, wantApplied: 75, wantUsed: 115},
			{name: "another in-flight charge", delta: 25, wantApplied: 25, wantUsed: 140},
			{name: "refund clamped at zero", delta: -500, wantApplied: -140, wantUsed: 0},
			{name: "zero delta is no-op", delta: 0, wantApplied: 0, wantUsed: 0},
			{name: "near storage limit", delta: math.MaxInt64 - 10, wantApplied: math.MaxInt64 - 10, wantUsed: math.MaxInt64 - 10},
			{name: "no int64 overflow", delta: 20, wantApplied: 10, wantUsed: math.MaxInt64},
		}

		for _, tc := range steps {
			applied, err := model.SettleUserSubscriptionDelta(sub.Id, tc.delta)
			require.NoError(t, err, tc.name)
			assert.Equal(t, tc.wantApplied, applied, tc.name)
			assert.Equal(t, tc.wantUsed, getSubscriptionUsed(t, sub.Id), tc.name)
		}
	})

	t.Run("unlimited plan saturates at MaxInt64 without overflow", func(t *testing.T) {
		sub := seedSubscriptionPlanAndInstance(t, userID, 0, math.MaxInt64-10, false, time.Hour)

		require.Error(t, model.PostConsumeUserSubscriptionDelta(sub.Id, 100))
		assert.Equal(t, int64(math.MaxInt64-10), getSubscriptionUsed(t, sub.Id))
		applied, err := model.SettleUserSubscriptionDelta(sub.Id, 100)
		require.NoError(t, err)
		assert.Equal(t, int64(10), applied)
		assert.Equal(t, int64(math.MaxInt64), getSubscriptionUsed(t, sub.Id))

		applied, err = model.SettleUserSubscriptionDelta(sub.Id, 1)
		require.NoError(t, err)
		assert.Zero(t, applied)
		assert.Equal(t, int64(math.MaxInt64), getSubscriptionUsed(t, sub.Id))
	})

	t.Run("invalid subscription id returns error", func(t *testing.T) {
		for _, id := range []int{0, -1} {
			applied, err := model.SettleUserSubscriptionDelta(id, 10)
			require.Error(t, err)
			assert.Zero(t, applied)
		}
	})
}

func testConcurrentSubscriptionSettlement(t *testing.T) {
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}))
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(2)
	t.Cleanup(func() { pool.SetMaxOpenConns(1) })

	const id = 905
	seedUser(t, id, 1000)
	seedToken(t, id, id, "sub-concurrent", 1000)
	seedChannel(t, id)
	sub := seedSubscriptionPlanAndInstance(t, id, 100, 0, true, time.Hour)
	t.Cleanup(func() {
		require.NoError(t, model.LOG_DB.Where("user_id = ?", id).Delete(&model.Log{}).Error)
		require.NoError(t, db.Where("user_id = ?", id).Delete(&model.SubscriptionPreConsumeRecord{}).Error)
		require.NoError(t, db.Delete(sub).Error)
		require.NoError(t, db.Delete(&model.SubscriptionPlan{}, sub.PlanId).Error)
		require.NoError(t, db.Unscoped().Delete(&model.User{}, id).Error)
		require.NoError(t, db.Unscoped().Delete(&model.Token{}, id).Error)
		require.NoError(t, db.Unscoped().Delete(&model.Channel{}, id).Error)
		_ = model.PurgeSubscriptionPlanCache()
	})

	// Both requests are admitted before either response arrives.
	var requests [2]*relaycommon.RelayInfo
	for i := range requests {
		info := &relaycommon.RelayInfo{
			RequestId:       fmt.Sprintf("overrun-%d", i),
			UserId:          id,
			TokenId:         id,
			TokenKey:        "sub-concurrent",
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: id},
			OriginModelName: "test-model",
			StartTime:       time.Now(),
			UserSetting:     dto.UserSetting{BillingPreference: "subscription_first", QuotaWarningEnabled: common.GetPointer(false)},
			PriceData:       hosttypes.PriceData{ModelRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
		}
		require.Nil(t, PreConsumeBilling(newBillingTestContext(t), 10, info))
		require.Equal(t, sub.Id, info.SubscriptionId)
		requests[i] = info
	}
	var wg sync.WaitGroup
	for _, info := range requests {
		ctx := newBillingTestContext(t)
		ctx.Set(common.RequestIdKey, info.RequestId)
		wg.Go(func() {
			PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: 120, TotalTokens: 120}, nil)
		})
	}
	wg.Wait()

	assert.EqualValues(t, 240, getSubscriptionUsed(t, sub.Id))
	assert.Equal(t, 760, getTokenRemainQuota(t, id))
	assert.Equal(t, 1000, getUserQuota(t, id))
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("user_id = ?", id).Find(&logs).Error)
	require.Len(t, logs, 2)
	var balances [][2]int
	for _, log := range logs {
		var other struct {
			Consumed int `json:"subscription_consumed"`
			Delta    int `json:"subscription_post_delta"`
			Used     int `json:"subscription_used"`
			Remain   int `json:"subscription_remain"`
			Wallet   int `json:"wallet_quota_deducted"`
		}
		require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
		assert.Equal(t, 120, log.Quota)
		assert.Equal(t, log.Quota, other.Consumed)
		assert.Equal(t, 110, other.Delta)
		assert.Zero(t, other.Wallet)
		balances = append(balances, [2]int{other.Used, other.Remain})
	}
	// Each log reflects the transaction that applied its delta, in either order.
	assert.ElementsMatch(t, [][2]int{{130, -30}, {240, -140}}, balances)
}

func TestSubscriptionRefundWhileOverdrawn(t *testing.T) {
	setupSubscriptionSettleTables(t)
	sub := seedSubscriptionPlanAndInstance(t, 906, 100, 70, false, time.Hour)
	_, err := model.PreConsumeUserSubscription("failed", sub.UserId, "test-model", 0, 10)
	require.NoError(t, err)
	require.NoError(t, model.PostConsumeUserSubscriptionDelta(sub.Id, 5))
	_, err = model.SettleUserSubscriptionDelta(sub.Id, 60)
	require.NoError(t, err)
	require.Error(t, model.PostConsumeUserSubscriptionDelta(sub.Id, 1))
	require.NoError(t, model.RefundSubscriptionPreConsume("failed"))
	require.NoError(t, model.RefundSubscriptionPreConsume("failed"))
	require.NoError(t, model.PostConsumeUserSubscriptionDelta(sub.Id, -5))
	assert.EqualValues(t, 130, getSubscriptionUsed(t, sub.Id))
}

func TestBillingSessionSubscriptionSettleOverrunSwitchesPlanAndRejects(t *testing.T) {
	setupSubscriptionSettleTables(t)

	const (
		userID            = 902
		tokenID           = 902
		tokenInitialQuota = 40_000_000
		planTotal         = int64(15_000_000)
		preConsume        = 5_000
		actualQuota       = 2_250_375
		fullDelta         = int64(actualQuota - preConsume)
		requestsPerPlan   = 7
		usedPerPlan       = int64(requestsPerPlan * actualQuota)
	)

	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-overrun-switch", tokenInitialQuota)
	subA := seedSubscriptionPlanAndInstance(t, userID, planTotal, 0, false, time.Hour)
	subB := seedSubscriptionPlanAndInstance(t, userID, planTotal, 0, false, 2*time.Hour)

	runRequest := func(seq int) (*relaycommon.RelayInfo, *types.NewAPIError) {
		c := newBillingTestContext(t)
		info := &relaycommon.RelayInfo{
			RequestId:       fmt.Sprintf("req-sub-overrun-%d", seq),
			UserId:          userID,
			TokenId:         tokenID,
			TokenKey:        "sk-sub-overrun-switch",
			OriginModelName: "test-model",
			UserSetting: dto.UserSetting{
				BillingPreference:   "subscription_first",
				QuotaWarningEnabled: common.GetPointer(false),
			},
		}
		if apiErr := PreConsumeBilling(c, preConsume, info); apiErr != nil {
			return info, apiErr
		}
		require.NoError(t, SettleBilling(c, info, actualQuota))
		return info, nil
	}

	// The last admitted request stays on A, including its overrun.
	for i := range requestsPerPlan {
		info, apiErr := runRequest(i + 1)
		require.Nil(t, apiErr, "request %d should succeed on sub A", i+1)
		assert.Equal(t, subA.Id, info.SubscriptionId)
		assert.Equal(t, fullDelta, info.SubscriptionPostDelta)
		if i == requestsPerPlan-1 {
			require.NoError(t, info.Billing.Settle(actualQuota), "repeated settle must be idempotent")
			assert.Equal(t, fullDelta, info.SubscriptionPostDelta)

			other := model.NewLogOther()
			appendBillingInfo(info, other)
			snap := other.Snapshot()
			assert.EqualValues(t, actualQuota, snap["subscription_consumed"])
			assert.Equal(t, planTotal-usedPerPlan, snap["subscription_remain"])
			assert.Equal(t, usedPerPlan, snap["subscription_used"])
		}
	}
	assert.Equal(t, usedPerPlan, getSubscriptionUsed(t, subA.Id))
	assert.Zero(t, getSubscriptionUsed(t, subB.Id))

	// Requests 8..14 automatically switch to subscription B and exhaust it.
	for i := range requestsPerPlan {
		info, apiErr := runRequest(requestsPerPlan + i + 1)
		require.Nil(t, apiErr, "request %d should succeed on sub B", requestsPerPlan+i+1)
		assert.Equal(t, subB.Id, info.SubscriptionId)
		assert.Equal(t, fullDelta, info.SubscriptionPostDelta)
	}
	assert.Equal(t, usedPerPlan, getSubscriptionUsed(t, subB.Id))

	// Request 15 is rejected at pre-consume because both plans are full and wallet overflow is disabled.
	_, apiErr := runRequest(2*requestsPerPlan + 1)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	assert.Equal(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())

	// Token quota still accounts for the full actual cost of all 14 completed requests.
	assert.Equal(t, tokenInitialQuota-2*requestsPerPlan*actualQuota, getTokenRemainQuota(t, tokenID))
}

func TestSubscriptionOverrunRejectedDuringRealtimeButChargedAtSettlement(t *testing.T) {
	setupSubscriptionSettleTables(t)

	const (
		userID      = 903
		tokenID     = 903
		tokenRemain = 10_000
	)
	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-strict-post", tokenRemain)
	sub := seedSubscriptionPlanAndInstance(t, userID, 100, 90, false, time.Hour)

	info := &relaycommon.RelayInfo{
		UserId:         userID,
		TokenId:        tokenID,
		TokenKey:       "sk-sub-strict-post",
		BillingSource:  BillingSourceSubscription,
		SubscriptionId: sub.Id,
		UserSetting:    dto.UserSetting{QuotaWarningEnabled: common.GetPointer(false)},
	}

	// PostConsumeQuota backs Realtime PreWssConsumeQuota and must stay strict.
	err := PostConsumeQuota(info, 25, 0, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "subscription used exceeds total")
	assert.Equal(t, int64(90), getSubscriptionUsed(t, sub.Id))
	assert.Zero(t, info.SubscriptionPostDelta)
	assert.Equal(t, tokenRemain, getTokenRemainQuota(t, tokenID))

	// The legacy path without a session still owes the delivered usage.
	require.NoError(t, SettleBilling(newBillingTestContext(t), info, 25))
	assert.EqualValues(t, 115, getSubscriptionUsed(t, sub.Id))
	assert.EqualValues(t, 25, info.SubscriptionPostDelta)
	assert.Equal(t, tokenRemain-25, getTokenRemainQuota(t, tokenID))
}

func TestRecalculateTaskQuota_SubscriptionOverrunChargesFullDelta(t *testing.T) {
	setupSubscriptionSettleTables(t)
	ctx := context.Background()

	const (
		userID      = 904
		tokenID     = 904
		channelID   = 904
		preConsumed = 50
		actualQuota = 200
		tokenRemain = 500
	)

	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-sub-task-overrun", tokenRemain)
	seedChannel(t, channelID)
	sub := seedSubscriptionPlanAndInstance(t, userID, 1000, 950, false, time.Hour)
	seedChargedAccounting(t, userID, channelID, tokenID, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceSubscription, sub.Id)
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, actualQuota, common.NewMessage("subscription overrun settle"))

	assert.Equal(t, int64(1100), getSubscriptionUsed(t, sub.Id))
	assert.Equal(t, actualQuota, task.Quota)
	assert.Equal(t, actualQuota, getTaskQuota(t, task.ID))
	assert.Equal(t, tokenRemain-(actualQuota-preConsumed), getTokenRemainQuota(t, tokenID))
	usedQuota, requestCount := getUserUsageAccounting(t, userID)
	assert.Equal(t, actualQuota, usedQuota)
	assert.Equal(t, 1, requestCount)
	assert.Equal(t, int64(actualQuota), getChannelUsedQuota(t, channelID))

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, actualQuota-preConsumed, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.EqualValues(t, sub.Id, other["subscription_id"])
	assert.EqualValues(t, log.Quota, other["subscription_consumed"])
	assert.EqualValues(t, 1100, other["subscription_used"])
	assert.EqualValues(t, -100, other["subscription_remain"])
}
