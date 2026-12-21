package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionSettlementOverflowChargesWalletWhenAllowed(t *testing.T) {
	setupSubscriptionSettleTables(t)

	const (
		userID            = 905
		tokenID           = 905
		tokenInitialQuota = 10_000
		preConsume        = 10
		actualQuota       = 100
		walletInitial     = 100
	)
	seedUser(t, userID, walletInitial)
	seedToken(t, tokenID, userID, "sk-sub-overflow-wallet", tokenInitialQuota)
	sub := seedSubscriptionPlanAndInstance(t, userID, 100, 50, true, time.Hour)

	c := newBillingTestContext(t)
	info := &relaycommon.RelayInfo{
		RequestId:       "req-sub-overflow-wallet",
		UserId:          userID,
		TokenId:         tokenID,
		TokenKey:        "sk-sub-overflow-wallet",
		OriginModelName: "test-model",
		UserSetting: dto.UserSetting{
			BillingPreference:   "subscription_first",
			QuotaWarningEnabled: common.GetPointer(false),
		},
	}
	require.Nil(t, PreConsumeBilling(c, preConsume, info))
	require.NoError(t, SettleBilling(c, info, actualQuota))

	// Subscription applies only its remaining 40 quota; the uncovered 50 is
	// charged to the wallet because the subscription allows wallet overflow.
	assert.Equal(t, int64(100), getSubscriptionUsed(t, sub.Id))
	assert.Equal(t, int64(40), info.SubscriptionPostDelta)
	assert.Equal(t, walletInitial-50, getUserQuota(t, userID))
	assert.Equal(t, tokenInitialQuota-actualQuota, getTokenRemainQuota(t, tokenID))
}

func TestSubscriptionSettlementOverflowStaysUncoveredWhenWalletDisabled(t *testing.T) {
	setupSubscriptionSettleTables(t)

	const (
		userID            = 906
		tokenID           = 906
		tokenInitialQuota = 10_000
		preConsume        = 10
		actualQuota       = 100
		walletInitial     = 100
	)
	seedUser(t, userID, walletInitial)
	seedToken(t, tokenID, userID, "sk-sub-overflow-strict", tokenInitialQuota)
	sub := seedSubscriptionPlanAndInstance(t, userID, 100, 50, false, time.Hour)

	c := newBillingTestContext(t)
	info := &relaycommon.RelayInfo{
		RequestId:       "req-sub-overflow-strict",
		UserId:          userID,
		TokenId:         tokenID,
		TokenKey:        "sk-sub-overflow-strict",
		OriginModelName: "test-model",
		UserSetting: dto.UserSetting{
			BillingPreference:   "subscription_first",
			QuotaWarningEnabled: common.GetPointer(false),
		},
	}
	require.Nil(t, PreConsumeBilling(c, preConsume, info))
	require.NoError(t, SettleBilling(c, info, actualQuota))

	assert.Equal(t, int64(100), getSubscriptionUsed(t, sub.Id))
	assert.Equal(t, int64(40), info.SubscriptionPostDelta)
	assert.Equal(t, walletInitial, getUserQuota(t, userID))
	assert.Equal(t, tokenInitialQuota-actualQuota, getTokenRemainQuota(t, tokenID))
}
