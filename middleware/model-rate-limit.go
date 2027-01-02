package middleware

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const (
	ModelRequestRateLimitCountMark        = "MRRL"
	ModelRequestRateLimitSuccessCountMark = "MRRLS"
	// The Redis success limit keeps two sorted sets per subject, both replacing
	// the list once kept under ModelRequestRateLimitSuccessCountMark, which is
	// left to expire: successes inside the window, and holds of requests that
	// are still running.
	modelRequestRateLimitSuccessSetMark = "MRRLSZ"
	modelRequestRateLimitHoldSetMark    = "MRRLSH"
	// A hold is dropped once it is older than this, or than the window or the
	// relay timeout if either is longer. Only a request whose instance died
	// without resolving its hold should ever reach it.
	redisSuccessStaleHoldMinSeconds = 60 * 60
	redisSuccessStaleHoldMaxSeconds = 30 * 24 * 60 * 60
)

// Members of both sets are per-request reservation ids. Scores are Unix
// milliseconds read from the Redis server clock, so every instance judges time
// by the same clock and order of arrival does not matter. A request is admitted
// while its successes in the window plus its running holds stay below the
// maximum, which is what the memory limiter counts.
//
// redisSuccessReserveScript drops successes older than the window and holds
// older than the stale-hold bound, then admits the request and adds its hold in
// the same step. An id that already holds a slot returns its admission again,
// so a retried EVAL does not take a second slot or count against its own hold.
// KEYS: successes, holds. ARGV: max count, window in seconds, reservation id,
// success-set expiry in seconds, stale-hold bound in seconds.
const redisSuccessReserveScript = `
if redis.replicate_commands then redis.replicate_commands() end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - tonumber(ARGV[2]) * 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now - tonumber(ARGV[5]) * 1000)
local admitted = 1
if not redis.call('ZSCORE', KEYS[2], ARGV[3]) then
  if redis.call('ZCARD', KEYS[1]) + redis.call('ZCARD', KEYS[2]) >= tonumber(ARGV[1]) then
    admitted = 0
  else
    redis.call('ZADD', KEYS[2], now, ARGV[3])
  end
end
redis.call('EXPIRE', KEYS[1], ARGV[4])
redis.call('EXPIRE', KEYS[2], ARGV[5])
return admitted
`

// redisSuccessCompleteScript resolves a hold. A success is recorded at its
// first completion time, as the memory limiter does, even if the request ran
// longer than the window; a failure only drops the hold. A retried completion
// passes how long ago the request finished: the success is dated that much
// earlier, and if it is already outside the window only the hold is dropped.
// Both outcomes are safe to repeat. KEYS: successes, holds. ARGV: reservation
// id, "1" for success, success-set expiry in seconds, completion age in
// milliseconds, window in seconds.
const redisSuccessCompleteScript = `
if redis.replicate_commands then redis.replicate_commands() end
redis.call('ZREM', KEYS[2], ARGV[1])
local age = tonumber(ARGV[4])
if ARGV[2] == '1' and age < tonumber(ARGV[5]) * 1000 then
  local t = redis.call('TIME')
  redis.call('ZADD', KEYS[1], 'NX', tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000) - age, ARGV[1])
  redis.call('EXPIRE', KEYS[1], ARGV[3])
end
return 1
`

func redisSuccessExpirySeconds() int64 {
	return int64(time.Duration(setting.ModelRequestRateLimitDurationMinutes) * time.Minute / time.Second)
}

func redisSuccessStaleHoldSeconds(duration int64) int64 {
	bound := max(duration, int64(common.RelayTimeout), redisSuccessStaleHoldMinSeconds)
	return min(bound, redisSuccessStaleHoldMaxSeconds)
}

// redisSuccessLimitKeys returns the success and hold sets of a subject.
func redisSuccessLimitKeys(subject string) []string {
	return []string{
		fmt.Sprintf("rateLimit:%s:%s", modelRequestRateLimitSuccessSetMark, subject),
		fmt.Sprintf("rateLimit:%s:%s", modelRequestRateLimitHoldSetMark, subject),
	}
}

// reserveRedisSuccessSlot admits a request when fewer than maxCount successes
// in the window and running requests remain. It returns the reservation id to
// pass to completeRedisSuccessSlot, or "" when maxCount is 0 (no limit).
func reserveRedisSuccessSlot(ctx context.Context, rdb *redis.Client, keys []string, maxCount int, duration int64) (string, bool, error) {
	// 如果maxCount为0，表示不限制
	if maxCount == 0 {
		return "", true, nil
	}

	id := common.GetUUID()
	allowed, err := rdb.Eval(ctx, redisSuccessReserveScript, keys,
		maxCount, duration, id, redisSuccessExpirySeconds(), redisSuccessStaleHoldSeconds(duration)).Int()
	if err != nil {
		// Redis may have added the hold before the reply was lost. The id is
		// this request's own, so dropping it cannot touch another hold.
		completeRedisSuccessSlot(ctx, rdb, keys, id, false, duration)
		return "", false, err
	}
	if allowed == 0 {
		return "", false, nil
	}
	return id, true, nil
}

// Completions that Redis did not apply are retried in the background, with
// backoff, until one is applied or the hold would have been dropped anyway.
// Completion is idempotent, so a retry that repeats an applied one is safe.
const (
	redisCompletionRetryLimit   = 1000
	redisCompletionRetryFirst   = time.Second
	redisCompletionRetryLongest = 30 * time.Second
)

var redisCompletionRetries atomic.Int64

// completeRedisSuccessSlot resolves the hold taken at admission and, if the
// request succeeded, records it as a success. If Redis does not apply it, it
// is retried in the background so the hold does not wait for the stale-hold
// bound once Redis is back.
func completeRedisSuccessSlot(ctx context.Context, rdb *redis.Client, keys []string, id string, success bool, duration int64) {
	outcome := "0"
	if success {
		outcome = "1"
	}
	// time.Since reads the monotonic clock, so the age does not depend on
	// this host's wall clock agreeing with Redis.
	finished := time.Now()
	resolve := func() error {
		age := time.Since(finished).Milliseconds()
		return rdb.Eval(ctx, redisSuccessCompleteScript, keys, id, outcome, redisSuccessExpirySeconds(), age, duration).Err()
	}
	err := resolve()
	if err == nil {
		return
	}
	describe := fmt.Sprintf("success limit reservation %s on %s (success=%t)", id, keys[1], success)
	if redisCompletionRetries.Add(1) > redisCompletionRetryLimit {
		redisCompletionRetries.Add(-1)
		common.SysError(fmt.Sprintf("failed to resolve %s, retry queue full, the hold stays until it goes stale: %s", describe, err.Error()))
		return
	}
	common.SysError(fmt.Sprintf("failed to resolve %s, retrying in the background: %s", describe, err.Error()))
	giveUp := time.Now().Add(time.Duration(redisSuccessStaleHoldSeconds(duration)) * time.Second)
	go func() {
		defer redisCompletionRetries.Add(-1)
		for wait := redisCompletionRetryFirst; ; wait = min(2*wait, redisCompletionRetryLongest) {
			time.Sleep(wait)
			if time.Now().After(giveUp) {
				common.SysError(fmt.Sprintf("gave up resolving %s; the hold has gone stale", describe))
				return
			}
			err := resolve()
			if err == nil {
				common.SysLog(fmt.Sprintf("resolved %s after a retry", describe))
				return
			}
			if errors.Is(err, redis.ErrClosed) {
				return
			}
		}
	}()
}

// Redis限流处理器
func redisRateLimitHandler(subject string, duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := context.Background()
		rdb := common.RDB

		// 1. 检查总请求数限制并记录总请求（当totalMaxCount为0时会自动跳过，使用令牌桶限流器
		if totalMaxCount > 0 {
			totalKey := fmt.Sprintf("rateLimit:%s", subject)
			// 初始化
			tb := limiter.New(ctx, rdb)
			allowed, err := tb.Allow(
				ctx,
				totalKey,
				limiter.WithCapacity(rateLimitCapacity(totalMaxCount, duration)),
				limiter.WithRate(int64(totalMaxCount)),
				limiter.WithRequested(duration),
			)

			if err != nil {
				fmt.Println(common.LogText("failed to check the total request limit: %s", err.Error()))
				abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
				return
			}

			if !allowed {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitTotalReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": totalMaxCount}))
				return
			}
		}

		// 2. 检查成功请求数限制（在总请求数之后，与内存限流一致）
		successKeys := redisSuccessLimitKeys(subject)
		reservationID, allowed, err := reserveRedisSuccessSlot(ctx, rdb, successKeys, successMaxCount, duration)
		if err != nil {
			fmt.Println(common.LogText("failed to check the successful request limit: %s", err.Error()))
			abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
			return
		}
		if !allowed {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": successMaxCount}))
			return
		}
		// The slot is released when the request fails or panics.
		succeeded := false
		if reservationID != "" {
			defer func() {
				completeRedisSuccessSlot(ctx, rdb, successKeys, reservationID, succeeded, duration)
			}()
		}

		// 3. 处理请求
		c.Next()

		// 4. 如果请求成功，记录成功请求
		succeeded = modelRequestSucceeded(c)
	}
}

// 内存限流处理器
func memoryRateLimitHandler(subject string, duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	inMemoryRateLimiter.Init(time.Duration(setting.ModelRequestRateLimitDurationMinutes) * time.Minute)

	return func(c *gin.Context) {
		totalKey := ModelRequestRateLimitCountMark + subject
		successKey := ModelRequestRateLimitSuccessCountMark + subject

		// 1. 检查总请求数限制（当totalMaxCount为0时跳过）
		if totalMaxCount > 0 && !inMemoryRateLimiter.Request(totalKey, totalMaxCount, duration) {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitTotalReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": totalMaxCount}))
			return
		}

		var reservation *common.RateLimitReservation
		if successMaxCount > 0 {
			reservation = inMemoryRateLimiter.Reserve(successKey, successMaxCount, duration)
			if reservation == nil {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": successMaxCount}))
				return
			}
			defer reservation.Complete(false)
		}

		// 3. 处理请求
		c.Next()

		// 4. 如果请求成功，记录到实际的成功请求计数中
		reservation.Complete(modelRequestSucceeded(c))
	}
}

func modelRequestSucceeded(c *gin.Context) bool {
	status, _ := common.GetContextKeyType[*relaycommon.StreamStatus](c, constant.ContextKeyResponseStreamStatus)
	return c.Writer.Status() < 400 && !status.ResponseFailed()
}

// ModelRequestRateLimit 模型请求限流中间件
func ModelRequestRateLimit() func(c *gin.Context) {
	return func(c *gin.Context) {
		// 在每个请求时检查是否启用限流
		if !setting.ModelRequestRateLimitEnabled {
			c.Next()
			return
		}

		// 计算限流参数
		duration := rateLimitDurationSeconds(setting.ModelRequestRateLimitDurationMinutes)
		totalMaxCount := setting.ModelRequestRateLimitCount
		successMaxCount := setting.ModelRequestRateLimitSuccessCount

		// 获取分组
		group := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
		if group == "" {
			group = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
		}

		// 获取分组的限流配置。配置了独立限流的分组按用户和分组单独计数，
		// 其余分组共用该用户的全局计数
		subject := strconv.Itoa(c.GetInt("id"))
		groupTotalCount, groupSuccessCount, found := setting.GetGroupRateLimit(group)
		if found {
			totalMaxCount = groupTotalCount
			successMaxCount = groupSuccessCount
			subject += ":" + group
		}

		// 根据存储类型选择并执行限流处理器
		if common.RedisEnabled {
			redisRateLimitHandler(subject, duration, totalMaxCount, successMaxCount)(c)
		} else {
			memoryRateLimitHandler(subject, duration, totalMaxCount, successMaxCount)(c)
		}
	}
}

func rateLimitDurationSeconds(durationMinutes int) int64 {
	if durationMinutes <= 0 {
		return 0
	}
	minutes := int64(durationMinutes)
	if minutes > math.MaxInt64/60 {
		return math.MaxInt64
	}
	return minutes * 60
}

func rateLimitCapacity(count int, durationSeconds int64) int64 {
	if count <= 0 || durationSeconds <= 0 {
		return 0
	}
	c := int64(count)
	if c > math.MaxInt64/durationSeconds {
		return math.MaxInt64
	}
	return c * durationSeconds
}
