package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

// A failed COMMIT may have reached the server. Replaying the delta could
// charge twice even though both writes were part of the same transaction.
var ErrSettlementCommitUnknown = errors.New("quota settlement commit outcome unknown")

// SettlementToken identifies the token charged alongside the funding source.
// Playground requests have no token.
type SettlementToken struct {
	ID  int
	Key string
}

// QuotaGeneration belongs to the live counters, not to a request. Concurrent
// settlements share it. Expiry and rehydration from SQL start a new generation.
// HSETNX never runs on a missing hash, and metadata refreshes leave it intact.
const quotaGenerationScript = `
if redis.call('HEXISTS', KEYS[1], ARGV[1]) == 0 then
  return ''
end
redis.call('HSETNX', KEYS[1], 'QuotaGeneration', ARGV[2])
return redis.call('HGET', KEYS[1], 'QuotaGeneration')`

const matchQuotaGeneration = `
if redis.call('EXISTS', KEYS[1]) == 0 then
  return 0
end
if ARGV[4] == '' or redis.call('HGET', KEYS[1], 'QuotaGeneration') ~= ARGV[4] then
  return -1
end
`

func settlementCacheGenerations(walletID int, token *SettlementToken) (string, string) {
	if !common.RedisEnabled || (walletID == 0 && token == nil) {
		return "", ""
	}
	// Both rows may be locked until COMMIT. Bound this single Redis round trip.
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	var wallet, tokenHash *redis.Cmd
	_, err := common.RDB.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		if walletID > 0 {
			wallet = pipe.Eval(ctx, quotaGenerationScript, []string{getUserCacheKey(walletID)}, "Quota", common.GetUUID())
		}
		if token != nil {
			tokenHash = pipe.Eval(ctx, quotaGenerationScript, []string{getTokenCacheKey(token.Key)}, "RemainQuota", common.GetUUID())
		}
		return nil
	})
	if err != nil {
		common.SysError(common.LogText("failed to identify quota cache generations: %s", err))
	}
	var userGeneration, tokenGeneration string
	if wallet != nil {
		userGeneration, _ = wallet.Text()
	}
	if tokenHash != nil {
		tokenGeneration, _ = tokenHash.Text()
	}
	return userGeneration, tokenGeneration
}

// A replacement hash may have read SQL on either side of COMMIT. Reconcile
// its counters rather than guessing whether to replay the delta. WATCH keeps
// a concurrent reservation or eviction from being overwritten. Rotate the
// generation so other transactions cannot apply an already included delta.
func refreshSettlementCounters(ctx context.Context, key string, kind, id int) error {
	for range 3 {
		err := common.RDB.Watch(ctx, func(tx *redis.Tx) error {
			cachedID, err := tx.HGet(ctx, key, "Id").Int()
			if errors.Is(err, redis.Nil) || err == nil && cachedID != id {
				return nil
			}
			if err != nil {
				return err
			}
			fields := map[string]any{"QuotaGeneration": common.GetUUID()}
			pending := pendingBatchUpdateDelta(kind, id)
			if kind == BatchUpdateTypeTokenQuota {
				var token Token
				if err := DB.Select("remain_quota", "used_quota").First(&token, id).Error; err != nil {
					return err
				}
				remain, used := token.RemainQuota+pending, token.UsedQuota-pending
				if pending > 0 && (remain < token.RemainQuota || used > token.UsedQuota) ||
					pending < 0 && (remain > token.RemainQuota || used < token.UsedQuota) {
					return errors.New("pending token quota overflow")
				}
				fields["RemainQuota"], fields["UsedQuota"] = remain, used
			} else {
				var user User
				if err := DB.Select("quota").First(&user, id).Error; err != nil {
					return err
				}
				balance := user.Quota + pending
				if pending > 0 && balance < user.Quota || pending < 0 && balance > user.Quota {
					return errors.New("pending wallet quota overflow")
				}
				fields["Quota"] = balance
			}
			_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				pipe.HSet(ctx, key, fields)
				return nil
			})
			return err
		}, key)
		if !errors.Is(err, redis.TxFailedErr) {
			return err
		}
	}
	return redis.TxFailedErr
}

// SettleWalletQuota charges the full difference, including wallet arrears.
func SettleWalletQuota(userID, delta int, token *SettlementToken) error {
	if delta == 0 {
		return nil
	}
	if delta < -common.MaxWalletQuota {
		return ErrWalletQuotaLimitExceeded
	}
	return settleQuota(int64(delta), token, userID, nil)
}

// settleQuota applies the funding adjustment (a wallet or a subscription)
// and the token adjustment together. A positive delta is a charge.
func settleQuota(delta int64, token *SettlementToken, walletID int, subscription func(*gorm.DB) error) error {
	if token != nil && (token.ID <= 0 || delta < -common.MaxQuota || delta > common.MaxQuota) {
		return errors.New("invalid token settlement")
	}
	if subscription == nil && walletID <= 0 {
		return errors.New("invalid wallet settlement")
	}
	// A refund may cancel part of a queued reservation. Keep both offsets
	// together until the transaction succeeds or the queue is restored.
	var walletOffset, tokenOffset int
	batchedRefund := common.BatchUpdateEnabled && delta < 0 && (walletID > 0 || token != nil)
	if batchedRefund {
		batchFlushMu.RLock()
		defer batchFlushMu.RUnlock()
		if walletID > 0 {
			walletOffset = offsetPendingDebit(BatchUpdateTypeUserQuota, walletID, -int(delta))
		}
		if token != nil {
			tokenOffset = offsetPendingDebit(BatchUpdateTypeTokenQuota, token.ID, -int(delta))
		}
	}

	var userGeneration, tokenGeneration string
	// Never send a paired adjustment to two independent batch queues.
	for attempt := range 2 {
		readyToCommit, tokenWriteFailed := false, false
		err := DB.Transaction(func(tx *gorm.DB) error {
			var err error
			switch {
			case subscription != nil:
				err = subscription(tx)
			case delta > 0:
				err = applyUserQuotaDelta(tx, walletID, -int(delta))
			case -int(delta) > walletOffset:
				err = increaseUserQuota(tx, walletID, -int(delta)-walletOffset)
			}
			if err != nil {
				return err
			}
			if token != nil && int(delta)+tokenOffset != 0 {
				// Soft deletion during an in-flight request must not cancel
				// its charge. This update leaves the deletion marker intact.
				if err := applyTokenQuotaDelta(tx.Unscoped(), token.ID, -int(delta)-tokenOffset); err != nil {
					tokenWriteFailed = true
					return err
				}
			}
			userGeneration, tokenGeneration = settlementCacheGenerations(walletID, token)
			readyToCommit = true
			return nil
		})
		if err == nil {
			break
		}
		if readyToCommit {
			return fmt.Errorf("%w: %w", ErrSettlementCommitUnknown, err)
		}
		// The relay normally calls Settle just once. Retry a failed token
		// write once, only when COMMIT was never attempted.
		if tokenWriteFailed && attempt == 0 && !errors.Is(err, gorm.ErrRecordNotFound) {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if walletOffset > 0 {
			addNewRecord(BatchUpdateTypeUserQuota, walletID, -walletOffset)
		}
		if tokenOffset > 0 {
			addNewRecord(BatchUpdateTypeTokenQuota, token.ID, -tokenOffset)
		}
		return err
	}

	if !common.RedisEnabled {
		return nil
	}
	if walletID > 0 {
		syncSettlementCounters(getUserCacheKey(walletID), BatchUpdateTypeUserQuota, walletID, -delta, userGeneration, batchedRefund)
	}
	if token != nil {
		syncSettlementCounters(getTokenCacheKey(token.Key), BatchUpdateTypeTokenQuota, token.ID, -delta, tokenGeneration, batchedRefund)
	}
	return nil
}

func syncSettlementCounters(key string, kind, id int, delta int64, generation string, flushLocked bool) {
	ctx := context.Background()
	script, arg := userQuotaDeltaScript, int64(userCacheSchemaVersion)
	if kind == BatchUpdateTypeTokenQuota {
		script, arg = tokenQuotaDeltaScript, common.GetTimestamp()
	}
	result, err := common.RDB.Eval(ctx, matchQuotaGeneration+script, []string{key}, delta, id, arg, generation).Int()
	if err == nil && result >= 0 {
		return
	}
	// An unacknowledged Redis update may itself have succeeded. Re-read
	// balances rather than retrying the increment.
	if common.BatchUpdateEnabled && !flushLocked {
		batchFlushMu.RLock()
		defer batchFlushMu.RUnlock()
	}
	if err := refreshSettlementCounters(ctx, key, kind, id); err != nil {
		common.SysError(common.LogText("failed to refresh settlement counters for type %d id %d: %s", kind, id, err))
	}
}
