package maas

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type failingStatusCacheStore struct {
	getErr error
	setErr error
	delErr error
}

func (f failingStatusCacheStore) Get(_ context.Context, _ string) ([]byte, bool, error) {
	return nil, false, f.getErr
}

func (f failingStatusCacheStore) Set(_ context.Context, _ string, _ []byte, _ time.Duration) error {
	return f.setErr
}

func (f failingStatusCacheStore) Delete(_ context.Context, _ string) error {
	return f.delErr
}

func TestJobStatusCache_SingleflightCoalescesConcurrentPolls(t *testing.T) {
	cache := NewJobStatusCache(NewMemoryStatusCacheStore(64), DefaultJobStatusCacheTTL)
	ctx := context.Background()

	var loadCount atomic.Int32
	gate := make(chan struct{})
	loaderStarted := make(chan struct{}, 1)

	const callers = 20
	results := make([]*JobView, callers)
	errs := make([]error, callers)

	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			view, err := cache.GetOrLoad(ctx, 10, 20, "op_video_001", func(_ context.Context) (*JobView, error) {
				loadCount.Add(1)
				select {
				case loaderStarted <- struct{}{}:
				default:
				}
				<-gate
				return &JobView{
					ID:             "op_video_001",
					OperationID:    1001,
					OrganizationID: 10,
					ProjectID:      20,
					ExecutionState: ExecStateRunning,
					Version:        3,
				}, nil
			})
			results[i] = view
			errs[i] = err
		})
	}

	<-loaderStarted
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()

	assert.Equal(t, int32(1), loadCount.Load(), "20 concurrent cold polls must coalesce into 1 loader call")
	for i := range callers {
		require.NoError(t, errs[i])
		require.NotNil(t, results[i])
		assert.Equal(t, "op_video_001", results[i].ID)
		assert.Equal(t, int64(3), results[i].Version)
	}

	// Subsequent warm call hits cache with 0 additional loader invocations.
	warm, err := cache.GetOrLoad(ctx, 10, 20, "op_video_001", func(_ context.Context) (*JobView, error) {
		loadCount.Add(1)
		return nil, errors.New("should not be called on cache hit")
	})
	require.NoError(t, err)
	require.NotNil(t, warm)
	assert.Equal(t, int32(1), loadCount.Load())
}

func TestJobStatusCache_TTLExpirationRefreshes(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	store := NewMemoryStatusCacheStore(64)
	store.now = func() time.Time { return now }
	cache := NewJobStatusCache(store, 3*time.Second)
	ctx := context.Background()

	var version atomic.Int64
	loader := func(_ context.Context) (*JobView, error) {
		v := version.Add(1)
		return &JobView{
			ID:             "op_video_ttl",
			OrganizationID: 1,
			ProjectID:      2,
			ExecutionState: ExecStateQueued,
			Version:        v,
		}, nil
	}

	first, err := cache.GetOrLoad(ctx, 1, 2, "op_video_ttl", loader)
	require.NoError(t, err)
	assert.Equal(t, int64(1), first.Version)

	// Within TTL: returns cached version 1.
	now = now.Add(2 * time.Second)
	second, err := cache.GetOrLoad(ctx, 1, 2, "op_video_ttl", loader)
	require.NoError(t, err)
	assert.Equal(t, int64(1), second.Version)

	// Past TTL: refreshes from loader and returns version 2.
	now = now.Add(2 * time.Second)
	third, err := cache.GetOrLoad(ctx, 1, 2, "op_video_ttl", loader)
	require.NoError(t, err)
	assert.Equal(t, int64(2), third.Version)
}

func TestJobStatusCache_InvalidateClearsImmediatelyAndTenantIsolated(t *testing.T) {
	cache := NewJobStatusCache(NewMemoryStatusCacheStore(64), DefaultJobStatusCacheTTL)
	ctx := context.Background()

	var calls atomic.Int32
	v1, err := cache.GetOrLoad(ctx, 1, 10, "op_shared_id", func(_ context.Context) (*JobView, error) {
		calls.Add(1)
		return &JobView{ID: "op_shared_id", OrganizationID: 1, ProjectID: 10, Version: 1}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), v1.Version)

	// Different tenant/project must not collide with org 1 / project 10.
	otherTenant, err := cache.GetOrLoad(ctx, 2, 10, "op_shared_id", func(_ context.Context) (*JobView, error) {
		calls.Add(1)
		return &JobView{ID: "op_shared_id", OrganizationID: 2, ProjectID: 10, Version: 99}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, int64(99), otherTenant.Version)
	assert.Equal(t, int32(2), calls.Load())

	// Invalidate org 1 / project 10 immediately forces a reload.
	cache.Invalidate(ctx, 1, 10, "op_shared_id")
	v2, err := cache.GetOrLoad(ctx, 1, 10, "op_shared_id", func(_ context.Context) (*JobView, error) {
		calls.Add(1)
		return &JobView{ID: "op_shared_id", OrganizationID: 1, ProjectID: 10, Version: 2}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), v2.Version)
	assert.Equal(t, int32(3), calls.Load())
}

func TestJobStatusCache_StoreErrorsAndNilErrorsDegradeGracefully(t *testing.T) {
	storeErr := errors.New("redis connection refused")
	cache := NewJobStatusCache(failingStatusCacheStore{
		getErr: storeErr,
		setErr: storeErr,
		delErr: storeErr,
	}, DefaultJobStatusCacheTTL)
	ctx := context.Background()

	// Store errors degrade smoothly to direct loader.
	view, err := cache.GetOrLoad(ctx, 5, 6, "op_degrade", func(_ context.Context) (*JobView, error) {
		return &JobView{ID: "op_degrade", OrganizationID: 5, ProjectID: 6, Version: 4}, nil
	})
	require.NoError(t, err)
	require.NotNil(t, view)
	assert.Equal(t, int64(4), view.Version)
	cache.Invalidate(ctx, 5, 6, "op_degrade")

	// Never caches nil or loader error.
	memCache := NewJobStatusCache(NewMemoryStatusCacheStore(64), DefaultJobStatusCacheTTL)
	_, err = memCache.GetOrLoad(ctx, 5, 6, "op_err", func(_ context.Context) (*JobView, error) {
		return nil, ErrNotFound
	})
	require.ErrorIs(t, err, ErrNotFound)

	nilView, err := memCache.GetOrLoad(ctx, 5, 6, "op_err", func(_ context.Context) (*JobView, error) {
		return nil, nil
	})
	require.NoError(t, err)
	assert.Nil(t, nilView)

	okView, err := memCache.GetOrLoad(ctx, 5, 6, "op_err", func(_ context.Context) (*JobView, error) {
		return &JobView{ID: "op_err", OrganizationID: 5, ProjectID: 6, Version: 7}, nil
	})
	require.NoError(t, err)
	require.NotNil(t, okView)
	assert.Equal(t, int64(7), okView.Version)
}

func TestMemoryStatusCacheStore_BoundedEvictionAndDefaultStoreSetter(t *testing.T) {
	store := NewMemoryStatusCacheStore(2)
	ctx := context.Background()
	require.NoError(t, store.Set(ctx, "k1", []byte("v1"), 1*time.Second))
	require.NoError(t, store.Set(ctx, "k2", []byte("v2"), 5*time.Second))
	require.NoError(t, store.Set(ctx, "k3", []byte("v3"), 10*time.Second))

	// k1 had the earliest expiry so it must be evicted when capacity=2 is reached.
	_, ok1, err := store.Get(ctx, "k1")
	require.NoError(t, err)
	assert.False(t, ok1)

	v2, ok2, err := store.Get(ctx, "k2")
	require.NoError(t, err)
	assert.True(t, ok2)
	assert.Equal(t, []byte("v2"), v2)

	v3, ok3, err := store.Get(ctx, "k3")
	require.NoError(t, err)
	assert.True(t, ok3)
	assert.Equal(t, []byte("v3"), v3)

	// Default store setter with nil resets cleanly to memory store.
	t.Cleanup(func() { SetDefaultJobStatusCacheStore(nil) })
	SetDefaultJobStatusCacheStore(nil)
	require.NotNil(t, DefaultJobStatusCache())
	InvalidateJobStatusCache(ctx, 1, 2, "op_default")
}

func TestJobStatusCache_CallerCancelDoesNotPoisonPeer(t *testing.T) {
	cache := NewJobStatusCache(NewMemoryStatusCacheStore(64), DefaultJobStatusCacheTTL)

	var loadCount atomic.Int32
	loaderStarted := make(chan struct{}, 1)
	gate := make(chan struct{})

	loader := func(loaderCtx context.Context) (*JobView, error) {
		loadCount.Add(1)
		select {
		case loaderStarted <- struct{}{}:
		default:
		}
		select {
		case <-gate:
		case <-loaderCtx.Done():
			return nil, loaderCtx.Err()
		}
		return &JobView{
			ID:             "op_video_cancel_iso",
			OrganizationID: 10,
			ProjectID:      20,
			ExecutionState: ExecStateRunning,
			Version:        5,
		}, nil
	}

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()

	errACh := make(chan error, 1)
	go func() {
		_, err := cache.GetOrLoad(ctxA, 10, 20, "op_video_cancel_iso", loader)
		errACh <- err
	}()

	<-loaderStarted

	type resB struct {
		view *JobView
		err  error
	}
	resBCh := make(chan resB, 1)
	go func() {
		v, err := cache.GetOrLoad(context.Background(), 10, 20, "op_video_cancel_iso", loader)
		resBCh <- resB{view: v, err: err}
	}()

	// Give caller B a moment to attach to the in-flight singleflight call.
	time.Sleep(20 * time.Millisecond)

	// Cancel caller A: caller A must return context.Canceled without cancelling the flight.
	cancelA()
	select {
	case errA := <-errACh:
		require.ErrorIs(t, errA, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("caller A did not return promptly after context cancellation")
	}

	// Release loader: caller B must succeed with the loaded view and only 1 loader call.
	close(gate)
	select {
	case rb := <-resBCh:
		require.NoError(t, rb.err)
		require.NotNil(t, rb.view)
		assert.Equal(t, "op_video_cancel_iso", rb.view.ID)
		assert.Equal(t, int64(5), rb.view.Version)
	case <-time.After(time.Second):
		t.Fatal("caller B did not receive result")
	}
	assert.Equal(t, int32(1), loadCount.Load())
}
