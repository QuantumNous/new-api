package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShutdownAccountingReservesPersistenceAfterDrainTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		handlers := &httpAccountingDrain{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			assert.NoError(t, http.NewResponseController(w).Flush())
			<-release
		})}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		go handlers.ServeHTTP(httptest.NewRecorder(), req)
		synctest.Wait()

		var tasksStopped, waitedEmail, waitedRefund, persisted bool
		dbFailure := errors.New("database unavailable")
		shutdown := accountingShutdown{
			drainHandlers: handlers.Drain,
			stopTasks: func(ctx context.Context) error {
				tasksStopped = true
				return ctx.Err()
			},
			waitEmails: func(ctx context.Context) error {
				waitedEmail = true
				return ctx.Err()
			},
			waitRefunds: func(ctx context.Context) error {
				waitedRefund = true
				return ctx.Err()
			},
			flush: func(ctx context.Context) error {
				assert.NoError(t, ctx.Err())
				assert.True(t, tasksStopped && waitedEmail && waitedRefund)
				persisted = true
				return dbFailure
			},
		}
		err := shutdownAccounting(shutdown, time.Second, time.Second, time.Second)
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.ErrorIs(t, err, dbFailure)
		assert.NotContains(t, err.Error(), "system tasks")
		assert.NotContains(t, err.Error(), "account emails")
		assert.NotContains(t, err.Error(), "billing refunds")
		assert.True(t, persisted)
		close(release)
		require.NoError(t, handlers.Drain(t.Context()))
		expired, cancel := context.WithCancel(t.Context())
		cancel()
		require.NoError(t, handlers.Drain(expired))
	})
}

func TestShutdownAccountingWaitsForStreamSettlement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release, refund := make(chan struct{}), make(chan struct{})
		var settled, refunded, flushed bool
		handlers := &httpAccountingDrain{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			<-r.Context().Done()
			<-release
			settled = true
		})}
		ctx, disconnect := context.WithCancel(t.Context())
		defer disconnect()
		go handlers.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "GET", "/", nil))
		synctest.Wait()
		disconnect()
		shutdown := accountingShutdown{
			drainHandlers: handlers.Drain,
			stopTasks:     func(context.Context) error { return nil },
			waitEmails:    func(context.Context) error { return nil },
			waitRefunds: func(context.Context) error {
				assert.True(t, settled)
				<-refund
				refunded = true
				return nil
			},
			flush: func(context.Context) error { flushed = true; return nil },
		}
		done := make(chan error, 1)
		go func() { done <- shutdownAccounting(shutdown, time.Second, time.Second, time.Second) }()
		synctest.Wait()
		close(release)
		synctest.Wait()
		assert.False(t, flushed)
		close(refund)
		require.NoError(t, <-done)
		assert.True(t, settled && refunded && flushed)
	})
}

func TestHTTPAccountingDrainJoinsHijackedSettlement(t *testing.T) {
	hijacked, disconnected, release, settled := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	drain := &httpAccountingDrain{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		close(hijacked)
		_, _ = conn.Read(make([]byte, 1))
		close(disconnected)
		<-release // Usage settlement can continue after the socket has closed.
		close(settled)
	})}
	srv := httptest.NewUnstartedServer(drain)
	srv.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
		return context.WithValue(ctx, httpConnectionContextKey{}, conn)
	}
	srv.Start()
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }); srv.Close() })
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	_, err = conn.Write([]byte("GET / HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	select {
	case <-hijacked:
	case <-ctx.Done():
		t.Fatal("handler did not hijack the connection")
	}
	require.NoError(t, srv.Config.Shutdown(ctx)) // net/http does not join this handler.
	done := make(chan error, 1)
	go func() { done <- drain.Drain(ctx) }()
	select {
	case <-disconnected:
	case <-ctx.Done():
		t.Fatal("drain did not close the hijacked socket")
	}
	select {
	case err := <-done:
		t.Fatalf("drain returned before settlement: %v", err)
	default:
	}
	releaseOnce.Do(func() { close(release) })
	require.NoError(t, <-done)
	select {
	case <-settled:
	default:
		t.Fatal("settlement did not finish")
	}
	late := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Upgrade", "websocket")
	drain.ServeHTTP(late, req)
	assert.Equal(t, http.StatusServiceUnavailable, late.Code)
}

func TestDashboardSaveDoesNotBlockShutdownWhenWriterIsStuck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		assert.False(t, finishWithin(func() { <-release }, dashboardSaveTimeout))
		close(release)
		assert.True(t, finishWithin(func() {}, dashboardSaveTimeout))
	})
}
