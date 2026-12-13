package model

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// InvitedUserItem is the privacy-safe referral summary shown to an inviter.
type InvitedUserItem struct {
	Id          int    `json:"id"`
	Email       string `json:"email"`
	Username    string `json:"username"`
	RewardQuota int    `json:"reward_quota"`
	CreatedAt   int64  `json:"created_at"`
}

// GetInvitedUsers returns users referred by inviterID with their cumulative
// recharge referral reward. The email is masked before leaving the model layer.
func GetInvitedUsers(inviterID int, pageInfo *common.PageInfo) ([]*InvitedUserItem, int64, error) {
	var total int64
	baseQuery := DB.Model(&User{}).Where("users.inviter_id = ?", inviterID)
	if err := baseQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	items := make([]*InvitedUserItem, 0)
	err := baseQuery.
		Select(`users.id, users.email, users.username, users.created_at,
			COALESCE(SUM(referral_recharge_rewards.reward_quota), 0) AS reward_quota`).
		Joins("LEFT JOIN referral_recharge_rewards ON referral_recharge_rewards.invitee_id = users.id AND referral_recharge_rewards.status = ?", ReferralRechargeRewardStatusCredited).
		Group("users.id, users.email, users.username, users.created_at").
		Order("users.created_at DESC, users.id DESC").
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Scan(&items).Error
	if err != nil {
		return nil, 0, err
	}

	for _, item := range items {
		item.Email = maskInvitedUserEmail(item.Email)
	}
	return items, total, nil
}

func maskInvitedUserEmail(email string) string {
	parts := strings.SplitN(strings.TrimSpace(email), "@", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}

	domainParts := strings.SplitN(parts[1], ".", 2)
	maskedDomain := maskInvitedUserEmailPart(domainParts[0])
	if len(domainParts) == 2 && domainParts[1] != "" {
		maskedDomain += "." + domainParts[1]
	}
	return maskInvitedUserEmailPart(parts[0]) + "@" + maskedDomain
}

func maskInvitedUserEmailPart(value string) string {
	for _, char := range value {
		return string(char) + "***"
	}
	return ""
}
