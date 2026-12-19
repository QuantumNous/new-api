package model

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	ReferralRechargeRewardStatusCredited   = "credited"
	ReferralRechargeRewardSourceTopUp      = "topup"
	ReferralRechargeRewardSourceRedemption = "redemption"
)

// ReferralRechargeReward is the immutable audit record for a successful
// recharge referral reward. Each source ID is unique so repeated callbacks or
// redemption attempts can never credit the same recharge twice.
type ReferralRechargeReward struct {
	Id            int     `json:"id"`
	TopUpId       *int    `json:"top_up_id" gorm:"uniqueIndex"`
	RedemptionId  *int    `json:"redemption_id" gorm:"uniqueIndex"`
	SourceType    string  `json:"source_type" gorm:"type:varchar(32);not null;default:topup;index"`
	InviterId     int     `json:"inviter_id" gorm:"index"`
	InviteeId     int     `json:"invitee_id" gorm:"index"`
	InviterName   string  `json:"inviter_name" gorm:"type:varchar(255)"`
	InviteeName   string  `json:"invitee_name" gorm:"type:varchar(255)"`
	RechargeQuota int     `json:"recharge_quota"`
	RewardQuota   int     `json:"reward_quota"`
	Rate          float64 `json:"rate"`
	Status        string  `json:"status" gorm:"type:varchar(32);index"`
	CreatedAt     int64   `json:"created_at" gorm:"index"`
}

type ReferralRechargeRewardItem struct {
	ReferralRechargeReward
	TradeNo string `json:"trade_no"`
}

func referralRewardRate() float64 {
	if !operation_setting.IsPaymentComplianceConfirmed() {
		return 0
	}
	if common.InviteRechargeRebateRate < 0 || common.InviteRechargeRebateRate > 100 {
		return 0
	}
	return common.InviteRechargeRebateRate
}

func referralRewardID(id int) *int {
	return &id
}

// settleReferralRechargeRewardTx credits a referral reward inside the same
// transaction that marks a TopUp successful and adds the user's quota.
func settleReferralRechargeRewardTx(tx *gorm.DB, topUp *TopUp, rechargeQuota int) (*ReferralRechargeReward, error) {
	if topUp == nil {
		return nil, nil
	}
	return settleReferralRewardTx(
		tx,
		topUp.UserId,
		rechargeQuota,
		ReferralRechargeRewardSourceTopUp,
		referralRewardID(topUp.Id),
		nil,
	)
}

// settleReferralRedemptionRewardTx credits the inviter in the same transaction
// that consumes the redemption code and credits the invitee.
func settleReferralRedemptionRewardTx(tx *gorm.DB, redemption *Redemption, userId int) (*ReferralRechargeReward, error) {
	if redemption == nil {
		return nil, nil
	}
	return settleReferralRewardTx(
		tx,
		userId,
		redemption.Quota,
		ReferralRechargeRewardSourceRedemption,
		nil,
		referralRewardID(redemption.Id),
	)
}

func settleReferralRewardTx(
	tx *gorm.DB,
	inviteeId int,
	rechargeQuota int,
	sourceType string,
	topUpId *int,
	redemptionId *int,
) (*ReferralRechargeReward, error) {
	rate := referralRewardRate()
	if rechargeQuota <= 0 || rate <= 0 {
		return nil, nil
	}

	var existing ReferralRechargeReward
	query := tx.Model(&ReferralRechargeReward{})
	switch sourceType {
	case ReferralRechargeRewardSourceTopUp:
		if topUpId == nil {
			return nil, errors.New("missing top-up ID for referral reward")
		}
		query = query.Where("top_up_id = ?", *topUpId)
	case ReferralRechargeRewardSourceRedemption:
		if redemptionId == nil {
			return nil, errors.New("missing redemption ID for referral reward")
		}
		query = query.Where("redemption_id = ?", *redemptionId)
	default:
		return nil, fmt.Errorf("unsupported referral reward source: %s", sourceType)
	}
	if err := query.First(&existing).Error; err == nil {
		return &existing, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	var invitee User
	if err := lockForUpdate(tx).Select("id", "username", "inviter_id").First(&invitee, inviteeId).Error; err != nil {
		return nil, err
	}
	if invitee.InviterId <= 0 || invitee.InviterId == invitee.Id {
		return nil, nil
	}

	var inviter User
	if err := lockForUpdate(tx).Select("id", "username").First(&inviter, invitee.InviterId).Error; err != nil {
		return nil, err
	}

	rewardQuota := int(decimal.NewFromInt(int64(rechargeQuota)).
		Mul(decimal.NewFromFloat(rate / 100)).IntPart())
	if rewardQuota <= 0 {
		return nil, nil
	}

	reward := &ReferralRechargeReward{
		TopUpId:       topUpId,
		RedemptionId:  redemptionId,
		SourceType:    sourceType,
		InviterId:     inviter.Id,
		InviteeId:     invitee.Id,
		InviterName:   inviter.Username,
		InviteeName:   invitee.Username,
		RechargeQuota: rechargeQuota,
		RewardQuota:   rewardQuota,
		Rate:          rate,
		Status:        ReferralRechargeRewardStatusCredited,
		CreatedAt:     common.GetTimestamp(),
	}
	if err := tx.Create(reward).Error; err != nil {
		return nil, err
	}

	if err := tx.Model(&User{}).Where("id = ?", inviter.Id).Updates(map[string]interface{}{
		"aff_quota":   gorm.Expr("aff_quota + ?", rewardQuota),
		"aff_history": gorm.Expr("aff_history + ?", rewardQuota),
	}).Error; err != nil {
		return nil, err
	}

	return reward, nil
}

func recordReferralRechargeRewardLog(reward *ReferralRechargeReward) {
	if reward == nil {
		return
	}
	source := "topup"
	if reward.SourceType == ReferralRechargeRewardSourceRedemption {
		source = "redemption"
	}
	RecordLog(reward.InviterId, LogTypeSystem, common.NewMessage(
		"Referral recharge reward ({{source}}): {{invitee}} recharged, credited {{quota}} ({{rate}}%)",
		map[string]any{
			"source":  source,
			"invitee": reward.InviteeName,
			"quota":   logger.FormatQuota(reward.RewardQuota),
			"rate":    fmt.Sprintf("%.2f", reward.Rate),
		},
	))
}

func GetUserReferralRechargeRewards(userId int, pageInfo *common.PageInfo) ([]*ReferralRechargeRewardItem, int64, error) {
	var rewards []*ReferralRechargeReward
	var total int64
	query := DB.Model(&ReferralRechargeReward{}).Where("inviter_id = ?", userId)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&rewards).Error; err != nil {
		return nil, 0, err
	}
	return referralRewardItems(rewards), total, nil
}

func GetAllReferralRechargeRewards(keyword string, pageInfo *common.PageInfo) ([]*ReferralRechargeRewardItem, int64, error) {
	query := DB.Model(&ReferralRechargeReward{})
	if keyword != "" {
		pattern, err := sanitizeLikePattern(keyword)
		if err != nil {
			return nil, 0, err
		}
		condition := "inviter_name LIKE ? ESCAPE '!' OR invitee_name LIKE ? ESCAPE '!' OR top_up_id IN (SELECT id FROM top_ups WHERE trade_no LIKE ? ESCAPE '!')"
		args := []interface{}{pattern, pattern, pattern}
		if redemptionId, parseErr := strconv.Atoi(keyword); parseErr == nil {
			condition += " OR redemption_id = ?"
			args = append(args, redemptionId)
		}
		query = query.Where(condition, args...)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rewards []*ReferralRechargeReward
	if err := query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&rewards).Error; err != nil {
		return nil, 0, err
	}
	return referralRewardItems(rewards), total, nil
}

func referralRewardItems(rewards []*ReferralRechargeReward) []*ReferralRechargeRewardItem {
	items := make([]*ReferralRechargeRewardItem, 0, len(rewards))
	for _, reward := range rewards {
		item := &ReferralRechargeRewardItem{ReferralRechargeReward: *reward}
		if reward.TopUpId != nil {
			var topUp TopUp
			if err := DB.Select("trade_no").First(&topUp, *reward.TopUpId).Error; err == nil {
				item.TradeNo = topUp.TradeNo
			}
		}
		items = append(items, item)
	}
	return items
}
