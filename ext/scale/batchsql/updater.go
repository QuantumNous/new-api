package batchsql

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const (
	defaultShardCount = 64
	defaultChunkSize  = 500
	defaultWorkers    = 8
)

type shardBucket struct {
	mu     sync.Mutex
	stores [model.BatchUpdateTypeCount]map[int]int
}

// Updater accumulates quota deltas across 64 sharded maps and flushes them in
// sorted, multi-row SQL batches (PostgreSQL VALUES / MySQL CASE WHEN / SQLite tx).
type Updater struct {
	shards    [defaultShardCount]shardBucket
	chunkSize int
	workers   int
	interval  time.Duration

	stopCh chan struct{}
	doneCh chan struct{}
	once   sync.Once
}

func NewUpdater(interval time.Duration) *Updater {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	u := &Updater{
		chunkSize: defaultChunkSize,
		workers:   defaultWorkers,
		interval:  interval,
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}
	for i := range defaultShardCount {
		for t := range model.BatchUpdateTypeCount {
			u.shards[i].stores[t] = make(map[int]int)
		}
	}
	return u
}

// Start launches the periodic background flusher.
func (u *Updater) Start() {
	go func() {
		defer close(u.doneCh)
		ticker := time.NewTicker(u.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				u.Flush(model.DB)
			case <-u.stopCh:
				u.Flush(model.DB)
				return
			}
		}
	}()
}

// Shutdown stops the background ticker and synchronously drains all pending deltas.
func (u *Updater) Shutdown(ctx context.Context) error {
	u.once.Do(func() {
		close(u.stopCh)
	})
	select {
	case <-u.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Record adds a delta into the target ID's shard with overflow saturation.
func (u *Updater) Record(type_ int, id int, value int) bool {
	if type_ < 0 || type_ >= model.BatchUpdateTypeCount || value == 0 {
		return true
	}
	idx := id % defaultShardCount
	if idx < 0 {
		idx = -idx
	}
	b := &u.shards[idx]
	b.mu.Lock()
	old := b.stores[type_][id]
	sum := old + value
	if (value > 0 && sum < old) || (value < 0 && sum > old) {
		common.SysError(common.LogText("scale batch update overflow: type=%d id=%d old=%d value=%d", type_, id, old, value))
		if value > 0 {
			sum = math.MaxInt
		} else {
			sum = math.MinInt
		}
	}
	b.stores[type_][id] = sum
	b.mu.Unlock()
	return true
}

// Flush swaps all 64 shards in O(1) per shard and applies batched SQL updates.
func (u *Updater) Flush(db *gorm.DB) {
	if db == nil {
		return
	}
	merged := make([]map[int]int, model.BatchUpdateTypeCount)
	for t := range model.BatchUpdateTypeCount {
		merged[t] = make(map[int]int)
	}
	hasData := false
	for i := range defaultShardCount {
		b := &u.shards[i]
		b.mu.Lock()
		for t := range model.BatchUpdateTypeCount {
			if len(b.stores[t]) == 0 {
				continue
			}
			hasData = true
			for id, delta := range b.stores[t] {
				merged[t][id] += delta
			}
			b.stores[t] = make(map[int]int)
		}
		b.mu.Unlock()
	}
	if !hasData {
		return
	}
	u.FlushStores(db, merged)
}

// FlushStores persists pre-merged batch maps using multi-row SQL and a bounded worker pool.
func (u *Updater) FlushStores(db *gorm.DB, stores []map[int]int) bool {
	if db == nil || len(stores) < model.BatchUpdateTypeCount {
		return false
	}
	now := common.GetTimestamp()
	dbType := common.MainDatabaseType()

	type task struct {
		fn func() error
	}
	var tasks []task

	// 1. Token quota updates (sorted by ID to prevent lock deadlocks).
	if tokenStore := stores[model.BatchUpdateTypeTokenQuota]; len(tokenStore) > 0 {
		ids := sortedKeys(tokenStore)
		for start := 0; start < len(ids); start += u.chunkSize {
			chunk := ids[start:min(start+u.chunkSize, len(ids))]
			tasks = append(tasks, task{fn: func() error {
				return flushTokenChunk(db, dbType, chunk, tokenStore, now)
			}})
		}
	}

	// 2. Channel used_quota updates.
	if channelStore := stores[model.BatchUpdateTypeChannelUsedQuota]; len(channelStore) > 0 {
		ids := sortedKeys(channelStore)
		for start := 0; start < len(ids); start += u.chunkSize {
			chunk := ids[start:min(start+u.chunkSize, len(ids))]
			tasks = append(tasks, task{fn: func() error {
				return flushChannelChunk(db, dbType, chunk, channelStore)
			}})
		}
	}

	// 3. Combined user quota / used_quota / request_count updates.
	userQuota := stores[model.BatchUpdateTypeUserQuota]
	usedQuota := stores[model.BatchUpdateTypeUsedQuota]
	reqCount := stores[model.BatchUpdateTypeRequestCount]
	userIDSet := make(map[int]struct{}, len(userQuota)+len(usedQuota)+len(reqCount))
	for id := range userQuota {
		userIDSet[id] = struct{}{}
	}
	for id := range usedQuota {
		userIDSet[id] = struct{}{}
	}
	for id := range reqCount {
		userIDSet[id] = struct{}{}
	}
	if len(userIDSet) > 0 {
		ids := make([]int, 0, len(userIDSet))
		for id := range userIDSet {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for start := 0; start < len(ids); start += u.chunkSize {
			chunk := ids[start:min(start+u.chunkSize, len(ids))]
			tasks = append(tasks, task{fn: func() error {
				return flushUserChunk(db, dbType, chunk, userQuota, usedQuota, reqCount)
			}})
		}
	}

	if len(tasks) == 0 {
		return true
	}

	// SQLite serializes writes; run sequentially on SQLite, bounded worker pool on PG/MySQL.
	workerCount := u.workers
	if dbType == common.DatabaseTypeSQLite || len(tasks) == 1 {
		workerCount = 1
	} else {
		workerCount = min(workerCount, len(tasks))
	}

	ch := make(chan task, len(tasks))
	for _, t := range tasks {
		ch <- t
	}
	close(ch)

	var wg sync.WaitGroup
	for range workerCount {
		wg.Go(func() {
			for t := range ch {
				if err := t.fn(); err != nil {
					common.SysError(common.LogText("scale batchsql flush error: %v", err))
				}
			}
		})
	}
	wg.Wait()
	return true
}

func sortedKeys(m map[int]int) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func flushUserChunk(db *gorm.DB, dbType common.DatabaseType, ids []int, quotaMap, usedMap, reqMap map[int]int) error {
	switch dbType {
	case common.DatabaseTypePostgreSQL:
		var sb strings.Builder
		sb.WriteString("UPDATE users AS u SET quota = u.quota + v.dq, used_quota = u.used_quota + v.du, request_count = u.request_count + v.dr FROM (VALUES ")
		args := make([]any, 0, len(ids)*4)
		for i, id := range ids {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?::int,?::bigint,?::bigint,?::bigint)")
			args = append(args, id, int64(quotaMap[id]), int64(usedMap[id]), int64(reqMap[id]))
		}
		sb.WriteString(") AS v(id, dq, du, dr) WHERE u.id = v.id")
		return db.Exec(sb.String(), args...).Error

	case common.DatabaseTypeMySQL:
		var qCase, uCase, rCase, inList strings.Builder
		args := make([]any, 0, len(ids)*7)
		for i, id := range ids {
			qCase.WriteString(" WHEN ? THEN ?")
			args = append(args, id, int64(quotaMap[id]))
			if i > 0 {
				inList.WriteByte(',')
			}
			inList.WriteByte('?')
		}
		for _, id := range ids {
			uCase.WriteString(" WHEN ? THEN ?")
			args = append(args, id, int64(usedMap[id]))
		}
		for _, id := range ids {
			rCase.WriteString(" WHEN ? THEN ?")
			args = append(args, id, int64(reqMap[id]))
		}
		for _, id := range ids {
			args = append(args, id)
		}
		query := fmt.Sprintf(
			"UPDATE users SET quota = quota + CASE id%s ELSE 0 END, used_quota = used_quota + CASE id%s ELSE 0 END, request_count = request_count + CASE id%s ELSE 0 END WHERE id IN (%s)",
			qCase.String(), uCase.String(), rCase.String(), inList.String(),
		)
		return db.Exec(query, args...).Error

	default:
		return db.Transaction(func(tx *gorm.DB) error {
			for _, id := range ids {
				if err := tx.Model(&model.User{}).Where("id = ?", id).Updates(map[string]any{
					"quota":         gorm.Expr("quota + ?", quotaMap[id]),
					"used_quota":    gorm.Expr("used_quota + ?", usedMap[id]),
					"request_count": gorm.Expr("request_count + ?", reqMap[id]),
				}).Error; err != nil {
					return err
				}
			}
			return nil
		})
	}
}

func flushTokenChunk(db *gorm.DB, dbType common.DatabaseType, ids []int, deltaMap map[int]int, now int64) error {
	switch dbType {
	case common.DatabaseTypePostgreSQL:
		var sb strings.Builder
		sb.WriteString("UPDATE tokens AS t SET remain_quota = t.remain_quota + v.dq, used_quota = t.used_quota - v.dq, accessed_time = ? FROM (VALUES ")
		args := make([]any, 0, 1+len(ids)*2)
		args = append(args, now)
		for i, id := range ids {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?::int,?::bigint)")
			args = append(args, id, int64(deltaMap[id]))
		}
		sb.WriteString(") AS v(id, dq) WHERE t.id = v.id")
		return db.Exec(sb.String(), args...).Error

	case common.DatabaseTypeMySQL:
		var rCase, uCase, inList strings.Builder
		args := make([]any, 0, 1+len(ids)*5)
		for i, id := range ids {
			rCase.WriteString(" WHEN ? THEN ?")
			args = append(args, id, int64(deltaMap[id]))
			if i > 0 {
				inList.WriteByte(',')
			}
			inList.WriteByte('?')
		}
		for _, id := range ids {
			uCase.WriteString(" WHEN ? THEN ?")
			args = append(args, id, int64(deltaMap[id]))
		}
		args = append(args, now)
		for _, id := range ids {
			args = append(args, id)
		}
		query := fmt.Sprintf(
			"UPDATE tokens SET remain_quota = remain_quota + CASE id%s ELSE 0 END, used_quota = used_quota - CASE id%s ELSE 0 END, accessed_time = ? WHERE id IN (%s)",
			rCase.String(), uCase.String(), inList.String(),
		)
		return db.Exec(query, args...).Error

	default:
		return db.Transaction(func(tx *gorm.DB) error {
			for _, id := range ids {
				if err := tx.Model(&model.Token{}).Where("id = ?", id).Updates(map[string]any{
					"remain_quota":  gorm.Expr("remain_quota + ?", deltaMap[id]),
					"used_quota":    gorm.Expr("used_quota - ?", deltaMap[id]),
					"accessed_time": now,
				}).Error; err != nil {
					return err
				}
			}
			return nil
		})
	}
}

func flushChannelChunk(db *gorm.DB, dbType common.DatabaseType, ids []int, deltaMap map[int]int) error {
	switch dbType {
	case common.DatabaseTypePostgreSQL:
		var sb strings.Builder
		sb.WriteString("UPDATE channels AS c SET used_quota = c.used_quota + v.dq FROM (VALUES ")
		args := make([]any, 0, len(ids)*2)
		for i, id := range ids {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?::int,?::bigint)")
			args = append(args, id, int64(deltaMap[id]))
		}
		sb.WriteString(") AS v(id, dq) WHERE c.id = v.id")
		return db.Exec(sb.String(), args...).Error

	case common.DatabaseTypeMySQL:
		var cCase, inList strings.Builder
		args := make([]any, 0, len(ids)*3)
		for i, id := range ids {
			cCase.WriteString(" WHEN ? THEN ?")
			args = append(args, id, int64(deltaMap[id]))
			if i > 0 {
				inList.WriteByte(',')
			}
			inList.WriteByte('?')
		}
		for _, id := range ids {
			args = append(args, id)
		}
		query := fmt.Sprintf(
			"UPDATE channels SET used_quota = used_quota + CASE id%s ELSE 0 END WHERE id IN (%s)",
			cCase.String(), inList.String(),
		)
		return db.Exec(query, args...).Error

	default:
		return db.Transaction(func(tx *gorm.DB) error {
			for _, id := range ids {
				if err := tx.Model(&model.Channel{}).Where("id = ?", id).
					Update("used_quota", gorm.Expr("used_quota + ?", deltaMap[id])).Error; err != nil {
					return err
				}
			}
			return nil
		})
	}
}
