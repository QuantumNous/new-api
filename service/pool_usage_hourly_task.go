package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"

	"github.com/bytedance/gopkg/util/gopool"
)

// poolUsageHourlyInterval is how often the master node sums pool_request_logs
// into pool_usage_hourly (docs/vendor-pool-pg-contract.md section 5.3).
const poolUsageHourlyInterval = 5 * time.Minute

var (
	poolUsageHourlyOnce    sync.Once
	poolUsageHourlyRunning atomic.Bool
)

// StartPoolUsageHourlyTask sums pool_request_logs into pool_usage_hourly on
// the master node, at start and every five minutes. Until deploy SQL 02d
// creates the table each run does nothing.
func StartPoolUsageHourlyTask() {
	poolUsageHourlyOnce.Do(func() {
		if !common.IsMasterNode {
			return
		}
		gopool.Go(func() {
			ticker := time.NewTicker(poolUsageHourlyInterval)
			defer ticker.Stop()
			runPoolUsageHourlyOnce()
			for range ticker.C {
				runPoolUsageHourlyOnce()
			}
		})
	})
}

// runPoolUsageHourlyOnce runs the summary once. A failure is only logged; the
// next run retries from the same watermark.
func runPoolUsageHourlyOnce() {
	if !poolUsageHourlyRunning.CompareAndSwap(false, true) {
		return
	}
	defer poolUsageHourlyRunning.Store(false)
	ctx := context.Background()
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.LogError(ctx, common.LogText("pool usage hourly summary panicked: %v", recovered))
		}
	}()
	started := time.Now()
	result, err := model.RefreshPoolUsageHourly(started)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("pool usage hourly summary failed: %v", err))
		return
	}
	if result.Skipped == "" && result.Batches > 1 {
		logger.LogInfo(ctx, common.LogText("pool usage hourly summary caught up: from=%s to=%s batches=%d took=%s",
			result.From.Format(time.RFC3339), result.To.Format(time.RFC3339), result.Batches, time.Since(started)))
	}
}
