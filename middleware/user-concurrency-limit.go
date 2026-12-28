package middleware

import (
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-gonic/gin"
)

const (
	// UserMaxConcurrencyEnv caps how many requests one user may have in flight
	// at the same time. A value <= 0 disables the cap.
	UserMaxConcurrencyEnv = "USER_MAX_CONCURRENCY"
	// DefaultUserMaxConcurrency is used when UserMaxConcurrencyEnv is unset or
	// cannot be parsed.
	DefaultUserMaxConcurrency = 5
)

// userConcurrencyLimiter counts in-flight requests per user id in this
// process. It is intentionally process-local: each master node enforces the
// cap on its own, which is enough for a single-node deployment.
type userConcurrencyLimiter struct {
	mu       sync.Mutex
	inFlight map[int]*atomic.Int64
}

func newUserConcurrencyLimiter() *userConcurrencyLimiter {
	return &userConcurrencyLimiter{inFlight: make(map[int]*atomic.Int64)}
}

// acquire reserves one in-flight slot for userID. It reports false when the
// user already has limit requests running.
func (l *userConcurrencyLimiter) acquire(userID int, limit int) bool {
	if limit <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	counter := l.inFlight[userID]
	if counter == nil {
		counter = &atomic.Int64{}
		l.inFlight[userID] = counter
	}
	if counter.Load() >= int64(limit) {
		return false
	}
	counter.Add(1)
	return true
}

// release returns the slot taken by acquire and removes the user's counter
// once no request of that user is in flight, so idle users do not accumulate.
func (l *userConcurrencyLimiter) release(userID int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	counter := l.inFlight[userID]
	if counter == nil {
		return
	}
	if counter.Add(-1) <= 0 {
		delete(l.inFlight, userID)
	}
}

// userConcurrencyLimits holds the process-wide in-flight counters.
var userConcurrencyLimits = newUserConcurrencyLimiter()

// UserConcurrencyLimit caps how many requests one user may have in flight at
// the same time (USER_MAX_CONCURRENCY, default 5; <= 0 disables the cap).
//
// It must run after TokenAuth, which stores the authenticated user id in the
// context. Requests without a user id pass through. A streaming response
// keeps its slot until its handler returns, i.e. until the stream is done.
func UserConcurrencyLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := c.GetInt("id")
		if userID <= 0 {
			c.Next()
			return
		}
		limit := common.GetEnvOrDefault(UserMaxConcurrencyEnv, DefaultUserMaxConcurrency)
		if limit <= 0 {
			c.Next()
			return
		}
		if !userConcurrencyLimits.acquire(userID, limit) {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests,
				fmt.Sprintf("Too many concurrent requests for this user (max %d)", limit))
			return
		}
		defer userConcurrencyLimits.release(userID)
		c.Next()
	}
}
