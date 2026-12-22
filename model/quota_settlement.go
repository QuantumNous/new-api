package model

import (
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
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

	// Redis already reflects the reservations, so apply the full delta once.
	if walletID > 0 {
		if err := cacheDecrUserQuota(walletID, delta); err != nil {
			common.SysError(common.LogText("failed to sync settlement for user %d: %s", walletID, err))
		}
	}
	if token != nil && common.RedisEnabled {
		if _, err := cacheApplyTokenQuotaDelta(token.ID, token.Key, -delta); err != nil {
			common.SysError(common.LogText("failed to sync settlement for token %d: %s", token.ID, err))
		}
	}
	return nil
}
