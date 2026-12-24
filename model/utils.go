package model

import (
	"context"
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
)

// The periodic writer and the final flush run on the same goroutine. A stop
// request lets any in-flight SQL finish before taking the last snapshot.
func InitBatchUpdater() func(context.Context) error {
	stop := make(chan context.Context, 1)
	done := make(chan error, 1)
	ticker := time.NewTicker(time.Duration(max(1, common.BatchUpdateInterval)) * time.Second)
	gopool.Go(func() {
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := batchUpdate(); err != nil {
					common.SysError(common.LogText("batch update failed: %v", err))
				}
			case ctx := <-stop:
				// Only confirmed failures rejoin the queue. Give them one
				// last attempt before the in-memory queue disappears.
				err := flushBatch(ctx)
				if err != nil && ctx.Err() == nil {
					// Keep the first error visible even if the retry has no work
					// (for example after an unconfirmed commit).
					err = errors.Join(err, flushBatch(ctx))
				}
				done <- err
				return
			}
		}
	})
	return func(ctx context.Context) error {
		stop <- ctx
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

func batchUpdate() error { return flushBatch(context.Background()) }

// The single writer detaches the queue in constant time. Producers never
// wait for SQL. Quota reminders can still see outstanding wallet changes.
func flushBatch(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	batchUpdateMu.Lock()
	if len(batchUpdateStores) == 0 {
		batchUpdateMu.Unlock()
		return nil
	}
	rows := batchUpdateStores
	writingBatch = rows
	batchUpdateStores = make(map[batchRow]batchDelta)
	batchUpdateMu.Unlock()

	var firstErr error
	db := DB.WithContext(ctx)
	for row, delta := range rows {
		// A failed statement rolls back only this row. Once COMMIT was sent
		// its outcome can be unknown, so replaying the delta risks billing twice.
		committing := false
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
			committing = err == nil
			return err
		})
		batchUpdateMu.Lock()
		delete(rows, row)
		if len(rows) == 0 {
			writingBatch = nil
		}
		if err != nil && !committing {
			mergeBatchDelta(row, delta)
		}
		batchUpdateMu.Unlock()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if committing {
				common.SysError(common.LogText("batch commit outcome unknown: type=%d id=%d delta=%v error=%v", row.kind, row.id, delta, err))
			}
		}
	}
	return firstErr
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
