package maas

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/sync/singleflight"
)

const (
	// DefaultJobStatusCacheTTL is the mandatory short TTL (3s) for P4 job status caching.
	DefaultJobStatusCacheTTL = 3 * time.Second
	// DefaultMemoryStatusCacheMaxEntries bounds the in-memory fallback store.
	DefaultMemoryStatusCacheMaxEntries = 4096
)

// StatusCacheStore abstracts the backing key-value store (Redis or bounded in-memory)
// used by JobStatusCache for short-TTL job status caching.
type StatusCacheStore interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, val []byte, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
}

type memoryStatusCacheEntry struct {
	val       []byte
	expiresAt time.Time
}

// MemoryStatusCacheStore is a bounded, concurrency-safe in-memory StatusCacheStore
// used as a graceful fallback when Redis is disabled or unavailable.
type MemoryStatusCacheStore struct {
	mu         sync.RWMutex
	maxEntries int
	now        func() time.Time
	entries    map[string]memoryStatusCacheEntry
}

// NewMemoryStatusCacheStore constructs a bounded in-memory StatusCacheStore.
func NewMemoryStatusCacheStore(maxEntries int) *MemoryStatusCacheStore {
	if maxEntries <= 0 {
		maxEntries = DefaultMemoryStatusCacheMaxEntries
	}
	return &MemoryStatusCacheStore{
		maxEntries: maxEntries,
		now:        time.Now,
		entries:    make(map[string]memoryStatusCacheEntry),
	}
}

func (m *MemoryStatusCacheStore) currentTime() time.Time {
	if m != nil && m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *MemoryStatusCacheStore) Get(_ context.Context, key string) ([]byte, bool, error) {
	if m == nil {
		return nil, false, nil
	}
	now := m.currentTime()
	m.mu.RLock()
	entry, ok := m.entries[key]
	m.mu.RUnlock()
	if !ok {
		return nil, false, nil
	}
	if !now.Before(entry.expiresAt) {
		m.mu.Lock()
		if cur, exists := m.entries[key]; exists && !now.Before(cur.expiresAt) {
			delete(m.entries, key)
		}
		m.mu.Unlock()
		return nil, false, nil
	}
	out := make([]byte, len(entry.val))
	copy(out, entry.val)
	return out, true, nil
}

func (m *MemoryStatusCacheStore) Set(_ context.Context, key string, val []byte, ttl time.Duration) error {
	if m == nil {
		return nil
	}
	if ttl <= 0 {
		m.mu.Lock()
		delete(m.entries, key)
		m.mu.Unlock()
		return nil
	}

	now := m.currentTime()
	buf := make([]byte, len(val))
	copy(buf, val)

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.entries[key]; !exists && len(m.entries) >= m.maxEntries {
		// Evict expired entries first.
		for k, e := range m.entries {
			if !now.Before(e.expiresAt) {
				delete(m.entries, k)
			}
		}
		// If still at capacity, evict the entry expiring soonest.
		if len(m.entries) >= m.maxEntries {
			var oldestKey string
			var oldestExp time.Time
			first := true
			for k, e := range m.entries {
				if first || e.expiresAt.Before(oldestExp) {
					oldestKey = k
					oldestExp = e.expiresAt
					first = false
				}
			}
			if !first {
				delete(m.entries, oldestKey)
			}
		}
	}

	m.entries[key] = memoryStatusCacheEntry{
		val:       buf,
		expiresAt: now.Add(ttl),
	}
	return nil
}

func (m *MemoryStatusCacheStore) Delete(_ context.Context, key string) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	delete(m.entries, key)
	m.mu.Unlock()
	return nil
}

// JobStatusCache provides short-TTL status caching with singleflight coalescing so
// concurrent job status polls coalesce into a single DB read and zero upstream provider calls.
type JobStatusCache struct {
	mu    sync.RWMutex
	store StatusCacheStore
	ttl   time.Duration
	sf    singleflight.Group
}

// NewJobStatusCache constructs a JobStatusCache with the given store and TTL.
// If store is nil, a bounded MemoryStatusCacheStore is used.
// If ttl <= 0, DefaultJobStatusCacheTTL (3s) is used.
func NewJobStatusCache(store StatusCacheStore, ttl time.Duration) *JobStatusCache {
	if store == nil {
		store = NewMemoryStatusCacheStore(DefaultMemoryStatusCacheMaxEntries)
	}
	if ttl <= 0 {
		ttl = DefaultJobStatusCacheTTL
	}
	return &JobStatusCache{
		store: store,
		ttl:   ttl,
	}
}

func (c *JobStatusCache) getStore() StatusCacheStore {
	c.mu.RLock()
	store := c.store
	c.mu.RUnlock()
	return store
}

func (c *JobStatusCache) setStore(store StatusCacheStore) {
	if store == nil {
		store = NewMemoryStatusCacheStore(DefaultMemoryStatusCacheMaxEntries)
	}
	c.mu.Lock()
	c.store = store
	c.mu.Unlock()
}

func (c *JobStatusCache) getTTL() time.Duration {
	c.mu.RLock()
	ttl := c.ttl
	c.mu.RUnlock()
	if ttl <= 0 {
		return DefaultJobStatusCacheTTL
	}
	return ttl
}

func jobStatusCacheKey(orgID, projectID int64, publicID string) string {
	return fmt.Sprintf("maas:job:status:v1:%d:%d:%s", orgID, projectID, strings.TrimSpace(publicID))
}

func cloneJobView(src *JobView) *JobView {
	if src == nil {
		return nil
	}
	cp := *src
	if src.Assets != nil {
		cp.Assets = make([]OperationAssetView, len(src.Assets))
		copy(cp.Assets, src.Assets)
	}
	return &cp
}

// GetOrLoad returns a cached JobView for (orgID, projectID, publicID) or coalesces
// concurrent cold/expired loads via singleflight into a single loader invocation.
//
// Security invariant: callers MUST authorize the principal against (orgID, projectID, publicID)
// BEFORE calling GetOrLoad. Cache hits must never bypass authorization.
func (c *JobStatusCache) GetOrLoad(
	ctx context.Context,
	orgID, projectID int64,
	publicID string,
	loader func(context.Context) (*JobView, error),
) (*JobView, error) {
	if loader == nil {
		return nil, fmt.Errorf("%w: job status loader is required", ErrInvalidInput)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c == nil {
		return loader(ctx)
	}

	key := jobStatusCacheKey(orgID, projectID, publicID)
	store := c.getStore()
	if store != nil {
		if raw, ok, err := store.Get(ctx, key); err == nil && ok && len(raw) > 0 {
			var cached JobView
			if unmarshalErr := common.Unmarshal(raw, &cached); unmarshalErr == nil && cached.ID != "" {
				return &cached, nil
			}
		}
	}

	ch := c.sf.DoChan(key, func() (any, error) {
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()

		// Re-check store inside singleflight in case a peer populated it right before entry.
		if s := c.getStore(); s != nil {
			if raw, ok, getErr := s.Get(flightCtx, key); getErr == nil && ok && len(raw) > 0 {
				var cached JobView
				if unmarshalErr := common.Unmarshal(raw, &cached); unmarshalErr == nil && cached.ID != "" {
					return &cached, nil
				}
			}
		}

		loaded, loadErr := loader(flightCtx)
		if loadErr != nil || loaded == nil {
			return nil, loadErr
		}

		if s := c.getStore(); s != nil {
			if encoded, marshalErr := common.Marshal(loaded); marshalErr == nil && len(encoded) > 0 {
				_ = s.Set(flightCtx, key, encoded, c.getTTL())
			}
		}
		return loaded, nil
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		view, _ := res.Val.(*JobView)
		return cloneJobView(view), nil
	}
}

// Invalidate removes the cached entry for (orgID, projectID, publicID) and forgets
// any in-flight singleflight key so subsequent reads observe fresh state immediately.
func (c *JobStatusCache) Invalidate(ctx context.Context, orgID, projectID int64, publicID string) {
	if c == nil || orgID <= 0 || projectID <= 0 || strings.TrimSpace(publicID) == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	key := jobStatusCacheKey(orgID, projectID, publicID)
	c.sf.Forget(key)
	if store := c.getStore(); store != nil {
		_ = store.Delete(ctx, key)
	}
}

var (
	defaultJobStatusCacheMu sync.RWMutex
	defaultJobStatusCache   = NewJobStatusCache(
		NewMemoryStatusCacheStore(DefaultMemoryStatusCacheMaxEntries),
		DefaultJobStatusCacheTTL,
	)
)

// SetDefaultJobStatusCacheStore configures the backing store for DefaultJobStatusCache.
// Passing nil resets the store to a bounded in-memory fallback store.
func SetDefaultJobStatusCacheStore(store StatusCacheStore) {
	defaultJobStatusCacheMu.Lock()
	defer defaultJobStatusCacheMu.Unlock()
	if defaultJobStatusCache == nil {
		defaultJobStatusCache = NewJobStatusCache(store, DefaultJobStatusCacheTTL)
		return
	}
	defaultJobStatusCache.setStore(store)
}

// DefaultJobStatusCache returns the process-wide JobStatusCache instance.
func DefaultJobStatusCache() *JobStatusCache {
	defaultJobStatusCacheMu.RLock()
	cache := defaultJobStatusCache
	defaultJobStatusCacheMu.RUnlock()
	return cache
}

// InvalidateJobStatusCache evicts (orgID, projectID, publicID) from DefaultJobStatusCache.
func InvalidateJobStatusCache(ctx context.Context, orgID, projectID int64, publicID string) {
	DefaultJobStatusCache().Invalidate(ctx, orgID, projectID, publicID)
}
