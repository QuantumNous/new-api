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
		go handlers.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		synctest.Wait()

		var tasksStopped, waitedEmail, waitedRefund, persisted bool
		updaterDone := make(chan struct{})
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
			stopUpdater: func() { close(updaterDone) },
			updaterDone: updaterDone,
			flush: func(ctx context.Context) error {
				assert.NoError(t, ctx.Err())
				assert.True(t, tasksStopped && waitedEmail && waitedRefund)
				select {
				case <-updaterDone:
				default:
					t.Error("flush started before updater was stopped")
				}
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

func TestShutdownAccountingWaitsForSubmittedWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handler, task, email, refund, writer := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
		var startedTasks, startedHandlers, waitingEmail, waitingRefund, stopped, flushed bool
		shutdown := accountingShutdown{
			drainHandlers: func(context.Context) error { startedHandlers = true; <-handler; return nil },
			stopTasks:     func(context.Context) error { startedTasks = true; <-task; return nil },
			waitEmails:    func(context.Context) error { waitingEmail = true; <-email; return nil },
			waitRefunds:   func(context.Context) error { waitingRefund = true; <-refund; return nil },
			stopUpdater:   func() { stopped = true },
			updaterDone:   writer,
			flush:         func(ctx context.Context) error { flushed = true; return ctx.Err() },
		}
		done := make(chan error, 1)
		go func() { done <- shutdownAccounting(shutdown, time.Second, time.Second, time.Second) }()
		synctest.Wait()
		assert.True(t, startedTasks && startedHandlers)
		close(task)
		synctest.Wait()
		assert.False(t, waitingEmail || waitingRefund)
		close(handler)
		synctest.Wait()
		assert.True(t, waitingEmail && waitingRefund && stopped)
		close(writer)
		close(refund)
		synctest.Wait()
		assert.False(t, flushed)
		close(email)
		require.NoError(t, <-done)
		assert.True(t, flushed)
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
	_, err = conn.Write([]byte("GET / HTTP/1.1\r\nHost: localhost\r\n\r\n"))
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
	drain.ServeHTTP(late, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusServiceUnavailable, late.Code)
}
