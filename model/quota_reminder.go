package model

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const quotaReminderMarkTTL = 30 * 24 * time.Hour

// quotaReminderMarks stores per-user low-balance reminder marks when Redis is
// disabled.
var quotaReminderMarks sync.Map

func quotaReminderKey(userId int) string {
	return fmt.Sprintf("quota_reminded:%d", userId)
}

// GetSettledUserQuota returns the wallet balance after settlement. When Redis
// is enabled the cache is updated synchronously by quota mutations; when Redis
// is disabled and batch updates are enabled, pending unflushed deltas are added
// to the database balance so the reminder check sees the settled amount.
func GetSettledUserQuota(userId int) (int, error) {
	if common.RedisEnabled || !common.BatchUpdateEnabled {
		return GetUserQuota(userId, false)
	}
	for {
		batchUpdateMu.Lock()
		queue, batchID := batchUpdateStores, pendingBatchID
		pending := pendingBatchStores[BatchUpdateTypeUserQuota][userId]
		batchUpdateMu.Unlock()

		// A retained batch may have committed despite a lost response. Read
		// its receipt and the wallet in one SQL snapshot in that case.
		var balance struct {
			Quota   int
			BatchID string
		}
		query := DB.Model(&User{}).Where("users.id = ?", userId).Select("users.quota")
		if pending != 0 {
			query = query.Select("users.quota, r.batch_id").
				Joins("LEFT JOIN batch_update_receipts AS r ON r.id = ?", batchUpdateReceiptID)
		}
		if err := query.Find(&balance).Error; err != nil {
			return 0, err
		}

		delta := pendingBatchUpdateDelta(BatchUpdateTypeUserQuota, userId)
		// A snapshot handoff or retirement during the read invalidates the
		// pairing. Never hold the queue lock while waiting for the database.
		batchUpdateMu.Lock()
		if queue != batchUpdateStores || batchID != pendingBatchID {
			batchUpdateMu.Unlock()
			continue
		}
		if pending != 0 && balance.BatchID == batchID {
			delta = queue[BatchUpdateTypeUserQuota][userId]
		}
		batchUpdateMu.Unlock()
		return sumBatchDelta(BatchUpdateTypeUserQuota, userId, balance.Quota, delta), nil
	}
}

// ClaimWalletQuotaReminder updates the low-balance reminder latch for userId.
// While below is true, only the first call of a drop returns true; calls with
// below false clear the latch so the next drop reminds again. With Redis, all
// nodes share the latch.
func ClaimWalletQuotaReminder(userId int, below bool) (bool, error) {
	if !below {
		return false, ClearWalletQuotaReminder(userId)
	}
	if !common.RedisEnabled {
		_, reminded := quotaReminderMarks.LoadOrStore(userId, struct{}{})
		return !reminded, nil
	}
	return common.RDB.SetNX(context.Background(), quotaReminderKey(userId), 1, quotaReminderMarkTTL).Result()
}

// ClearWalletQuotaReminder clears the low-balance reminder latch for userId.
func ClearWalletQuotaReminder(userId int) error {
	if !common.RedisEnabled {
		quotaReminderMarks.Delete(userId)
		return nil
	}
	return common.RDB.Del(context.Background(), quotaReminderKey(userId)).Err()
}

// rearmWalletQuotaReminderIfRecovered clears a user's reminder latch after a
// credit lifts the wallet balance back to or above the reminder threshold.
// Credits that keep the balance below the threshold leave the latch in place.
func rearmWalletQuotaReminderIfRecovered(userId int) {
	if userId <= 0 {
		return
	}
	if !common.RedisEnabled {
		if _, marked := quotaReminderMarks.Load(userId); !marked {
			return
		}
	} else {
		exists, err := common.RDB.Exists(context.Background(), quotaReminderKey(userId)).Result()
		if err != nil || exists == 0 {
			return
		}
	}
	balance, err := GetSettledUserQuota(userId)
	if err != nil {
		return
	}
	threshold := float64(common.QuotaRemindThreshold)
	if setting, settingErr := GetUserSetting(userId, false); settingErr == nil && setting.QuotaWarningThreshold != 0 {
		threshold = setting.QuotaWarningThreshold
	}
	if float64(balance) >= threshold {
		if err := ClearWalletQuotaReminder(userId); err != nil {
			common.SysLog(common.LogText("failed to clear the quota reminder mark of user %d: %s", userId, err.Error()))
		}
	}
}
