package middleware

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// heldRequests runs requests through a router whose handler waits until the
// test resolves each one as a success or a failure.
type heldRequests struct {
	mu      sync.Mutex
	entered map[string]chan struct{}
	outcome map[string]chan bool
	done    map[string]chan int
	router  *gin.Engine
}

func newHeldRequests(handler gin.HandlerFunc) *heldRequests {
	h := &heldRequests{entered: map[string]chan struct{}{}, outcome: map[string]chan bool{}, done: map[string]chan int{}}
	h.router = gin.New()
	h.router.GET("/:name", handler, func(c *gin.Context) {
		h.mu.Lock()
		entered, outcome := h.entered[c.Param("name")], h.outcome[c.Param("name")]
		h.mu.Unlock()
		status := relaycommon.NewStreamStatus()
		if outcome != nil {
			close(entered)
			if !<-outcome {
				status.MarkFailed("server_error", "", 0)
			}
		}
		if !status.ResponseFailed() {
			status.MarkCompleted()
		}
		common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
		c.Status(http.StatusOK)
	})
	return h
}

// start sends a request that stays in flight until finish is called and
// returns once the request has been admitted.
func (h *heldRequests) start(t *testing.T, name string) {
	t.Helper()
	h.mu.Lock()
	h.entered[name], h.outcome[name], h.done[name] = make(chan struct{}), make(chan bool, 1), make(chan int, 1)
	entered, done := h.entered[name], h.done[name]
	h.mu.Unlock()
	go func() { done <- performRateLimitRequest(h.router, "/"+name, "127.0.0.1:1000").Code }()
	select {
	case <-entered:
	case code := <-done:
		t.Fatalf("request %s was not admitted: %d", name, code)
	}
}

func (h *heldRequests) finish(name string, success bool) int {
	h.mu.Lock()
	outcome, done := h.outcome[name], h.done[name]
	h.mu.Unlock()
	outcome <- success
	return <-done
}

// A success that completes after its own hold aged out of the window must not
// push out another request's live hold or a counted success.
func TestModelRedisRateLimitLateSuccessKeepsLiveReservations(t *testing.T) {
	require.NoError(t, i18n.Init())
	useRateLimitMiniRedis(t)
	subject := strconv.Itoa(7300000 + int(modelRateLimitTestUsers.Add(1)))
	h := newHeldRequests(redisRateLimitHandler(subject, 1, 0, 2))

	h.start(t, "a")
	time.Sleep(1100 * time.Millisecond) // a's hold leaves the 1 s window
	h.start(t, "b")
	h.start(t, "c")
	assert.Equal(t, http.StatusOK, h.finish("a", true))
	assert.Equal(t, http.StatusOK, h.finish("c", false))
	// a's success and b's hold fill the limit of 2.
	assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(h.router, "/d", "127.0.0.1:1000").Code)
	assert.Equal(t, http.StatusOK, h.finish("b", true))
}

// The window is judged by the Redis server clock, the one clock every
// instance shares, not by each instance's own clock.
func TestModelRedisRateLimitUsesRedisServerClock(t *testing.T) {
	require.NoError(t, i18n.Init())
	redisServer, _ := useRateLimitMiniRedis(t)
	subject := strconv.Itoa(7300000 + int(modelRateLimitTestUsers.Add(1)))
	h := newHeldRequests(redisRateLimitHandler(subject, 60, 0, 1))

	redisNow := time.Now().Add(-10 * time.Minute)
	redisServer.SetTime(redisNow)
	require.Equal(t, http.StatusOK, performRateLimitRequest(h.router, "/a", "127.0.0.1:1000").Code)
	assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(h.router, "/b", "127.0.0.1:1000").Code)
	redisServer.SetTime(redisNow.Add(61 * time.Second))
	assert.Equal(t, http.StatusOK, performRateLimitRequest(h.router, "/c", "127.0.0.1:1000").Code,
		"the success left the window by the Redis clock")
}

// dropReplyProxy forwards Redis traffic and, when armed, drops the reply to
// the next EVAL after Redis has run it, closing the connection as a network
// fault would. go-redis then retries the EVAL on a new connection.
type dropReplyProxy struct {
	target string
	armed  atomic.Bool
	drops  atomic.Int64
}

func startDropReplyProxy(t *testing.T, target string) (*dropReplyProxy, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	p := &dropReplyProxy{target: target}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(conn)
		}
	}()
	return p, ln.Addr().String()
}

func (p *dropReplyProxy) serve(client net.Conn) {
	defer client.Close()
	server, err := net.Dial("tcp", p.target)
	if err != nil {
		return
	}
	defer server.Close()
	fromClient, fromServer := bufio.NewReader(client), bufio.NewReader(server)
	for {
		var cmd bytes.Buffer
		if err := copyRESP(&cmd, fromClient); err != nil {
			return
		}
		if _, err := server.Write(cmd.Bytes()); err != nil {
			return
		}
		var reply bytes.Buffer
		if err := copyRESP(&reply, fromServer); err != nil {
			return
		}
		if strings.Contains(strings.ToUpper(cmd.String()), "EVAL") && p.armed.CompareAndSwap(true, false) {
			p.drops.Add(1)
			return
		}
		if _, err := client.Write(reply.Bytes()); err != nil {
			return
		}
	}
}

// copyRESP copies one RESP value from r to w.
func copyRESP(w *bytes.Buffer, r *bufio.Reader) error {
	line, err := r.ReadString('\n')
	if err != nil {
		return err
	}
	w.WriteString(line)
	if len(line) < 3 {
		return fmt.Errorf("short RESP line %q", line)
	}
	n, _ := strconv.Atoi(strings.TrimSpace(line[1:]))
	switch line[0] {
	case '$':
		if n >= 0 {
			if _, err := io.CopyN(w, r, int64(n)+2); err != nil {
				return err
			}
		}
	case '*':
		for i := 0; i < n; i++ {
			if err := copyRESP(w, r); err != nil {
				return err
			}
		}
	}
	return nil
}

// A lost admission reply makes go-redis run the admission EVAL again. The
// replay must return the first outcome instead of taking a second slot or
// counting the request against its own hold.
func TestModelRedisRateLimitAdmissionReplayIsIdempotent(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, limit := range []int{1, 2} {
		t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
			redisServer, _ := useRateLimitMiniRedis(t)
			proxy, addr := startDropReplyProxy(t, redisServer.Addr())
			client := redis.NewClient(&redis.Options{Addr: addr})
			t.Cleanup(func() { _ = client.Close() })
			common.RDB = client
			subject := strconv.Itoa(7300000 + int(modelRateLimitTestUsers.Add(1)))
			h := newHeldRequests(redisRateLimitHandler(subject, 60, 0, limit))

			proxy.armed.Store(true)
			h.start(t, "replayed")
			require.EqualValues(t, 1, proxy.drops.Load(), "the admission reply was dropped")
			assert.Equal(t, http.StatusOK, h.finish("replayed", false))
			for i := 0; i < limit; i++ {
				assert.Equal(t, http.StatusOK, performRateLimitRequest(h.router, fmt.Sprintf("/ok%d", i), "127.0.0.1:1000").Code,
					"the failed request left no hold behind")
			}
			assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(h.router, "/over", "127.0.0.1:1000").Code)
		})
	}
}

// A completion that Redis never applies leaves the hold in place until it
// leaves the window, so the failure must at least be logged.
func TestModelRedisRateLimitLogsCompletionErrors(t *testing.T) {
	require.NoError(t, i18n.Init())
	redisServer, _ := useRateLimitMiniRedis(t)
	var logs bytes.Buffer
	common.LogWriterMu.Lock()
	previous := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &logs
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = previous
		common.LogWriterMu.Unlock()
	})
	subject := strconv.Itoa(7300000 + int(modelRateLimitTestUsers.Add(1)))
	h := newHeldRequests(redisRateLimitHandler(subject, 60, 0, 1))

	h.start(t, "a")
	redisServer.Close()
	assert.Equal(t, http.StatusOK, h.finish("a", true))
	common.LogWriterMu.RLock()
	logged := logs.String()
	common.LogWriterMu.RUnlock()
	assert.Contains(t, logged, "success limit")
	assert.Contains(t, logged, "rateLimit:MRRLS")
}
