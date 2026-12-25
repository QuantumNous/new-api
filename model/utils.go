package model

import (
	"context"
	"database/sql/driver"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

const (
	BatchUpdateTypeUserQuota = iota
	BatchUpdateTypeTokenQuota
	BatchUpdateTypeUsedQuota
	BatchUpdateTypeChannelUsedQuota
	BatchUpdateTypeRequestCount
	BatchUpdateTypeCount
)

// Aggregate all counters for one database row, including usage and requests.
type batchRow struct{ kind, id int }
type batchDelta struct{ quota, used, requests int }

var (
	batchUpdateMu     sync.Mutex
	batchUpdateStores = make(map[batchRow]batchDelta)
	writingBatch      map[batchRow]batchDelta
	batchGeneration   uint64
)

// The periodic writer and the final flush run on the same goroutine. A stop
// request cancels periodic SQL so the final flush has its own time budget.
func InitBatchUpdater() func(context.Context) error {
	periodic, cancel := context.WithCancel(context.Background())
	stop := make(chan context.Context, 1)
	done := make(chan error, 1)
	ticker := time.NewTicker(time.Duration(max(1, common.BatchUpdateInterval)) * time.Second)
	gopool.Go(func() {
		defer ticker.Stop()
		var interruptedCommit error
		for {
			select {
			case <-ticker.C:
				retryErr, commitErr := flushBatch(periodic)
				if periodic.Err() != nil {
					// Failed writes are queued for shutdown. Unknown commits are not.
					if commitErr != nil {
						interruptedCommit = commitErr
					}
					continue
				}
				if err := errors.Join(retryErr, commitErr); err != nil {
					common.SysError(common.LogText("batch update failed: %v", err))
				}
			case ctx := <-stop:
				done <- errors.Join(interruptedCommit, drainBatch(ctx))
				return
			}
		}
	})
	return func(ctx context.Context) error {
		stop <- ctx
		cancel()
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func addNewRecord(kind, id, value int) {
	if value == 0 {
		return
	}
	row := batchRow{kind, id}
	delta := batchDelta{quota: value}
	switch kind {
	case BatchUpdateTypeUsedQuota:
		row.kind = BatchUpdateTypeUserQuota
		delta = batchDelta{used: value}
	case BatchUpdateTypeRequestCount:
		row.kind = BatchUpdateTypeUserQuota
		delta = batchDelta{requests: value}
	}
	batchUpdateMu.Lock()
	mergeBatchDelta(row, delta)
	batchUpdateMu.Unlock()
}

// Caller holds batchUpdateMu, including when a failed write rejoins newer usage.
func mergeBatchDelta(row batchRow, delta batchDelta) {
	v := batchUpdateStores[row]
	v.quota = sumBatchDelta(row.kind, row.id, v.quota, delta.quota)
	v.used = sumBatchDelta(BatchUpdateTypeUsedQuota, row.id, v.used, delta.used)
	v.requests = sumBatchDelta(BatchUpdateTypeRequestCount, row.id, v.requests, delta.requests)
	batchUpdateStores[row] = v
}

func sumBatchDelta(kind, id, old, value int) int {
	sum := old + value
	if (value > 0 && sum < old) || (value < 0 && sum > old) {
		common.SysError(common.LogText("batch update overflow: type=%d id=%d old=%d value=%d", kind, id, old, value))
		if value > 0 {
			return math.MaxInt
		}
		return math.MinInt
	}
	return sum
}

// Only rolled-back rows rejoin the queue. Keep an uncertain commit visible
// even when every retryable row eventually succeeds.
func drainBatch(ctx context.Context) error {
	var uncertain error
	backoff := 200 * time.Millisecond
	for {
		retryErr, commitErr := flushBatch(ctx)
		if commitErr != nil {
			uncertain = commitErr
		}
		if retryErr == nil {
			return uncertain
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), retryErr, uncertain)
		case <-time.After(backoff):
			backoff = min(2*backoff, time.Second)
		}
	}
}

// The single writer detaches the queue in constant time. Producers never
// wait for SQL. Quota reminders can still see outstanding wallet changes.
func flushBatch(ctx context.Context) (retryErr, commitErr error) {
	if err := ctx.Err(); err != nil {
		return err, nil
	}
	batchUpdateMu.Lock()
	if len(batchUpdateStores) == 0 {
		batchUpdateMu.Unlock()
		return nil, nil
	}
	rows := batchUpdateStores
	writingBatch = rows
	batchGeneration++
	batchUpdateStores = make(map[batchRow]batchDelta)
	batchUpdateMu.Unlock()

	// Propagate cancellation through BEGIN and UPDATE only. A cancelled
	// transaction context can otherwise roll back a row just before COMMIT.
	sqlCtx, cancelSQL := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelSQL()
	db := DB.WithContext(sqlCtx)
	for row, delta := range rows {
		if err := ctx.Err(); err != nil {
			batchUpdateMu.Lock()
			for pending, value := range rows {
				mergeBatchDelta(pending, value)
			}
			writingBatch = nil
			batchUpdateMu.Unlock()
			return err, commitErr
		}
		committing := false
		stopCancel := context.AfterFunc(ctx, cancelSQL)
		err := db.Transaction(func(tx *gorm.DB) error {
			var err error
			switch row.kind {
			case BatchUpdateTypeTokenQuota:
				err = increaseTokenQuota(tx.Unscoped(), row.id, delta.quota)
			case BatchUpdateTypeChannelUsedQuota:
				err = updateChannelUsedQuota(tx, row.id, delta.quota)
			case BatchUpdateTypeUserQuota:
				err = updateUserQuotaUsedQuotaAndRequestCount(tx, row.id, delta.quota, delta.used, delta.requests)
			}
			if err != nil {
				return err
			}
			stopCancel()
			if err := ctx.Err(); err != nil {
				return err
			}
			committing = true
			return nil
		})
		stopCancel() // BEGIN or UPDATE may have failed before the commit path.
		// ErrBadConn guarantees the operation was not performed, even when
		// returned by Commit. A lost reply does not provide that guarantee.
		unknown := committing && err != nil && !errors.Is(err, driver.ErrBadConn)
		batchUpdateMu.Lock()
		delete(rows, row)
		if len(rows) == 0 {
			writingBatch = nil
		}
		if err != nil && !unknown {
			mergeBatchDelta(row, delta)
		}
		batchUpdateMu.Unlock()
		if err == nil {
			continue
		}
		if unknown {
			commitErr = ErrSettlementCommitUnknown
			common.SysError(common.LogText("batch commit outcome unknown: type=%d id=%d delta=%v error=%v", row.kind, row.id, delta, err))
		} else if retryErr == nil {
			retryErr = err
		}
	}
	return retryErr, commitErr
}

func RecordExist(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return false, err
}

func shouldUpdateRedis(fromDB bool, err error) bool {
	return common.RedisEnabled && fromDB && err == nil
}
