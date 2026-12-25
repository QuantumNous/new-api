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
if redis.call('HGET', KEYS[1], 'QuotaGeneration') ~= ARGV[4] then
  return -1
end
`

// A cache fill racing COMMIT may have read either side of the transaction.
// Discard only an untouched snapshot. Reservations and live deltas,
// including queued batch charges, claim a generation atomically.
const settleWalletCacheScript = `
if redis.call('HEXISTS', KEYS[1], 'QuotaGeneration') == 0 then
  if redis.call('HEXISTS', KEYS[1], 'Quota') == 1 then
    redis.call('DEL', KEYS[1])
  end
  return -1
end
` + matchQuotaGeneration + userQuotaDeltaScript

const settleTokenCacheScript = `
if redis.call('HEXISTS', KEYS[1], 'QuotaGeneration') == 0 then
  if redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 1 then
    redis.call('DEL', KEYS[1])
  end
  return -1
end
` + matchQuotaGeneration + tokenQuotaDeltaScript

// A nil generation skips Redis (disabled or unavailable). An empty
// generation is a confirmed miss that can race a refill before COMMIT.
func settlementCacheGenerations(walletID int, token *SettlementToken) (*string, *string) {
	if !common.RedisEnabled || (walletID == 0 && token == nil) {
		return nil, nil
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
	var userGeneration *string
	var tokenGeneration *string
	if wallet != nil {
		if generation, err := wallet.Text(); err == nil {
			userGeneration = &generation
		}
	}
	if tokenHash != nil {
		if generation, err := tokenHash.Text(); err == nil {
			tokenGeneration = &generation
		}
	}
	return userGeneration, tokenGeneration
}

// A failed callback never attempted COMMIT. Once it has succeeded, the
// transaction error alone cannot tell us whether COMMIT took effect.
func settlementTransaction(apply func(*gorm.DB) error) error {
	readyToCommit := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		err := apply(tx)
		readyToCommit = err == nil
		return err
	})
	if err != nil && readyToCommit {
		return fmt.Errorf("%w: %w", ErrSettlementCommitUnknown, err)
	}
	return err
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
	// Keep batch mode on the existing queues. An instance owns only its
	// own queue and must never reconstruct a Redis balance from that queue.
	if common.BatchUpdateEnabled {
		if subscription == nil {
			addNewRecord(BatchUpdateTypeUserQuota, walletID, -int(delta))
			if err := cacheDecrUserQuota(walletID, delta); err != nil {
				common.SysError(common.LogText("failed to sync settlement for user %d: %s", walletID, err))
			}
		} else if err := settlementTransaction(subscription); err != nil {
			return err
		}
		if token != nil {
			addNewRecord(BatchUpdateTypeTokenQuota, token.ID, -int(delta))
			if common.RedisEnabled {
				if _, err := cacheApplyTokenQuotaDelta(token.ID, token.Key, -delta); err != nil {
					common.SysError(common.LogText("failed to sync settlement for token %d: %s", token.ID, err))
				}
			}
		}
		return nil
	}

	var userGeneration *string
	var tokenGeneration *string
	// Never send a paired adjustment to two independent batch queues.
	for attempt := range 2 {
		tokenWriteFailed := false
		err := settlementTransaction(func(tx *gorm.DB) error {
			var err error
			switch {
			case subscription != nil:
				err = subscription(tx)
			case delta > 0:
				err = applyUserQuotaDelta(tx, walletID, -int(delta))
			default:
				err = increaseUserQuota(tx, walletID, -int(delta))
			}
			if err != nil {
				return err
			}
			if token != nil {
				// Soft deletion during an in-flight request must not cancel
				// its charge. This update leaves the deletion marker intact.
				if err := applyTokenQuotaDelta(tx.Unscoped(), token.ID, -int(delta)); err != nil {
					tokenWriteFailed = true
					return err
				}
			}
			userGeneration, tokenGeneration = settlementCacheGenerations(walletID, token)
			return nil
		})
		if err == nil {
			break
		}
		// The relay normally calls Settle just once. Retry a failed token
		// write once, only when COMMIT was never attempted.
		if tokenWriteFailed && attempt == 0 && !errors.Is(err, gorm.ErrRecordNotFound) {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		return err
	}

	// Apply a delta only to the same live counters. Never replace a balance
	// that may include reservations from other requests or other instances.
	ctx := context.Background()
	if userGeneration != nil {
		if err := common.RDB.Eval(ctx, settleWalletCacheScript,
			[]string{getUserCacheKey(walletID)}, -delta, walletID, userCacheSchemaVersion, *userGeneration).Err(); err != nil {
			common.SysError(common.LogText("failed to sync settlement for user %d: %s", walletID, err))
		}
	}
	if tokenGeneration != nil {
		if err := common.RDB.Eval(ctx, settleTokenCacheScript,
			[]string{getTokenCacheKey(token.Key)}, -delta, token.ID, common.GetTimestamp(), *tokenGeneration).Err(); err != nil {
			common.SysError(common.LogText("failed to sync settlement for token %d: %s", token.ID, err))
		}
	}
	return nil
}
