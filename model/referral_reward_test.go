package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedReferralRewardUsers(t *testing.T, offset int, withInviter bool) (int, int) {
	t.Helper()
	inviterID := 10000 + offset
	inviteeID := 20000 + offset
	inviter := &User{Id: inviterID, Username: fmt.Sprintf("referrer-%d", offset), AffCode: fmt.Sprintf("ref-%d", offset), Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(inviter).Error)
	invitee := &User{Id: inviteeID, Username: fmt.Sprintf("invitee-%d", offset), AffCode: fmt.Sprintf("inv-%d", offset), Status: common.UserStatusEnabled}
	if withInviter {
		invitee.InviterId = inviterID
	}
	require.NoError(t, DB.Create(invitee).Error)
	return inviterID, inviteeID
}

func seedReferralRewardTopUp(t *testing.T, tradeNo string, userID int, provider string, amount int64, money float64) {
	t.Helper()
	require.NoError(t, DB.Create(&TopUp{
		UserId:          userID,
		Amount:          amount,
		Money:           money,
		TradeNo:         tradeNo,
		PaymentMethod:   provider,
		PaymentProvider: provider,
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}).Error)
}

func getReferralRewardCount(t *testing.T) int64 {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&ReferralRechargeReward{}).Count(&count).Error)
	return count
}

func TestRechargeReferralRewards_AllCompletionPaths(t *testing.T) {
	originalRate := common.InviteRechargeRebateRate
	paymentSetting := operation_setting.GetPaymentSetting()
	originalConfirmed := paymentSetting.ComplianceConfirmed
	originalTermsVersion := paymentSetting.ComplianceTermsVersion
	common.InviteRechargeRebateRate = 5
	paymentSetting.ComplianceConfirmed = true
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	t.Cleanup(func() {
		common.InviteRechargeRebateRate = originalRate
		paymentSetting.ComplianceConfirmed = originalConfirmed
		paymentSetting.ComplianceTermsVersion = originalTermsVersion
	})

	standardQuota := int64(common.QuotaPerUnit) * 2
	tests := []struct {
		name          string
		provider      string
		amount        int64
		money         float64
		expectedQuota int
		complete      func(string) error
	}{
		{
			name: "stripe", provider: PaymentProviderStripe, amount: 2, money: 2,
			expectedQuota: int(standardQuota), complete: func(tradeNo string) error {
				return Recharge(tradeNo, "customer", "127.0.0.1")
			},
		},
		{
			name: "creem", provider: PaymentProviderCreem, amount: standardQuota, money: 2,
			expectedQuota: int(standardQuota), complete: func(tradeNo string) error {
				return RechargeCreem(tradeNo, "", "", "127.0.0.1")
			},
		},
		{
			name: "waffo", provider: PaymentProviderWaffo, amount: 2, money: 2,
			expectedQuota: int(standardQuota), complete: func(tradeNo string) error {
				return RechargeWaffo(tradeNo, "127.0.0.1")
			},
		},
		{
			name: "waffo pancake", provider: PaymentProviderWaffoPancake, amount: 2, money: 2,
			expectedQuota: int(standardQuota), complete: func(tradeNo string) error {
				return RechargeWaffoPancake(tradeNo)
			},
		},
		{
			name: "epay", provider: PaymentProviderEpay, amount: 2, money: 2,
			expectedQuota: int(standardQuota), complete: func(tradeNo string) error {
				_, err := RechargeEpay(tradeNo, "alipay", "127.0.0.1")
				return err
			},
		},
		{
			name: "admin completion", provider: PaymentProviderEpay, amount: 2, money: 2,
			expectedQuota: int(standardQuota), complete: func(tradeNo string) error {
				return ManualCompleteTopUp(tradeNo, "127.0.0.1")
			},
		},
	}

	for index, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			truncateTables(t)
			inviterID, inviteeID := seedReferralRewardUsers(t, index, true)
			tradeNo := fmt.Sprintf("referral-reward-%d", index)
			seedReferralRewardTopUp(t, tradeNo, inviteeID, testCase.provider, testCase.amount, testCase.money)

			require.NoError(t, testCase.complete(tradeNo))
			assert.Equal(t, testCase.expectedQuota, getUserQuotaForPaymentGuardTest(t, inviteeID))

			var inviter User
			require.NoError(t, DB.First(&inviter, inviterID).Error)
			expectedReward := testCase.expectedQuota / 20
			assert.Equal(t, expectedReward, inviter.AffQuota)
			assert.Equal(t, expectedReward, inviter.AffHistoryQuota)
			assert.Equal(t, int64(1), getReferralRewardCount(t))

			var reward ReferralRechargeReward
			require.NoError(t, DB.First(&reward).Error)
			assert.Equal(t, inviteeID, reward.InviteeId)
			assert.Equal(t, inviterID, reward.InviterId)
			assert.Equal(t, testCase.expectedQuota, reward.RechargeQuota)
			assert.Equal(t, expectedReward, reward.RewardQuota)
			assert.Equal(t, 5.0, reward.Rate)

			// The same payment callback must not duplicate quota or referral reward.
			_ = testCase.complete(tradeNo)
			assert.Equal(t, testCase.expectedQuota, getUserQuotaForPaymentGuardTest(t, inviteeID))
			assert.Equal(t, int64(1), getReferralRewardCount(t))
		})
	}
}

func TestRechargeReferralRewardSkippedWithoutInviterOrForFailedOrder(t *testing.T) {
	originalRate := common.InviteRechargeRebateRate
	paymentSetting := operation_setting.GetPaymentSetting()
	originalConfirmed := paymentSetting.ComplianceConfirmed
	originalTermsVersion := paymentSetting.ComplianceTermsVersion
	common.InviteRechargeRebateRate = 5
	paymentSetting.ComplianceConfirmed = true
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	t.Cleanup(func() {
		common.InviteRechargeRebateRate = originalRate
		paymentSetting.ComplianceConfirmed = originalConfirmed
		paymentSetting.ComplianceTermsVersion = originalTermsVersion
	})

	t.Run("without inviter", func(t *testing.T) {
		truncateTables(t)
		_, inviteeID := seedReferralRewardUsers(t, 100, false)
		seedReferralRewardTopUp(t, "referral-no-inviter", inviteeID, PaymentProviderWaffo, 2, 2)
		require.NoError(t, RechargeWaffo("referral-no-inviter", "127.0.0.1"))
		assert.Equal(t, int64(0), getReferralRewardCount(t))
	})

	t.Run("failed order", func(t *testing.T) {
		truncateTables(t)
		_, inviteeID := seedReferralRewardUsers(t, 101, true)
		seedReferralRewardTopUp(t, "referral-failed", inviteeID, PaymentProviderWaffo, 2, 2)
		require.NoError(t, UpdatePendingTopUpStatus("referral-failed", PaymentProviderWaffo, common.TopUpStatusFailed))
		require.Error(t, RechargeWaffo("referral-failed", "127.0.0.1"))
		assert.Equal(t, int64(0), getReferralRewardCount(t))
		assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, inviteeID))
	})
}

func TestRechargeReferralRewardRequiresPaymentCompliance(t *testing.T) {
	originalRate := common.InviteRechargeRebateRate
	paymentSetting := operation_setting.GetPaymentSetting()
	originalConfirmed := paymentSetting.ComplianceConfirmed
	originalTermsVersion := paymentSetting.ComplianceTermsVersion
	common.InviteRechargeRebateRate = 5
	paymentSetting.ComplianceConfirmed = false
	paymentSetting.ComplianceTermsVersion = ""
	t.Cleanup(func() {
		common.InviteRechargeRebateRate = originalRate
		paymentSetting.ComplianceConfirmed = originalConfirmed
		paymentSetting.ComplianceTermsVersion = originalTermsVersion
	})

	truncateTables(t)
	_, inviteeID := seedReferralRewardUsers(t, 102, true)
	seedReferralRewardTopUp(t, "referral-compliance", inviteeID, PaymentProviderWaffo, 2, 2)
	require.NoError(t, RechargeWaffo("referral-compliance", "127.0.0.1"))
	assert.Equal(t, int64(0), getReferralRewardCount(t))
}

func TestGetInvitedUsersMasksEmailAndAggregatesRewards(t *testing.T) {
	truncateTables(t)
	inviterID, firstInviteeID := seedReferralRewardUsers(t, 300, true)
	secondInviteeID := 20301
	require.NoError(t, DB.Create(&User{
		Id:        secondInviteeID,
		Username:  "second-invitee",
		Email:     "second@example.com",
		AffCode:   "second-invitee-code",
		InviterId: inviterID,
		Status:    common.UserStatusEnabled,
		CreatedAt: time.Now().Unix() + 1,
	}).Error)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", firstInviteeID).Update("email", "first@example.com").Error)
	require.NoError(t, DB.Create(&[]ReferralRechargeReward{
		{TopUpId: referralRewardID(90001), InviterId: inviterID, InviteeId: firstInviteeID, RewardQuota: 120, Status: ReferralRechargeRewardStatusCredited},
		{TopUpId: referralRewardID(90002), InviterId: inviterID, InviteeId: firstInviteeID, RewardQuota: 80, Status: ReferralRechargeRewardStatusCredited},
	}).Error)

	items, total, err := GetInvitedUsers(inviterID, &common.PageInfo{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
	require.Len(t, items, 2)
	assert.Equal(t, secondInviteeID, items[0].Id)
	assert.Equal(t, "s***@e***.com", items[0].Email)
	assert.Equal(t, 0, items[0].RewardQuota)
	assert.Equal(t, firstInviteeID, items[1].Id)
	assert.Equal(t, "f***@e***.com", items[1].Email)
	assert.Equal(t, 200, items[1].RewardQuota)
}
