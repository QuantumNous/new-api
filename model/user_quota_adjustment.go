package model

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInvalidUserQuotaAdjustment = errors.New("invalid user quota adjustment")
	ErrUserQuotaPermission        = errors.New("cannot adjust quota for this user role")
)

// UserQuotaAdjustment is the immutable database snapshot of a committed manual
// adjustment. Pending relay deductions in the quota cache are not part of it.
type UserQuotaAdjustment struct {
	UserID   int
	Username string
	Before   int
	After    int
	Replayed bool
}

func AdjustUserQuota(userID, operatorRole int, mode string, value int) (*UserQuotaAdjustment, error) {
	return AdjustUserQuotaWithIdempotency(userID, operatorRole, mode, value, "")
}

func AdjustUserQuotaWithIdempotency(userID, operatorRole int, mode string, value int, idempotencyKey string) (*UserQuotaAdjustment, error) {
	if userID <= 0 || (mode != "add" && mode != "subtract" && mode != "override") {
		return nil, ErrInvalidUserQuotaAdjustment
	}
	if mode != "override" && value <= 0 {
		return nil, ErrInvalidUserQuotaAdjustment
	}
	if value > common.MaxWalletQuota || value < -common.MaxWalletQuota {
		return nil, ErrWalletQuotaLimitExceeded
	}

	keyDigest := ""
	reqHash := ""
	attemptToken := ""
	now := int64(0)
	maxAttempts := 1
	if idempotencyKey != "" {
		keyDigest = idempotencyKeyDigest(idempotencyKey)
		reqHash = quotaAdjustmentRequestHash(IdempotencyScopeUserManageQuota, userID, mode, value)
		attemptToken = common.GetUUID()
		now = time.Now().Unix()
		maxAttempts = maxIdempotencyTxAttempts
	}

	var adjustment UserQuotaAdjustment
	var err error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		adjustment = UserQuotaAdjustment{}
		err = DB.Transaction(func(tx *gorm.DB) error {
			var user User
			if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
				return err
			}
			if operatorRole != common.RoleRootUser && operatorRole <= user.Role {
				return ErrUserQuotaPermission
			}

			if keyDigest != "" {
				// Non-locking read avoids gap locks on absent keys under MySQL REPEATABLE READ.
				var existing IdempotencyKey
				findRes := tx.
					Where("scope = ? AND idempotency_key = ?", IdempotencyScopeUserManageQuota, keyDigest).
					Limit(1).Find(&existing)
				if findRes.Error != nil {
					return findRes.Error
				}
				if findRes.RowsAffected > 0 {
					if existing.ExpiresAt > now {
						return resolveExistingIdempotencyKey(&adjustment, &user, &existing, operatorRole, reqHash)
					}
					if delErr := tx.Where("id = ? AND expires_at <= ?", existing.Id, now).Delete(&IdempotencyKey{}).Error; delErr != nil {
						return delErr
					}
				}
			}

			if user.Quota > common.MaxWalletQuota || user.Quota < -common.MaxWalletQuota {
				if keyDigest != "" {
					if handled, resolveErr := replayActiveIdempotencyKeyLocked(tx, &adjustment, &user, keyDigest, now, operatorRole, reqHash); handled {
						return resolveErr
					} else if resolveErr != nil {
						return resolveErr
					}
				}
				return ErrWalletQuotaLimitExceeded
			}
			quota := decimal.NewFromInt(int64(value))
			switch mode {
			case "add":
				quota = decimal.NewFromInt(int64(user.Quota)).Add(quota)
			case "subtract":
				quota = decimal.NewFromInt(int64(user.Quota)).Sub(quota)
			}
			after, err := common.WalletQuotaFromDecimalStrict(quota)
			if err != nil {
				if keyDigest != "" {
					if handled, resolveErr := replayActiveIdempotencyKeyLocked(tx, &adjustment, &user, keyDigest, now, operatorRole, reqHash); handled {
						return resolveErr
					} else if resolveErr != nil {
						return resolveErr
					}
				}
				return ErrWalletQuotaLimitExceeded
			}

			if keyDigest != "" {
				record := IdempotencyKey{
					Scope:          IdempotencyScopeUserManageQuota,
					IdempotencyKey: keyDigest,
					OperatorRole:   operatorRole,
					RequestHash:    reqHash,
					ClaimToken:     attemptToken,
					BeforeQuota:    user.Quota,
					AfterQuota:     after,
					ExpiresAt:      now + int64(IdempotencyKeyDefaultTTL.Seconds()),
					CreatedAt:      now,
				}
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&record).Error; err != nil {
					return err
				}
				// Re-read with lock and match ClaimToken instead of trusting RowsAffected
				// or gorm.ErrDuplicatedKey (masked by protectDatabaseError).
				var winner IdempotencyKey
				if err := lockForUpdate(tx).
					Where("scope = ? AND idempotency_key = ?", IdempotencyScopeUserManageQuota, keyDigest).
					First(&winner).Error; err != nil {
					return err
				}
				if winner.ClaimToken != attemptToken {
					return resolveExistingIdempotencyKey(&adjustment, &user, &winner, operatorRole, reqHash)
				}
			}

			// An unchanged override is a successful operation, including on MySQL
			// configurations that count only changed rows in RowsAffected.
			if after != user.Quota {
				result := tx.Model(&User{}).Where("id = ?", userID).Update("quota", after)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return gorm.ErrRecordNotFound
				}
			}
			adjustment = UserQuotaAdjustment{UserID: user.Id, Username: user.Username, Before: user.Quota, After: after}
			return nil
		})
		if err == nil || !isTransientIdempotencyTxError(err) || attempt+1 >= maxAttempts {
			break
		}
	}
	if err != nil {
		return nil, err
	}

	delta := int64(adjustment.After) - int64(adjustment.Before)
	if !adjustment.Replayed && delta != 0 {
		if err := cacheIncrUserQuota(userID, delta); err != nil {
			common.SysError(common.LogText("failed to sync manual quota adjustment for user %d: %s", userID, err))
		}
		if delta > 0 {
			rearmWalletQuotaReminderIfRecovered(userID)
		}
	}
	return &adjustment, nil
}

func replayActiveIdempotencyKeyLocked(tx *gorm.DB, adjustment *UserQuotaAdjustment, user *User, keyDigest string, now int64, operatorRole int, reqHash string) (bool, error) {
	var winner IdempotencyKey
	res := lockForUpdate(tx).
		Where("scope = ? AND idempotency_key = ?", IdempotencyScopeUserManageQuota, keyDigest).
		Limit(1).Find(&winner)
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 || winner.ExpiresAt <= now {
		return false, nil
	}
	return true, resolveExistingIdempotencyKey(adjustment, user, &winner, operatorRole, reqHash)
}

func resolveExistingIdempotencyKey(adjustment *UserQuotaAdjustment, user *User, existing *IdempotencyKey, operatorRole int, reqHash string) error {
	if operatorRole != common.RoleRootUser && operatorRole < existing.OperatorRole {
		return ErrUserQuotaPermission
	}
	if existing.RequestHash != reqHash {
		return ErrIdempotencyKeyConflict
	}
	*adjustment = UserQuotaAdjustment{
		UserID:   user.Id,
		Username: user.Username,
		Before:   existing.BeforeQuota,
		After:    existing.AfterQuota,
		Replayed: true,
	}
	return nil
}
