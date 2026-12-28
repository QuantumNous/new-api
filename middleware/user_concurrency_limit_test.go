package middleware

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resetUserConcurrencyLimits swaps in a fresh process-wide limiter so tests do
// not leak in-flight counters into each other.
func resetUserConcurrencyLimits(t *testing.T) {
	t.Helper()
	previous := userConcurrencyLimits
	userConcurrencyLimits = newUserConcurrencyLimiter()
	t.Cleanup(func() { userConcurrencyLimits = previous })
}

// userConcurrencyTestRouter wires a route that authenticates as userID and
// then reaches the gate. The handler blocks until release is closed (or
// returns at once when release is nil) so a test can hold requests in flight.
func userConcurrencyTestRouter(userID int, entered chan<- struct{}, release <-chan struct{}) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/gate", func(c *gin.Context) {
		c.Set("id", userID)
	}, UserConcurrencyLimit(), func(c *gin.Context) {
		if entered != nil {
			entered <- struct{}{}
		}
		if release != nil {
			<-release
		}
		c.Status(http.StatusOK)
	})
	return router
}

func performConcurrencyRequest(router http.Handler) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/gate", nil)
	request.RemoteAddr = "192.0.2.10:12345"
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestUserConcurrencyLimitRejectsRequestsOverTheCap(t *testing.T) {
	resetUserConcurrencyLimits(t)
	t.Setenv(UserMaxConcurrencyEnv, "2")
	const userID = 41001

	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	router := gin.New()
	router.GET("/gate", func(c *gin.Context) {
		c.Set("id", userID)
	}, UserConcurrencyLimit(), func(c *gin.Context) {
		entered <- struct{}{}
		<-release
		c.Status(http.StatusOK)
	})

	done := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() { done <- performConcurrencyRequest(router).Code }()
	}
	for i := 0; i < 2; i++ {
		<-entered
	}

	// The third concurrent request from the same user is rejected before the
	// handler runs.
	rejected := performConcurrencyRequest(router)
	assert.Equal(t, http.StatusTooManyRequests, rejected.Code)
	assert.Contains(t, rejected.Body.String(), "Too many concurrent requests for this user (max 2)")

	// Once the in-flight requests finish their slots are released.
	close(release)
	for i := 0; i < 2; i++ {
		assert.Equal(t, http.StatusOK, <-done)
	}
	afterRelease := performConcurrencyRequest(userConcurrencyTestRouter(userID, nil, nil))
	assert.Equal(t, http.StatusOK, afterRelease.Code)
}

func TestUserConcurrencyLimitKeepsUsersIndependent(t *testing.T) {
	resetUserConcurrencyLimits(t)
	t.Setenv(UserMaxConcurrencyEnv, "1")

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	blocked := userConcurrencyTestRouter(42001, entered, release)

	done := make(chan int, 1)
	go func() { done <- performConcurrencyRequest(blocked).Code }()
	<-entered

	// The same user's second request is rejected.
	assert.Equal(t, http.StatusTooManyRequests, performConcurrencyRequest(blocked).Code)

	// Another user is not affected by the first user's in-flight request.
	other := performConcurrencyRequest(userConcurrencyTestRouter(42002, nil, nil))
	assert.Equal(t, http.StatusOK, other.Code)

	close(release)
	assert.Equal(t, http.StatusOK, <-done)
	assert.Equal(t, http.StatusOK, performConcurrencyRequest(userConcurrencyTestRouter(42001, nil, nil)).Code)
}

func TestUserConcurrencyLimitIgnoresRequestsWithoutUser(t *testing.T) {
	resetUserConcurrencyLimits(t)
	t.Setenv(UserMaxConcurrencyEnv, "1")

	// A request that never authenticated (id <= 0) must not consume or be
	// stopped by the limiter.
	for i := 0; i < 3; i++ {
		assert.Equal(t, http.StatusOK, performConcurrencyRequest(userConcurrencyTestRouter(0, nil, nil)).Code)
	}
}

func TestUserConcurrencyLimitCanBeDisabled(t *testing.T) {
	resetUserConcurrencyLimits(t)
	const userID = 43001

	for _, value := range []string{"0", "-1"} {
		t.Run("limit="+value, func(t *testing.T) {
			t.Setenv(UserMaxConcurrencyEnv, value)
			entered := make(chan struct{}, 1)
			release := make(chan struct{})
			blocked := userConcurrencyTestRouter(userID, entered, release)
			done := make(chan int, 1)
			go func() { done <- performConcurrencyRequest(blocked).Code }()
			<-entered
			// With the cap disabled, another request from the same user runs
			// even while the first one is still in flight.
			assert.Equal(t, http.StatusOK, performConcurrencyRequest(userConcurrencyTestRouter(userID, nil, nil)).Code)
			close(release)
			assert.Equal(t, http.StatusOK, <-done)
		})
	}
}

func TestUserConcurrencyLimitDefaultsToFive(t *testing.T) {
	resetUserConcurrencyLimits(t)
	t.Setenv(UserMaxConcurrencyEnv, "")

	const userID = 44001
	entered := make(chan struct{}, DefaultUserMaxConcurrency)
	release := make(chan struct{})
	router := userConcurrencyTestRouter(userID, entered, release)

	done := make(chan int, DefaultUserMaxConcurrency)
	for i := 0; i < DefaultUserMaxConcurrency; i++ {
		go func() { done <- performConcurrencyRequest(router).Code }()
	}
	for i := 0; i < DefaultUserMaxConcurrency; i++ {
		<-entered
	}

	sixth := performConcurrencyRequest(router)
	assert.Equal(t, http.StatusTooManyRequests, sixth.Code)
	assert.Contains(t, sixth.Body.String(), "max "+strconv.Itoa(DefaultUserMaxConcurrency))

	close(release)
	for i := 0; i < DefaultUserMaxConcurrency; i++ {
		assert.Equal(t, http.StatusOK, <-done)
	}
}

func TestUserConcurrencyLimiterReleasesSlotsWhenHandlerPanics(t *testing.T) {
	resetUserConcurrencyLimits(t)
	t.Setenv(UserMaxConcurrencyEnv, "1")
	const userID = 45001

	router := gin.New()
	router.Use(gin.Recovery())
	router.GET("/gate", func(c *gin.Context) {
		c.Set("id", userID)
	}, UserConcurrencyLimit(), func(c *gin.Context) {
		panic("handler failed")
	})
	assert.Equal(t, http.StatusInternalServerError, performConcurrencyRequest(router).Code)

	// The deferred release must run even though the handler panicked.
	require.True(t, userConcurrencyLimits.acquire(userID, 1))
	userConcurrencyLimits.release(userID)
	assert.Equal(t, http.StatusOK, performConcurrencyRequest(userConcurrencyTestRouter(userID, nil, nil)).Code)
}
