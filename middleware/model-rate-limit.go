package middleware

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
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
	// modelRequestRateLimitSuccessSetMark names the sorted set that holds the
	// Redis success limit. It replaces the list kept under
	// ModelRequestRateLimitSuccessCountMark, which is left to expire.
	modelRequestRateLimitSuccessSetMark = "MRRLSZ"
)

// The Redis success limit keeps one sorted-set member per request: a hold from
// admission until the request ends, then the success it records, or nothing if
// it failed. Members are per-request reservation ids; scores are Unix
// milliseconds read from the Redis server clock, so every instance judges the
// window by the same clock and order of arrival does not matter.

// redisSuccessReserveScript drops members older than the window and admits the
// request when fewer than the maximum remain, adding its hold in the same step.
// An id that is already present returns its admission again, so a retried EVAL
// does not take a second slot or count against its own hold.
// ARGV: max count, window in seconds, reservation id, expiry in seconds.
const redisSuccessReserveScript = `
if redis.replicate_commands then redis.replicate_commands() end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - tonumber(ARGV[2]) * 1000)
local admitted = 1
if not redis.call('ZSCORE', KEYS[1], ARGV[3]) then
  if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[1]) then
    admitted = 0
  else
    redis.call('ZADD', KEYS[1], now, ARGV[3])
  end
end
redis.call('EXPIRE', KEYS[1], ARGV[4])
return admitted
`

// redisSuccessCompleteScript resolves a hold. A success is recorded at its
// completion time, as the memory limiter does, even if its hold already left
// the window; a failure removes the hold. Both are safe to repeat.
// ARGV: reservation id, "1" for success, expiry in seconds.
const redisSuccessCompleteScript = `
if redis.replicate_commands then redis.replicate_commands() end
if ARGV[2] == '1' then
  local t = redis.call('TIME')
  redis.call('ZADD', KEYS[1], tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000), ARGV[1])
else
  redis.call('ZREM', KEYS[1], ARGV[1])
end
redis.call('EXPIRE', KEYS[1], ARGV[3])
return 1
`

func redisSuccessExpirySeconds() int64 {
	return int64(time.Duration(setting.ModelRequestRateLimitDurationMinutes) * time.Minute / time.Second)
}

// reserveRedisSuccessSlot admits a request when fewer than maxCount successes
// or in-flight requests fall inside the window. It returns the reservation id
// to pass to completeRedisSuccessSlot, or "" when maxCount is 0 (no limit).
func reserveRedisSuccessSlot(ctx context.Context, rdb *redis.Client, key string, maxCount int, duration int64) (string, bool, error) {
	// 如果maxCount为0，表示不限制
	if maxCount == 0 {
		return "", true, nil
	}

	id := common.GetUUID()
	allowed, err := rdb.Eval(ctx, redisSuccessReserveScript, []string{key},
		maxCount, duration, id, redisSuccessExpirySeconds()).Int()
	if err != nil {
		return "", false, err
	}
	if allowed == 0 {
		return "", false, nil
	}
	return id, true, nil
}

// completeRedisSuccessSlot resolves the hold taken at admission and, if the
// request succeeded, records it as a success. If Redis does not apply it, the
// hold keeps its slot until it leaves the window, so the error is logged.
func completeRedisSuccessSlot(ctx context.Context, rdb *redis.Client, key string, id string, success bool) {
	outcome := "0"
	if success {
		outcome = "1"
	}
	if err := rdb.Eval(ctx, redisSuccessCompleteScript, []string{key}, id, outcome, redisSuccessExpirySeconds()).Err(); err != nil {
		common.SysError(fmt.Sprintf("failed to resolve success limit reservation %s on %s (success=%t): %s", id, key, success, err.Error()))
	}
}

// Redis限流处理器
func redisRateLimitHandler(subject string, duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := context.Background()
		rdb := common.RDB

		// 1. 检查成功请求数限制
		successKey := fmt.Sprintf("rateLimit:%s:%s", modelRequestRateLimitSuccessSetMark, subject)
		reservationID, allowed, err := reserveRedisSuccessSlot(ctx, rdb, successKey, successMaxCount, duration)
		if err != nil {
			fmt.Println(common.LogText("failed to check the successful request limit: %s", err.Error()))
			abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
			return
		}
		if !allowed {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": successMaxCount}))
			return
		}
		// The slot is released when the request is rejected below, fails, or panics.
		succeeded := false
		if reservationID != "" {
			defer func() {
				completeRedisSuccessSlot(ctx, rdb, successKey, reservationID, succeeded)
			}()
		}

		//2.检查总请求数限制并记录总请求（当totalMaxCount为0时会自动跳过，使用令牌桶限流器
		if totalMaxCount > 0 {
			totalKey := fmt.Sprintf("rateLimit:%s", subject)
			// 初始化
			tb := limiter.New(ctx, rdb)
			allowed, err = tb.Allow(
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

		// 4. 处理请求
		c.Next()

		// 5. 如果请求成功，记录成功请求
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
