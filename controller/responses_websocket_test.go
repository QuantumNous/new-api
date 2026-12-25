package controller

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var responsesWSTestUserSequence atomic.Int64

func setupResponsesWSRequestTest(t *testing.T) (*model.User, *model.Token) {
	t.Helper()
	require.NoError(t, i18n.Init())
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousType := common.MainDatabaseType()
	previousLogType := common.LogDatabaseType()
	previousRedis := common.RedisEnabled
	previousRDB := common.RDB
	previousMaster, previousMemory, previousSQLite := common.IsMasterNode, common.MemoryCacheEnabled, common.SQLitePath
	previousEnabled := setting.ModelRequestRateLimitEnabled
	previousDuration := setting.ModelRequestRateLimitDurationMinutes
	previousTotal := setting.ModelRequestRateLimitCount
	previousSuccess := setting.ModelRequestRateLimitSuccessCount
	setting.ModelRequestRateLimitMutex.Lock()
	previousGroups := setting.ModelRequestRateLimitGroup
	setting.ModelRequestRateLimitGroup = nil
	setting.ModelRequestRateLimitMutex.Unlock()
	t.Setenv("SQL_DSN", os.Getenv("TEST_RESPONSES_SQL_DSN"))
	t.Setenv("LOG_SQL_DSN", os.Getenv("TEST_RESPONSES_LOG_SQL_DSN"))
	common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled = false, false, false
	common.SQLitePath = filepath.Join(t.TempDir(), "responses.db")
	require.NoError(t, model.InitDB())
	db := model.DB
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	// A separate test log database needs the gateway's own initialization,
	// including the ClickHouse log table that GORM cannot create.
	common.IsMasterNode = os.Getenv("LOG_SQL_DSN") != ""
	err = model.InitLogDB()
	common.IsMasterNode = false
	require.NoError(t, err)
	if model.LOG_DB != db {
		logSQL, err := model.LOG_DB.DB()
		require.NoError(t, err)
		logSQL.SetMaxOpenConns(1)
		t.Cleanup(func() { require.NoError(t, logSQL.Close()) })
	}
	setting.ModelRequestRateLimitEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.RedisEnabled = previousRedis
		common.RDB = previousRDB
		common.IsMasterNode, common.MemoryCacheEnabled, common.SQLitePath = previousMaster, previousMemory, previousSQLite
		setting.ModelRequestRateLimitEnabled = previousEnabled
		setting.ModelRequestRateLimitDurationMinutes = previousDuration
		setting.ModelRequestRateLimitCount = previousTotal
		setting.ModelRequestRateLimitSuccessCount = previousSuccess
		setting.ModelRequestRateLimitMutex.Lock()
		setting.ModelRequestRateLimitGroup = previousGroups
		setting.ModelRequestRateLimitMutex.Unlock()
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}))
	// The shared in-memory limiter outlives each database fixture. Give every
	// user a separate quota bucket, including when the tests run with -count.
	user := &model.User{Id: 5062000 + int(responsesWSTestUserSequence.Add(1)), Username: "responses-ws-user", Status: common.UserStatusEnabled, Group: "default", Quota: 1000, AuthVersion: 1}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "responseswstoken", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 100}
	require.NoError(t, db.Create(token).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Unscoped().Delete(token).Error)
		require.NoError(t, db.Unscoped().Delete(user).Error)
	})
	return user, token
}

func newResponsesWSTestRunner(t *testing.T, token *model.Token) (relay.ResponsesWSRequestRunner, *http.Request) {
	t.Helper()
	var runner relay.ResponsesWSRequestRunner
	engine := gin.New()
	require.NoError(t, engine.SetTrustedProxies([]string{"127.0.0.1"}))
	engine.GET("/v1/responses", middleware.TokenAuth(), func(c *gin.Context) {
		runner = newResponsesWSRequestRunner(c)
	})
	request := httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	request.RemoteAddr = "127.0.0.1:12345"
	request.Header.Set("Authorization", "Bearer sk-"+token.Key)
	request.Header.Set("X-Forwarded-For", "203.0.113.8")
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Sec-WebSocket-Key", "handshake-key")
	request.Header.Set("Sec-WebSocket-Version", "13")
	request.Header.Set("Sec-WebSocket-Extensions", "permessage-deflate")
	request.Header.Set("Sec-WebSocket-Protocol", "responses")
	request.Header.Set("Content-Length", "99")
	request.Header.Set("Content-Encoding", "gzip")
	request.Header.Set("X-Application-Header", "preserved")
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)
	require.NotNil(t, runner)
	return runner, request
}

func TestResponsesWSRequestRunnerRefreshesBillingContextAndCleansBody(t *testing.T) {
	user, token := setupResponsesWSRequestTest(t)
	allowedIP := "203.0.113.8"
	require.NoError(t, model.DB.Model(token).Update("allow_ips", allowedIP).Error)
	runner, handshake := newResponsesWSTestRunner(t, token)
	// A later upstream header mutation must not replace the client's credential.
	handshake.Header.Set("Authorization", "Bearer upstream-secret")
	handshake.Header.Set("X-Forwarded-For", "198.51.100.99")
	var storage common.BodyStorage
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"input":"first"}`))
	require.Nil(t, runner(request, "ws-first", func(c *gin.Context) *types.NewAPIError {
		assert.Equal(t, user.Id, c.GetInt("id"))
		assert.Equal(t, 100, c.GetInt("token_quota"))
		assert.Equal(t, "203.0.113.8", c.ClientIP())
		assert.Equal(t, "ws-first", c.GetString(common.RequestIdKey))
		assert.Equal(t, "ws-first", c.Request.Context().Value(common.RequestIdKey))
		for _, header := range []string{"Connection", "Upgrade", "Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Extensions", "Sec-WebSocket-Protocol", "Content-Length", "Content-Encoding"} {
			assert.Empty(t, c.GetHeader(header))
		}
		assert.Equal(t, "preserved", c.GetHeader("X-Application-Header"))
		c.Set("previous_turn", true)
		var err error
		storage, err = common.GetBodyStorage(c)
		require.NoError(t, err)
		data, err := storage.Bytes()
		require.NoError(t, err)
		assert.JSONEq(t, `{"input":"first"}`, string(data))
		return nil
	}))
	_, err := storage.Bytes()
	assert.ErrorIs(t, err, common.ErrStorageClosed)
	require.NoError(t, model.DB.Model(token).Updates(map[string]any{
		"remain_quota": 2, "model_limits_enabled": true, "model_limits": "gpt-5.1",
	}).Error)
	require.NoError(t, model.DB.Model(user).Updates(map[string]any{
		"group": "updated", "setting": `{"billing_preference":"wallet_only"}`,
	}).Error)
	request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"input":"second"}`))
	require.Nil(t, runner(request, "ws-second", func(c *gin.Context) *types.NewAPIError {
		assert.Equal(t, 2, c.GetInt("token_quota"))
		assert.True(t, c.GetBool("token_model_limit_enabled"))
		modelLimits, _ := c.Get("token_model_limit")
		assert.Equal(t, map[string]bool{"gpt-5.1": true}, modelLimits)
		assert.Equal(t, "updated", common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
		userSetting, ok := common.GetContextKeyType[dto.UserSetting](c, constant.ContextKeyUserSetting)
		require.True(t, ok)
		assert.Equal(t, "wallet_only", userSetting.BillingPreference)
		assert.Equal(t, "ws-second", c.GetString(common.RequestIdKey))
		_, leaked := c.Get("previous_turn")
		assert.False(t, leaked)
		_, leaked = c.Get(common.KeyBodyStorage)
		assert.False(t, leaked)
		return nil
	}))
}

func TestResponsesWSRequestRunnerRejectsRevokedCredentials(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		update func(*testing.T, *model.User, *model.Token)
	}{
		{name: "disabled token", status: http.StatusUnauthorized, update: func(t *testing.T, _ *model.User, token *model.Token) {
			require.NoError(t, model.DB.Model(token).Update("status", common.TokenStatusDisabled).Error)
		}},
		{name: "expired token", status: http.StatusUnauthorized, update: func(t *testing.T, _ *model.User, token *model.Token) {
			require.NoError(t, model.DB.Model(token).Update("expired_time", time.Now().Add(-time.Minute).Unix()).Error)
		}},
		{name: "exhausted token", status: http.StatusUnauthorized, update: func(t *testing.T, _ *model.User, token *model.Token) {
			require.NoError(t, model.DB.Model(token).Update("remain_quota", 0).Error)
		}},
		{name: "disabled user", status: http.StatusForbidden, update: func(t *testing.T, user *model.User, _ *model.Token) {
			require.NoError(t, model.DB.Model(user).Update("status", common.UserStatusDisabled).Error)
		}},
		{name: "deleted token", status: http.StatusUnauthorized, update: func(t *testing.T, _ *model.User, token *model.Token) {
			require.NoError(t, model.DB.Delete(token).Error)
		}},
		{name: "changed IP restriction", status: http.StatusForbidden, update: func(t *testing.T, _ *model.User, token *model.Token) {
			require.NoError(t, model.DB.Model(token).Update("allow_ips", "198.51.100.0/24").Error)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user, token := setupResponsesWSRequestTest(t)
			runner, _ := newResponsesWSTestRunner(t, token)
			require.Nil(t, runner(httptest.NewRequest(http.MethodPost, "/v1/responses", nil), "before", func(*gin.Context) *types.NewAPIError { return nil }))
			tc.update(t, user, token)
			called := false
			apiError := runner(httptest.NewRequest(http.MethodPost, "/v1/responses", nil), "after", func(*gin.Context) *types.NewAPIError {
				called = true
				return nil
			})
			require.NotNil(t, apiError)
			assert.Equal(t, tc.status, apiError.StatusCode)
			assert.False(t, called)
			assert.NotContains(t, apiError.Error(), token.Key)
		})
	}
}

func TestResponsesWSRequestRunnerUsesExistingMemoryRateLimit(t *testing.T) {
	require.NoError(t, i18n.Init())
	_, token := setupResponsesWSRequestTest(t)
	setting.ModelRequestRateLimitEnabled = true
	setting.ModelRequestRateLimitDurationMinutes = 1
	setting.ModelRequestRateLimitCount = 1
	setting.ModelRequestRateLimitSuccessCount = 100
	runner, _ := newResponsesWSTestRunner(t, token)
	called := 0
	handle := func(*gin.Context) *types.NewAPIError { called++; return nil }
	require.Nil(t, runner(httptest.NewRequest(http.MethodPost, "/v1/responses", nil), "first", handle))
	apiError := runner(httptest.NewRequest(http.MethodPost, "/v1/responses", nil), "limited", handle)
	require.NotNil(t, apiError)
	assert.Equal(t, http.StatusTooManyRequests, apiError.StatusCode)
	message := i18n.Translate("", i18n.MsgRateLimitTotalReached, map[string]any{"Minutes": 1, "Max": 1})
	assert.Equal(t, common.MessageWithRequestId(message, "limited"), apiError.Error())
	assert.Equal(t, 1, called)
}

func TestResponsesWSRequestRunnerSharesRedisSuccessLimitWithHTTP(t *testing.T) {
	_, token := setupResponsesWSRequestTest(t)
	redisServer := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	common.RedisEnabled = true
	common.RDB = client
	setting.ModelRequestRateLimitEnabled = true
	setting.ModelRequestRateLimitDurationMinutes = 1
	setting.ModelRequestRateLimitCount = 0
	setting.ModelRequestRateLimitSuccessCount = 1
	runner, _ := newResponsesWSTestRunner(t, token)
	failed := types.NewErrorWithStatusCode(errors.New("invalid input"), types.ErrorCodeInvalidRequest, http.StatusBadRequest)
	assert.Same(t, failed, runner(httptest.NewRequest(http.MethodPost, "/v1/responses", nil), "failed", func(*gin.Context) *types.NewAPIError { return failed }))
	require.Nil(t, runner(httptest.NewRequest(http.MethodPost, "/v1/responses", nil), "successful", func(*gin.Context) *types.NewAPIError { return nil }))
	engine := gin.New()
	called := false
	engine.POST("/v1/responses", middleware.TokenAuth(), middleware.ModelRequestRateLimit(), func(c *gin.Context) { called = true })
	request := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	request.Header.Set("Authorization", "Bearer sk-"+token.Key)
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	assert.Equal(t, http.StatusTooManyRequests, response.Code)
	assert.False(t, called)
}

type responsesWSBillingTest struct {
	httpUpstream http.HandlerFunc
	httpDone     chan struct{}
	user         *model.User
	token        *model.Token
	channel      *model.Channel
	client       *websocket.Conn
	done         chan struct{}
	upstreamDone chan struct{}
	connections  atomic.Int32
	gatewayURL   string
}

func (fixture *responsesWSBillingTest) closeAndWait(t *testing.T) {
	t.Helper()
	_ = fixture.client.Close()
	select {
	case <-fixture.done:
	case <-time.After(3 * time.Second):
		t.Error("gateway handler did not stop after closing its client")
	}
	if fixture.connections.Load() > 0 {
		select {
		case <-fixture.upstreamDone:
		case <-time.After(3 * time.Second):
			t.Error("upstream connection was not closed")
		}
	}
	// Health classification is synchronous at the request boundary; only the
	// Redis write is asynchronous, see waitPerfCounters.
}

// waitPerfCounters waits for the asynchronous health samples of the fixture
// model to reach wantRequests and returns the request and success counters.
func waitPerfCounters(t *testing.T, wantRequests int64) (requests, successes int64) {
	t.Helper()
	require.Eventually(t, func() bool {
		requests, successes = 0, 0
		keys, err := common.RDB.Keys(context.Background(), "perf:ws-billing:*").Result()
		if err != nil {
			return false
		}
		for _, key := range keys {
			n, _ := common.RDB.HGet(context.Background(), key, "req").Int64()
			requests += n
			n, _ = common.RDB.HGet(context.Background(), key, "ok").Int64()
			successes += n
		}
		return requests >= wantRequests
	}, 3*time.Second, 10*time.Millisecond)
	return requests, successes
}

func newResponsesWSBillingTest(t *testing.T, expression string, handle func(*websocket.Conn, *http.Request), httpEvents ...string) *responsesWSBillingTest {
	t.Helper()
	user, token := setupResponsesWSRequestTest(t)
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	previousBatch, previousLogs, previousCount, previousQuota := common.BatchUpdateEnabled, common.LogConsumeEnabled, constant.CountToken, common.QuotaPerUnit
	common.BatchUpdateEnabled, common.LogConsumeEnabled, constant.CountToken, common.QuotaPerUnit = false, true, false, 500000
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		switch key {
		case "billing_setting.billing_mode", "billing_setting.billing_expr", "group_ratio_setting.group_ratio", "perf_metrics_setting.enabled":
			saved[key] = value
		}
		return nil
	}))
	t.Cleanup(func() {
		common.BatchUpdateEnabled, common.LogConsumeEnabled, constant.CountToken, common.QuotaPerUnit = previousBatch, previousLogs, previousCount, previousQuota
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
	})
	expressions, err := common.Marshal(map[string]string{"ws-billing": expression})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":    `{"ws-billing":"tiered_expr"}`,
		"billing_setting.billing_expr":    string(expressions),
		"group_ratio_setting.group_ratio": `{"default":1}`,
		"perf_metrics_setting.enabled":    "true",
	}))
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Ability{}))
	if model.LOG_DB == model.DB {
		require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	}
	require.NoError(t, model.DB.Model(user).Updates(map[string]any{"quota": 100000, "setting": `{"billing_preference":"wallet_only"}`}).Error)
	require.NoError(t, model.DB.Model(token).Update("remain_quota", 3000).Error)

	fixture := &responsesWSBillingTest{user: user, token: token, done: make(chan struct{}), upstreamDone: make(chan struct{}), httpDone: make(chan struct{}, 1)}
	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	common.RDB, common.RedisEnabled = redisClient, true
	t.Cleanup(func() { require.NoError(t, redisClient.Close()) })
	var upstreamClosed sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !websocket.IsWebSocketUpgrade(r) {
			if fixture.httpUpstream != nil {
				fixture.httpUpstream(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for _, event := range httpEvents {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
			}
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		fixture.connections.Add(1)
		defer ws.Close()
		defer upstreamClosed.Do(func() { close(fixture.upstreamDone) })
		handle(ws, r)
	}))
	t.Cleanup(upstream.Close)
	channel := &model.Channel{Name: "responses-ws-upstream", Key: "upstream-first\nupstream-second", Status: common.ChannelStatusEnabled, Type: constant.ChannelTypeOpenAI, Group: "default", Models: "ws-billing", BaseURL: &upstream.URL,
		ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling}}
	modelMapping := `{"ws-billing":"gpt-4o"}`
	channel.ModelMapping = &modelMapping
	channel.SetSetting(dto.ChannelSettings{ResponsesWebSocketEnabled: true})
	channel.SetOtherSettings(dto.ChannelOtherSettings{AllowServiceTier: true})
	require.NoError(t, model.DB.Create(channel).Error)
	fixture.channel = channel
	require.NoError(t, model.DB.Create(&model.Ability{ChannelId: channel.Id, Model: "ws-billing", Group: "default", Enabled: true}).Error)
	t.Cleanup(func() {
		require.NoError(t, model.LOG_DB.Where("token_id = ?", token.Id).Delete(&model.Log{}).Error)
		require.NoError(t, model.DB.Where("channel_id = ?", channel.Id).Delete(&model.Ability{}).Error)
		require.NoError(t, model.DB.Delete(channel).Error)
	})
	engine := gin.New()
	engine.GET("/v1/responses", middleware.TokenAuth(), func(c *gin.Context) {
		defer close(fixture.done)
		c.Set(common.RequestIdKey, "responses-ws-billing")
		ResponsesWebSocket(c)
	})
	engine.POST("/v1/responses", middleware.TokenAuth(), middleware.ModelRequestRateLimit(), middleware.Distribute(), func(c *gin.Context) {
		defer func() { fixture.httpDone <- struct{}{} }()
		c.Set(common.RequestIdKey, "responses-http-billing")
		Relay(c, types.RelayFormatOpenAIResponses)
	})
	gateway := httptest.NewServer(engine)
	fixture.gatewayURL = gateway.URL
	t.Cleanup(gateway.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(gateway.URL, "http")+"/v1/responses", http.Header{"Authorization": []string{"Bearer sk-" + token.Key}})
	require.NoError(t, err)
	fixture.client = client
	t.Cleanup(func() { fixture.closeAndWait(t) })
	return fixture
}

func TestResponsesInterruptedStreamHealth(t *testing.T) {
	for _, scenario := range []string{"websocket timeout", "sse timeout", "sse client cancel"} {
		t.Run(scenario, func(t *testing.T) {
			events := []string{`{"type":"response.created","response":{"id":"partial","status":"in_progress"}}`, `{"type":"response.output_text.delta","delta":"hello"}`}
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
				if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
					return
				}
				for _, event := range events {
					if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
						return
					}
				}
				_, _, _ = ws.ReadMessage()
			})
			constant.StreamingTimeout = 1
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range events {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
				}
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}
			if scenario == "websocket timeout" {
				require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hello"}`)))
				assert.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
				assert.Equal(t, "response.output_text.delta", readResponsesWSTestEvent(t, fixture.client)["type"])
				_, _, err := fixture.client.ReadMessage()
				require.Error(t, err, "idle timeout closes the incomplete stream")
			} else {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				request, err := http.NewRequestWithContext(ctx, http.MethodPost, fixture.gatewayURL+"/v1/responses", strings.NewReader(`{"model":"ws-billing","input":"hello","stream":true}`))
				require.NoError(t, err)
				request.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
				request.Header.Set("Content-Type", "application/json")
				response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
				require.NoError(t, err)
				if scenario == "sse client cancel" {
					reader := bufio.NewReader(response.Body)
					for {
						line, err := reader.ReadString('\n')
						require.NoError(t, err)
						if strings.Contains(line, "response.output_text.delta") {
							break
						}
					}
					cancel()
				} else {
					_, err = io.Copy(io.Discard, response.Body)
					require.NoError(t, err)
				}
				require.NoError(t, response.Body.Close())
				select {
				case <-fixture.httpDone:
				case <-time.After(3 * time.Second):
					t.Fatal("interrupted SSE request did not finish")
				}
			}
			fixture.closeAndWait(t)
			assertResponsesWSAccounting(t, fixture, []int{1000})
			if scenario == "sse client cancel" {
				keys, err := common.RDB.Keys(context.Background(), "perf:ws-billing:*").Result()
				require.NoError(t, err)
				assert.Empty(t, keys, "client cancellation must not affect model health")
				return
			}
			requests, successes := waitPerfCounters(t, 1)
			assert.Equal(t, int64(1), requests)
			assert.Zero(t, successes)
		})
	}
}

func readResponsesWSTestEvent(t *testing.T, client *websocket.Conn) map[string]any {
	t.Helper()
	require.NoError(t, client.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, data, err := client.ReadMessage()
	require.NoError(t, err)
	var event map[string]any
	require.NoError(t, common.Unmarshal(data, &event))
	return event
}

func assertResponsesWSAccounting(t *testing.T, fixture *responsesWSBillingTest, expectedQuotas []int) {
	t.Helper()
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).Order("id").Find(&logs).Error)
	require.Len(t, logs, len(expectedQuotas))
	var charged int
	for index, quota := range expectedQuotas {
		assert.Equal(t, quota, logs[index].Quota)
		charged += quota
	}
	require.NoError(t, model.DB.First(fixture.token, fixture.token.Id).Error)
	require.NoError(t, model.DB.First(fixture.user, fixture.user.Id).Error)
	assert.Equal(t, 3000-charged, fixture.token.RemainQuota)
	assert.Equal(t, charged, fixture.token.UsedQuota)
	assert.Equal(t, 100000-charged, fixture.user.Quota)
	assert.Equal(t, charged, fixture.user.UsedQuota)
}

func TestResponsesWebSocketReusesConnectionAndSettlesEachRequest(t *testing.T) {
	type upstreamRequest struct {
		Authorization      string
		Type               string `json:"type"`
		Model              string `json:"model"`
		PreviousResponseID string `json:"previous_response_id"`
		ServiceTier        string `json:"service_tier"`
	}
	received := make(chan upstreamRequest, 3)
	fixture := newResponsesWSBillingTest(t, `param("service_tier") == "priority" ? tier("priority", p * 4) : tier("base", p * 2)`, func(ws *websocket.Conn, r *http.Request) {
		for index := 1; ; index++ {
			_, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			var event upstreamRequest
			if !assert.NoError(t, common.Unmarshal(data, &event)) {
				return
			}
			event.Authorization = r.Header.Get("Authorization")
			received <- event
			if index == 2 {
				duplicate := `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(duplicate))) {
					return
				}
			}
			terminal := fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_%d","status":"completed","model":"ws-billing","output":[],"usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`, index)
			if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(terminal))) {
				return
			}
		}
	})
	client, user, token := fixture.client, fixture.user, fixture.token

	for index, payload := range []string{
		`{"type":"response.create","model":"ws-billing","input":"first","service_tier":"default"}`,
		`{"type":"response.create","model":"ws-billing","input":"second","previous_response_id":"resp_1","service_tier":"priority"}`,
	} {
		require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(payload)))
		require.NoError(t, client.SetReadDeadline(time.Now().Add(3*time.Second)))
		_, data, err := client.ReadMessage()
		require.NoError(t, err)
		var terminal struct {
			Type     string `json:"type"`
			Response struct {
				ID string `json:"id"`
			} `json:"response"`
		}
		require.NoError(t, common.Unmarshal(data, &terminal))
		require.Equal(t, "response.completed", terminal.Type, "unexpected response: %s", data)
		assert.Equal(t, fmt.Sprintf("resp_%d", index+1), terminal.Response.ID)
		observed := <-received
		assert.Equal(t, "Bearer upstream-first", observed.Authorization)
		assert.Equal(t, "gpt-4o", observed.Model)
		assert.Equal(t, "response.create", observed.Type)
		if index == 0 {
			assert.Empty(t, observed.PreviousResponseID)
			assert.Equal(t, "default", observed.ServiceTier)
		} else {
			assert.Equal(t, "resp_1", observed.PreviousResponseID)
			assert.Equal(t, "priority", observed.ServiceTier)
		}
	}

	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"exhausted"}`)))
	require.NoError(t, client.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, data, err := client.ReadMessage()
	require.NoError(t, err)
	var rejection struct {
		Type   string `json:"type"`
		Status int    `json:"status"`
	}
	require.NoError(t, common.Unmarshal(data, &rejection))
	assert.Equal(t, "error", rejection.Type)
	assert.Equal(t, http.StatusUnauthorized, rejection.Status)
	assert.Equal(t, int32(1), fixture.connections.Load())
	assert.Empty(t, received, "exhausted token must be rejected before contacting upstream")
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).Order("id").Find(&logs).Error)
	require.Len(t, logs, 2)
	for index, expectedQuota := range []int{1000, 2000} {
		assert.Equal(t, expectedQuota, logs[index].Quota)
		assert.Equal(t, fmt.Sprintf("responses-ws-billing-ws-%d", index), logs[index].RequestId)
		assert.Equal(t, 1000, logs[index].PromptTokens)
		assert.Equal(t, 10, logs[index].CompletionTokens)
	}
	// Routing decisions are persisted per request: the first create selects a
	// channel, later creates on the same connection reuse it as a pin.
	for index, wantDecision := range []string{"attempt:channel_selected", "select:pinned_channel"} {
		var other struct {
			AdminInfo struct {
				RequestPolicy []struct {
					ChannelID int `json:"channel_id"`
					Decision  struct {
						Action string `json:"action"`
						Reason string `json:"reason"`
					} `json:"decision"`
				} `json:"request_policy"`
			} `json:"admin_info"`
		}
		require.NoError(t, common.UnmarshalJsonStr(logs[index].Other, &other))
		var decisions []string
		for _, event := range other.AdminInfo.RequestPolicy {
			assert.Equal(t, fixture.channel.Id, event.ChannelID)
			decisions = append(decisions, event.Decision.Action+":"+event.Decision.Reason)
		}
		assert.Contains(t, decisions, wantDecision, "request %d policy events: %v", index, decisions)
	}
	require.NoError(t, model.DB.First(token, token.Id).Error)
	require.NoError(t, model.DB.First(user, user.Id).Error)
	assert.Zero(t, token.RemainQuota)
	assert.Equal(t, 3000, token.UsedQuota)
	assert.Equal(t, 97000, user.Quota)
	assert.Equal(t, 3000, user.UsedQuota)
}

// Both transports must reach the same upstream target with the same
// credential placement and settle identically for every supported channel type.
func TestResponsesWebSocketDialsNativeResponsesChannelTypes(t *testing.T) {
	type upstreamTarget struct {
		Path, Authorization, QueryKey string
	}
	queryAuthRoute := dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{
		IncomingPath: "/v1/responses", UpstreamPath: "/upstream/responses",
		Auth: &dto.AdvancedCustomRouteAuth{Type: dto.AdvancedCustomAuthTypeQuery, Name: "api_key", Value: "{api_key}"},
	}}}}
	bearer := func(key string) upstreamTarget {
		return upstreamTarget{Path: "/v1/responses", Authorization: "Bearer " + key}
	}
	for _, tc := range []struct {
		name          string
		channelType   int
		otherSettings dto.ChannelOtherSettings
		want          func(key string) upstreamTarget
	}{
		{name: "new api", channelType: constant.ChannelTypeNewAPI, want: bearer},
		{name: "sub2api", channelType: constant.ChannelTypeSub2API, want: bearer},
		{name: "advanced custom query auth", channelType: constant.ChannelTypeAdvancedCustom, otherSettings: queryAuthRoute, want: func(key string) upstreamTarget {
			return upstreamTarget{Path: "/upstream/responses", QueryKey: key}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const terminal = `{"type":"response.completed","response":{"id":"first","status":"completed","usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`
			targets := make(chan upstreamTarget, 2)
			observe := func(r *http.Request) {
				targets <- upstreamTarget{Path: r.URL.Path, Authorization: r.Header.Get("Authorization"), QueryKey: r.URL.Query().Get("api_key")}
			}
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, r *http.Request) {
				observe(r)
				if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
					return
				}
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(terminal))) {
					return
				}
				_, _, _ = ws.ReadMessage()
			})
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				observe(r)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", terminal)
			}
			fixture.channel.SetOtherSettings(tc.otherSettings)
			require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{"type": tc.channelType, "settings": fixture.channel.OtherSettings}).Error)

			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
			assert.Equal(t, "response.completed", readResponsesWSTestEvent(t, fixture.client)["type"])
			assert.Equal(t, tc.want("upstream-first"), <-targets)

			request, err := http.NewRequest(http.MethodPost, fixture.gatewayURL+"/v1/responses", strings.NewReader(`{"model":"ws-billing","input":"hi","stream":true}`))
			require.NoError(t, err)
			request.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
			request.Header.Set("Content-Type", "application/json")
			response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
			require.NoError(t, err)
			body, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
			assert.Equal(t, http.StatusOK, response.StatusCode)
			assert.Contains(t, string(body), terminal)
			select {
			case <-fixture.httpDone:
			case <-time.After(3 * time.Second):
				t.Fatal("HTTP request did not finish")
			}
			// The polling multi-key channel rotates to its second key for the HTTP request.
			assert.Equal(t, tc.want("upstream-second"), <-targets)
			fixture.closeAndWait(t)
			assertResponsesWSAccounting(t, fixture, []int{1000, 1000})
		})
	}
}

func TestResponsesWebSocketDisconnectSettlesDeliveredOutputOnce(t *testing.T) {
	fixture := newResponsesWSBillingTest(t, `tier("output", c * 2)`, func(ws *websocket.Conn, _ *http.Request) {
		if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		for _, event := range []string{
			`{"type":"response.created","response":{"id":"partial","status":"in_progress"}}`,
			`{"type":"response.output_text.delta","delta":"hello"}`,
		} {
			if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
				return
			}
		}
		_, _, _ = ws.ReadMessage()
	})
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi","max_output_tokens":1}`)))
	assert.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
	delta := readResponsesWSTestEvent(t, fixture.client)
	require.Equal(t, "response.output_text.delta", delta["type"])
	assert.Equal(t, "hello", delta["delta"])
	fixture.closeAndWait(t)
	assertResponsesWSAccounting(t, fixture, []int{1})
	keys, err := common.RDB.Keys(context.Background(), "perf:ws-billing:*").Result()
	require.NoError(t, err)
	assert.Empty(t, keys, "client cancellation must not affect model health")
}

func TestResponsesWebSocketControlErrorDoesNotFinishActiveRequest(t *testing.T) {
	for _, eventType := range []string{"response.cancel", "response.interrupt"} {
		t.Run(eventType, func(t *testing.T) {
			control := fmt.Sprintf(`{"type":%q,"response_id":"wrong"}`, eventType)
			complete := make(chan struct{})
			defer close(complete)
			allowCreated := make(chan struct{}, 1)
			defer close(allowCreated)
			receivedCreate := make(chan struct{}, 1)
			fixture := newResponsesWSBillingTest(t, `tier("base", p * 2)`, func(ws *websocket.Conn, _ *http.Request) {
				_, create, err := ws.ReadMessage()
				if !assert.NoError(t, err) || !assert.Contains(t, string(create), `"type":"response.create"`) {
					return
				}
				receivedCreate <- struct{}{}
				<-allowCreated
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"active","status":"in_progress"}}`))) {
					return
				}
				_, receivedControl, err := ws.ReadMessage()
				if !assert.NoError(t, err) || !assert.JSONEq(t, control, string(receivedControl)) {
					return
				}
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"response_not_found","message":"No such response"}}`))) {
					return
				}
				<-complete
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"active","status":"completed","usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`))) {
					return
				}
				_, _, _ = ws.ReadMessage()
			})
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
			select {
			case <-receivedCreate:
			case <-time.After(3 * time.Second):
				t.Fatal("upstream did not receive the initial request")
			}
			// Queue cancellation before the upstream accepts the response. The following
			// conflict is an acknowledgement that the client loop processed both frames.
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(control)))
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"before-acceptance"}`)))
			assert.Equal(t, float64(http.StatusConflict), readResponsesWSTestEvent(t, fixture.client)["status"])
			allowCreated <- struct{}{}
			assert.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
			cancelError := readResponsesWSTestEvent(t, fixture.client)
			assert.Equal(t, "error", cancelError["type"])
			assert.Equal(t, float64(http.StatusBadRequest), cancelError["status"])
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"overlapping","stream_id":"other","event_id":"busy"}`)))
			conflict := readResponsesWSTestEvent(t, fixture.client)
			assert.Equal(t, "error", conflict["type"])
			assert.Equal(t, float64(http.StatusConflict), conflict["status"])
			assert.Equal(t, "other", conflict["stream_id"])
			assert.Equal(t, "busy", conflict["event_id"])
			complete <- struct{}{}
			assert.Equal(t, "response.completed", readResponsesWSTestEvent(t, fixture.client)["type"])
			fixture.closeAndWait(t)
			assertResponsesWSAccounting(t, fixture, []int{1000})
		})
	}
}

func TestResponsesWebSocketInterruptLifecycle(t *testing.T) {
	for _, terminalType := range []string{"response.completed", "response.incomplete"} {
		t.Run(terminalType, func(t *testing.T) {
			finish := make(chan struct{}, 1)
			defer close(finish)
			interrupt := `{"type":"response.interrupt","event_id":"interrupt_1","response_id":"first","mode":"discard_partial_items","extension":{"keep":false}}`
			fixture := newResponsesWSBillingTest(t, `tier("base", p * 2)`, func(ws *websocket.Conn, _ *http.Request) {
				if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
					return
				}
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"first","status":"in_progress"}}`))) {
					return
				}
				_, control, err := ws.ReadMessage()
				if !assert.NoError(t, err) || !assert.Equal(t, interrupt, string(control), "forward the original interrupt without rewriting its fields") {
					return
				}
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.interrupt.accepted","response_id":"first"}`))) {
					return
				}
				<-finish
				terminal := fmt.Sprintf(`{"type":%q,"response":{"id":"first","status":%q,"usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`, terminalType, strings.TrimPrefix(terminalType, "response."))
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(terminal))) {
					return
				}
				_, next, err := ws.ReadMessage()
				if !assert.NoError(t, err) || !assert.Contains(t, string(next), `"type":"response.create"`, "a late interrupt must not reach upstream") {
					return
				}
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"second","status":"in_progress"}}`))) {
					return
				}
				<-finish
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"second","status":"completed","usage":{"input_tokens":500,"output_tokens":10,"total_tokens":510}}}`))) {
					return
				}
				_, _, err = ws.ReadMessage()
				assert.True(t, websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseAbnormalClosure), "unexpected upstream control after completion: %v", err)
			})

			// Unknown targets on an idle connection still fail without starting a request.
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(interrupt)))
			idleError := readResponsesWSTestEvent(t, fixture.client)
			assert.Equal(t, float64(http.StatusBadRequest), idleError["status"])
			assert.Equal(t, "interrupt_1", idleError["event_id"])
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
			require.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
			for _, invalid := range []string{
				`{"type":"response.interrupt","event_id":"bad_interrupt"}`,
				`{"type":"response.interrupt","event_id":"bad_interrupt","response_id":" "}`,
				`{"type":"response.interrupt","event_id":"bad_interrupt","response_id":123}`,
			} {
				require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(invalid)))
				invalidError := readResponsesWSTestEvent(t, fixture.client)
				assert.Equal(t, float64(http.StatusBadRequest), invalidError["status"])
				assert.Equal(t, "bad_interrupt", invalidError["event_id"])
			}
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(interrupt)))
			accepted := readResponsesWSTestEvent(t, fixture.client)
			require.Equal(t, "response.interrupt.accepted", accepted["type"])
			assert.Equal(t, "first", accepted["response_id"])
			// An interrupt acknowledgement is not a terminal event or a refund.
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"overlapping"}`)))
			assert.Equal(t, float64(http.StatusConflict), readResponsesWSTestEvent(t, fixture.client)["status"])
			finish <- struct{}{}
			require.Equal(t, terminalType, readResponsesWSTestEvent(t, fixture.client)["type"])

			// Ignore late interrupts for the previous terminal response both while
			// idle and while a subsequent response owns the persistent connection.
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(interrupt)))
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"next"}`)))
			require.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(interrupt)))
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"overlapping"}`)))
			assert.Equal(t, float64(http.StatusConflict), readResponsesWSTestEvent(t, fixture.client)["status"])
			finish <- struct{}{}
			require.Equal(t, "response.completed", readResponsesWSTestEvent(t, fixture.client)["type"])
			fixture.closeAndWait(t)
			assert.Equal(t, int32(1), fixture.connections.Load())
			assertResponsesWSAccounting(t, fixture, []int{1000, 500})
		})
	}
}

func TestResponsesWebSocketInterruptAcknowledgementMatchesControl(t *testing.T) {
	for _, tc := range []struct {
		name, controlType, firstControl, acknowledgement string
		resolved                                         bool
	}{
		{name: "response ID", controlType: "response.interrupt", acknowledgement: `{"type":"response.interrupt.accepted","response_id":"active"}`, resolved: true},
		{name: "failed acknowledgement", controlType: "response.interrupt", acknowledgement: `{"type":"response.interrupt.failed","response_id":"active","error":{"code":"interrupt_not_supported"}}`, resolved: true},
		{name: "codex frame with server event ID", firstControl: `{"type":"response.interrupt","response_id":"active","mode":"discard_partial_items"}`, acknowledgement: `{"type":"response.interrupt.accepted","event_id":"evt_srv_1","response_id":"active"}`, resolved: true},
		{name: "codex frame with failed server event ID", firstControl: `{"type":"response.interrupt","response_id":"active","mode":"discard_partial_items"}`, acknowledgement: `{"type":"response.interrupt.failed","event_id":"evt_srv_2","response_id":"active"}`, resolved: true},
		{name: "control event ID", controlType: "response.interrupt", acknowledgement: `{"type":"response.interrupt.accepted","event_id":"control_1"}`, resolved: true},
		{name: "matching IDs", controlType: "response.interrupt", acknowledgement: `{"type":"response.interrupt.accepted","event_id":"control_1","response_id":"active","stream_id":"stream"}`, resolved: true},
		{name: "server event ID with matching response", controlType: "response.interrupt", acknowledgement: `{"type":"response.interrupt.accepted","event_id":"evt_srv_3","response_id":"active"}`, resolved: true},
		{name: "different response", controlType: "response.interrupt", acknowledgement: `{"type":"response.interrupt.accepted","event_id":"control_1","response_id":"other"}`},
		{name: "different control event without response", controlType: "response.interrupt", acknowledgement: `{"type":"response.interrupt.accepted","event_id":"other"}`},
		{name: "different stream", controlType: "response.interrupt", acknowledgement: `{"type":"response.interrupt.accepted","event_id":"control_1","response_id":"active","stream_id":"other"}`},
		{name: "uncorrelated", controlType: "response.interrupt", acknowledgement: `{"type":"response.interrupt.accepted"}`},
		{name: "pending cancel", controlType: "response.cancel", acknowledgement: `{"type":"response.interrupt.accepted","event_id":"control_1","response_id":"active"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			finish := make(chan struct{}, 1)
			defer close(finish)
			first := tc.firstControl
			if first == "" {
				first = fmt.Sprintf(`{"type":%q,"event_id":"control_1","response_id":"active","stream_id":"stream"}`, tc.controlType)
			}
			second := `{"type":"response.interrupt","event_id":"control_2","response_id":"active","stream_id":"stream"}`
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
				if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
					return
				}
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"active","status":"in_progress"}}`))) {
					return
				}
				_, control, err := ws.ReadMessage()
				if !assert.NoError(t, err) || !assert.Equal(t, first, string(control)) {
					return
				}
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(tc.acknowledgement))) {
					return
				}
				if tc.resolved {
					_, control, err = ws.ReadMessage()
					if !assert.NoError(t, err) || !assert.Equal(t, second, string(control)) {
						return
					}
				}
				<-finish
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"active","status":"completed"}}`))) {
					return
				}
				_, _, err = ws.ReadMessage()
				assert.True(t, websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseAbnormalClosure), "unrelated acknowledgement must not forward a second control: %v", err)
			})
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi","stream_id":"stream"}`)))
			require.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(first)))
			require.NoError(t, fixture.client.SetReadDeadline(time.Now().Add(3*time.Second)))
			_, acknowledgement, err := fixture.client.ReadMessage()
			require.NoError(t, err)
			assert.Equal(t, tc.acknowledgement, string(acknowledgement))
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(second)))
			if !tc.resolved {
				rejected := readResponsesWSTestEvent(t, fixture.client)
				require.Equal(t, "error", rejected["type"])
				assert.Equal(t, float64(http.StatusBadRequest), rejected["status"])
				assert.Equal(t, "control_2", rejected["event_id"])
			}
			finish <- struct{}{}
			require.Equal(t, "response.completed", readResponsesWSTestEvent(t, fixture.client)["type"])
			fixture.closeAndWait(t)
			assertResponsesWSAccounting(t, fixture, []int{1000})
		})
	}
}

func TestResponsesWebSocketPreAcceptanceInterruptDoesNotBillPromptOnDisconnect(t *testing.T) {
	for _, event := range []string{
		`{"type":"response.interrupt.accepted","response_id":"previous"}`,
		`{"type":"response.interrupt.failed","response_id":"previous","error":{"code":"interrupt_not_supported"}}`,
	} {
		t.Run(event, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("base", p * 2000)`, func(ws *websocket.Conn, _ *http.Request) {
				if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
					return
				}
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
					return
				}
				_, _, _ = ws.ReadMessage()
			})
			constant.CountToken = true
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hello world"}`)))
			require.NoError(t, fixture.client.SetReadDeadline(time.Now().Add(3*time.Second)))
			_, got, err := fixture.client.ReadMessage()
			require.NoError(t, err)
			assert.Equal(t, event, string(got))
			fixture.closeAndWait(t)
			assertResponsesWSAccounting(t, fixture, []int{0})
		})
	}
}

func TestResponsesWebSocketInitialUpstreamRejectionRefundsReservation(t *testing.T) {
	for _, tc := range []struct {
		name, upstream, wantType, wantMessage string
		status                                int
		beforeRejection                       string
	}{
		{name: "structured error", upstream: `{"type":"error","response_id":"rejected","status":400,"error":{"type":"invalid_request_error","code":"invalid_input","message":"Invalid input"}}`, status: http.StatusBadRequest, wantType: "invalid_request_error", wantMessage: "Invalid input"},
		// A frame without an error object is still reported as a request error.
		{name: "bare error", upstream: `{"type":"error","status":500,"message":"upstream rejected"}`, status: http.StatusInternalServerError, wantType: "invalid_request_error", wantMessage: "upstream rejected"},
		{name: "interrupt before rejection", beforeRejection: `{"type":"response.interrupt","response_id":"previous"}`, upstream: `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"invalid_input","message":"Invalid input"}}`, status: http.StatusBadRequest, wantType: "invalid_request_error", wantMessage: "Invalid input"},
		{name: "interrupt acknowledgement before rejection", beforeRejection: `{"type":"response.interrupt.accepted","response_id":"previous"}`, upstream: `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"invalid_input","message":"Invalid input"}}`, status: http.StatusBadRequest, wantType: "invalid_request_error", wantMessage: "Invalid input"},
		{name: "interrupt failure before rejection", beforeRejection: `{"type":"response.interrupt.failed","response_id":"previous","error":{"code":"interrupt_not_supported"}}`, upstream: `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"invalid_input","message":"Invalid input"}}`, status: http.StatusBadRequest, wantType: "invalid_request_error", wantMessage: "Invalid input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preConsumed := make(chan int, 1)
			tokenID := make(chan int, 1)
			// Pre-consume no longer estimates completion tokens, so an output-priced expression reserves nothing to refund.
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
				if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
					return
				}
				var token model.Token
				if !assert.NoError(t, model.DB.First(&token, <-tokenID).Error) {
					return
				}
				preConsumed <- token.RemainQuota
				if tc.beforeRejection != "" && !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(tc.beforeRejection))) {
					return
				}
				if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(tc.upstream))) {
					return
				}
				_, _, _ = ws.ReadMessage()
			})
			tokenID <- fixture.token.Id
			// Refund is asynchronous. Observe committed token writes instead of waiting
			// a fixed delay or returning while its worker still uses the test database.
			updates := make(chan struct{}, 4)
			require.NoError(t, model.DB.Callback().Update().After("gorm:commit_or_rollback_transaction").Register("responses-ws-refund", func(tx *gorm.DB) {
				if tx.Error == nil && tx.Statement.Table == "tokens" {
					select {
					case updates <- struct{}{}:
					default:
					}
				}
			}))
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi","max_output_tokens":10}`)))
			if tc.beforeRejection != "" {
				require.NoError(t, fixture.client.SetReadDeadline(time.Now().Add(3*time.Second)))
				_, acknowledgement, err := fixture.client.ReadMessage()
				require.NoError(t, err)
				assert.Equal(t, tc.beforeRejection, string(acknowledgement), "interrupt events must still reach the client unchanged")
			}
			rejection := readResponsesWSTestEvent(t, fixture.client)
			assert.Equal(t, "error", rejection["type"])
			assert.Equal(t, float64(tc.status), rejection["status"])
			rejectionError, _ := rejection["error"].(map[string]any)
			assert.Equal(t, tc.wantType, rejectionError["type"])
			assert.Equal(t, tc.wantMessage, rejectionError["message"])
			assert.Equal(t, 2000, <-preConsumed, "the rejected request reserved quota before contacting upstream")
			deadline := time.NewTimer(3 * time.Second)
			defer deadline.Stop()
			for {
				require.NoError(t, model.DB.First(fixture.token, fixture.token.Id).Error)
				if fixture.token.RemainQuota == 3000 {
					break
				}
				select {
				case <-updates:
				case <-deadline.C:
					t.Fatal("initial rejection did not refund the token reservation")
				}
			}
			fixture.closeAndWait(t)
			assertResponsesWSAccounting(t, fixture, nil)
		})
	}
}

func TestClaudeResponsesFailureFixedPrice(t *testing.T) {
	for _, tc := range []struct {
		name   string
		output bool
		quotas []int
	}{
		{name: "refund after creation"},
		{name: "charge once after output", output: true, quotas: []int{1000}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, nil)
			require.NoError(t, model.DB.Model(fixture.channel).Update("type", constant.ChannelTypeAnthropic).Error)
			var attempts atomic.Int32
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				var token model.Token
				if assert.NoError(t, model.DB.First(&token, fixture.token.Id).Error) {
					assert.Equal(t, 2000, token.RemainQuota, "the fixed price is reserved before the request")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, `data: {"type":"message_start","message":{"id":"m1","model":"claude-test","usage":{"input_tokens":12,"output_tokens":1}}}`+"\n\n")
				if tc.output {
					_, _ = fmt.Fprint(w, `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}`+"\n\n")
				}
				_, _ = fmt.Fprint(w, `data: {"type":"error","error":{"type":"overloaded_error","message":"dial tcp backend.test:8080: i/o timeout"}}`+"\n\n")
			}
			request, err := http.NewRequest(http.MethodPost, fixture.gatewayURL+"/v1/responses", strings.NewReader(`{"model":"ws-billing","input":"hello","stream":true}`))
			require.NoError(t, err)
			request.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
			request.Header.Set("Content-Type", "application/json")
			response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
			require.NoError(t, err)
			body, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
			require.Equal(t, http.StatusOK, response.StatusCode, string(body))
			assert.Equal(t, int32(1), attempts.Load())
			assert.Equal(t, 1, strings.Count(string(body), "event: error\n"))
			assert.Equal(t, 1, strings.Count(string(body), "event: response.failed\n"))
			assert.NotContains(t, string(body), "[DONE]")
			assert.NotContains(t, string(body), "backend.test")
			assert.Equal(t, 2, strings.Count(string(body), "Network connection failed or server not responding"))
			if tc.output {
				var log model.Log
				require.NoError(t, model.LOG_DB.Where("token_id = ? AND type = ?", fixture.token.Id, model.LogTypeConsume).Take(&log).Error)
				assert.NotContains(t, log.Other, "backend.test")
				assert.Contains(t, log.Other, "Network connection failed or server not responding")
			} else {
				// Refund runs asynchronously and restores the token after the wallet.
				require.EventuallyWithT(t, func(check *assert.CollectT) {
					var token model.Token
					require.NoError(check, model.DB.First(&token, fixture.token.Id).Error)
					assert.Equal(check, 3000, token.RemainQuota)
				}, 3*time.Second, 10*time.Millisecond)
			}
			assertResponsesWSAccounting(t, fixture, tc.quotas)
		})
	}
}

func TestResponsesEmptyFailureBilling(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousErrorLog := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = false
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLog })

	const created = `{"type":"response.created","response":{"id":"r","status":"in_progress"}}`
	const failed = `{"type":"response.failed","response":{"id":"r","status":"failed","usage":{"input_tokens":60101,"output_tokens":0,"total_tokens":60101}}}`
	const incomplete = `{"type":"response.incomplete","response":{"id":"r","status":"incomplete","output":[]}}`
	const price = `tier("0_272k", p * 2 + c * 10)`
	for _, transport := range []string{"http-sse", "websocket"} {
		for _, tc := range []struct {
			name, expression       string
			events                 []string
			noCharge, emptyFailure bool
			wantQuota              int
		}{
			{name: "charge input by default", expression: price, events: []string{created, failed}, emptyFailure: true, wantQuota: 9616},
			{name: "waive input", expression: price, events: []string{created, failed}, noCharge: true, emptyFailure: true},
			{name: "search placeholder before failure", expression: price, events: []string{created, `{"type":"response.output_item.added","item":{"type":"web_search_call","status":"in_progress"}}`, failed}, noCharge: true, emptyFailure: true},
			{name: "refund reservation", expression: `tier("request", fixed(0.0125))`, events: []string{created, incomplete}, noCharge: true, emptyFailure: true},
			{name: "reasoning before failure", expression: price, events: []string{created, `{"type":"response.output_item.done","item":{"type":"reasoning","summary":[],"encrypted_content":"opaque"}}`, failed}, noCharge: true, wantQuota: 9616},
			{name: "bill delivered output despite reported zero", expression: price, events: []string{created, `{"type":"response.output_text.delta","delta":"hello"}`, failed}, noCharge: true, wantQuota: 9617},
		} {
			t.Run(transport+"/"+tc.name, func(t *testing.T) {
				fixture := newResponsesWSBillingTest(t, tc.expression, func(ws *websocket.Conn, _ *http.Request) {
					if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
						return
					}
					for _, event := range tc.events {
						if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
							return
						}
					}
					_, _, _ = ws.ReadMessage()
				}, tc.events...)
				require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_ratio_setting.group_ratio": `{"default":0.16}`}))
				require.NoError(t, model.DB.Model(fixture.token).Update("remain_quota", 20000).Error)
				fixture.channel.SetSetting(dto.ChannelSettings{ResponsesWebSocketEnabled: true, NoChargeEmptyFailure: tc.noCharge})
				require.NoError(t, model.DB.Model(fixture.channel).Update("setting", fixture.channel.Setting).Error)

				if transport == "http-sse" {
					request, err := http.NewRequest(http.MethodPost, fixture.gatewayURL+"/v1/responses", strings.NewReader(`{"model":"ws-billing","input":"hi","stream":true}`))
					require.NoError(t, err)
					request.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
					request.Header.Set("Content-Type", "application/json")
					response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
					require.NoError(t, err)
					body, err := io.ReadAll(response.Body)
					require.NoError(t, err)
					require.NoError(t, response.Body.Close())
					require.Equal(t, http.StatusOK, response.StatusCode)
					assert.Equal(t, len(tc.events), strings.Count(string(body), "data: "), "no retry or extra error after a terminal")
					for _, event := range tc.events {
						assert.Contains(t, string(body), event)
					}
				} else {
					require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
					for _, event := range tc.events {
						actual, err := common.Marshal(readResponsesWSTestEvent(t, fixture.client))
						require.NoError(t, err)
						assert.JSONEq(t, event, string(actual))
					}
				}
				fixture.closeAndWait(t)
				require.NoError(t, service.WaitBillingRefunds(t.Context()))
				require.NoError(t, model.DB.First(fixture.user, fixture.user.Id).Error)
				require.NoError(t, model.DB.First(fixture.token, fixture.token.Id).Error)
				assert.Equal(t, 100000-tc.wantQuota, fixture.user.Quota)
				assert.Equal(t, 20000-tc.wantQuota, fixture.token.RemainQuota)
				assert.Equal(t, tc.wantQuota, fixture.user.UsedQuota)
				assert.Equal(t, tc.wantQuota, fixture.token.UsedQuota)
				require.NoError(t, model.DB.First(fixture.channel, fixture.channel.Id).Error)
				assert.EqualValues(t, tc.wantQuota, fixture.channel.UsedQuota)
				if tc.wantQuota == 0 {
					assert.Zero(t, fixture.user.RequestCount)
				}
				var logs []model.Log
				require.NoError(t, model.LOG_DB.Where("token_id = ?", fixture.token.Id).Find(&logs).Error)
				require.Len(t, logs, 1)
				assert.Equal(t, model.LogTypeConsume, logs[0].Type)
				assert.Equal(t, tc.wantQuota, logs[0].Quota)
				var other map[string]any
				require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &other))
				assert.Equal(t, tc.emptyFailure, other["empty_failure"] == true)
				stream, ok := other["stream_status"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, "error", stream["status"])
			})
		}
	}
}

func (fixture *responsesWSBillingTest) relayTextEvents(t *testing.T, format types.RelayFormat, stream bool, upstreamPath string, events []string) *httptest.ResponseRecorder {
	t.Helper()
	var attempts atomic.Int32
	fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		assert.Equal(t, upstreamPath, r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}
	recorder := fixture.relayText(t, format, stream)
	assert.Equal(t, int32(1), attempts.Load(), "settling a stream must not replay the request")
	return recorder
}

func (fixture *responsesWSBillingTest) relayText(t *testing.T, format types.RelayFormat, stream bool) *httptest.ResponseRecorder {
	t.Helper()
	constant.CountToken = true
	path := "/v1/chat/completions"
	requestBody := fmt.Sprintf(`{"model":"ws-billing","stream":%t,"max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`, stream)
	switch format {
	case types.RelayFormatClaude:
		path = "/v1/messages"
	case types.RelayFormatGemini:
		path = "/v1beta/models/ws-billing:generateContent"
		if stream {
			path = "/v1beta/models/ws-billing:streamGenerateContent"
		}
		requestBody = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
	case types.RelayFormatOpenAIResponses:
		path = "/v1/responses"
		requestBody = fmt.Sprintf(`{"model":"ws-billing","stream":%t,"input":"hello"}`, stream)
	}
	return fixture.relayHTTP(t, format, path, requestBody)
}

// Gin's c.Stream calls CloseNotify even for a client that stays connected.
type relayStreamRecorder struct{ *httptest.ResponseRecorder }

func (relayStreamRecorder) CloseNotify() <-chan bool { return nil }

func (fixture *responsesWSBillingTest) relayHTTP(t *testing.T, format types.RelayFormat, path, requestBody string) *httptest.ResponseRecorder {
	t.Helper()
	engine := gin.New()
	engine.POST(path, middleware.TokenAuth(), middleware.Distribute(), func(c *gin.Context) { Relay(c, format) })
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(requestBody))
	req.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(relayStreamRecorder{recorder}, req)
	require.NoError(t, service.WaitBillingRefunds(t.Context()))
	return recorder
}

func TestChatAndClaudeEmptyFailureBilling(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousErrorLog := constant.ErrorLogEnabled
	previousPolicy := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	constant.ErrorLogEnabled = false
	t.Cleanup(func() {
		constant.ErrorLogEnabled = previousErrorLog
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = previousPolicy
	})
	const tool = "billing_lookup"
	operation_setting.SetToolPriceForTest(tool, 1)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest(tool) })
	const chat = "/v1/chat/completions"
	const messages = "/v1/messages"
	const responses = "/v1/responses"
	const role = `{"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`
	const input = `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":0,"total_tokens":1000}}`
	const chatError = `{"error":{"type":"server_error","message":"Overloaded"}}`
	const start = `{"type":"message_start","message":{"id":"m1","model":"gpt-4o","usage":{"input_tokens":1000,"output_tokens":0}}}`
	const created = `{"type":"response.created","response":{"id":"r","status":"in_progress"}}`
	const incomplete = `{"type":"response.incomplete","response":{"id":"r","status":"incomplete","output":[],"usage":{"input_tokens":1000,"output_tokens":0}}}`
	for _, tc := range []struct {
		name, path      string
		events          []string
		upstream        string
		upstreamFailure bool
		wantQuota       int
		wantMessage     string
	}{
		{name: "chat empty text part", path: chat, events: []string{`{"choices":[{"delta":{"content":[{"type":"text","text":""}]}}]}`, input}},
		{name: "responses via claude cut short", path: responses, upstream: messages, events: []string{start}},
		{name: "responses via claude normal stop", path: responses, upstream: messages, events: []string{start, `{"type":"message_stop"}`}, wantQuota: 1000},
		{name: "chat via claude hidden reasoning", path: chat, upstream: messages, events: []string{start, `{"type":"content_block_start","index":0,"content_block":{"type":"redacted_thinking","data":"opaque"}}`}, wantQuota: 1000},
		{name: "chat via responses encrypted reasoning", path: chat, upstream: responses, events: []string{created, `{"type":"response.output_item.done","item":{"type":"reasoning","summary":[],"encrypted_content":"opaque"}}`, incomplete}, wantQuota: 1000},
		{name: "responses via chat tool counted once", path: responses, upstream: chat, events: []string{role, `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"fn","type":"function","function":{"name":"billing_lookup","arguments":"{}"}}]}}]}`, input}, wantQuota: 1500},
		{name: "chat input only", path: chat, events: []string{role, input}},
		{name: "responses via chat cut short", path: responses, upstream: chat, events: []string{role, input}},
		{name: "responses via chat normal stop", path: responses, upstream: chat, events: []string{role, `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, input, "[DONE]"}, wantQuota: 1000},
		{name: "chat failure finish reason", path: chat, events: []string{role, `{"choices":[{"index":0,"delta":{},"finish_reason":"error"}]}`, input, "[DONE]"}},
		{name: "chat inline error", path: chat, events: []string{role, input, chatError, "[DONE]"}, wantMessage: "Overloaded"},
		{name: "chat error before usage", path: chat, events: []string{role, chatError, input, "[DONE]"}, wantMessage: "Overloaded"},
		{name: "chat error after output", path: chat, events: []string{role, `{"choices":[{"delta":{"content":"hello"}}]}`, chatError, input, "[DONE]"}, wantQuota: 1000, wantMessage: "Overloaded"},
		{name: "claude startup only", path: messages, events: []string{start}},
		{name: "claude explicit error", upstreamFailure: true, path: messages, events: []string{start, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}, wantMessage: "Overloaded"},
		{name: "chat via responses cut short", path: chat, upstream: responses, events: []string{created}},
		{name: "claude via responses incomplete", path: messages, upstream: responses, events: []string{created, incomplete}},
		{name: "chat delivered tool", path: chat, events: []string{role, `{"choices":[{"delta":{"tool_calls":[{"id":"call1","type":"function","function":{"name":"lookup","arguments":"{}"}}]}}]}`, input}, wantQuota: 1000},
		{name: "claude completed empty", path: messages, events: []string{start, `{"type":"message_stop"}`}, wantQuota: 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
				Enabled: tc.upstream == responses, AllChannels: true, ModelPatterns: []string{"^ws-billing$"},
			}
			fixture := newResponsesWSBillingTest(t, `tier("input", p * 2)`, nil)
			format := types.RelayFormatOpenAI
			switch tc.path {
			case messages:
				format = types.RelayFormatClaude
			case responses:
				format = types.RelayFormatOpenAIResponses
			}
			channelType := constant.ChannelTypeOpenAI
			upstreamPath := tc.upstream
			if upstreamPath == "" {
				upstreamPath = tc.path
			}
			switch upstreamPath {
			case messages:
				channelType = constant.ChannelTypeAnthropic
			case chat:
				if tc.path == responses {
					channelType = constant.ChannelTypeAdvancedCustom
					fixture.channel.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{
						Routes: []dto.AdvancedCustomRoute{{IncomingPath: responses, UpstreamPath: chat, Converter: relayconvert.ConverterOpenAIResponsesToOpenAIChat}},
					}})
				}
			}
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
			require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{
				"type": channelType, "setting": fixture.channel.Setting, "settings": fixture.channel.OtherSettings,
			}).Error)
			recorder := fixture.relayTextEvents(t, format, true, upstreamPath, tc.events)
			body := recorder.Body.String()
			if tc.wantMessage != "" {
				assert.Equal(t, 1, strings.Count(body, tc.wantMessage), body)
			}
			if tc.upstreamFailure {
				assertResponsesWSAccounting(t, fixture, nil)
				assert.Equal(t, 1, strings.Count(body, "event: error\n"), body)
				return
			}
			assertResponsesWSAccounting(t, fixture, []int{tc.wantQuota})
			assert.Equal(t, http.StatusOK, recorder.Code)
			if tc.wantMessage == "" {
				assert.NotContains(t, body, `"error":`)
			}
			switch tc.path {
			case chat:
				assert.Equal(t, 1, strings.Count(body, "[DONE]"), body)
			case responses:
				assert.Equal(t, 1, strings.Count(body, "event: response.completed\n"), body)
			case messages:
				assert.NotContains(t, body, "event: error\n")
			}
		})
	}
}

func TestGeminiEmptyFailureBilling(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousErrorLog := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = false
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLog })
	const searchPrice = "google_search:ws-billing*"
	operation_setting.SetToolPriceForTest(searchPrice, 1)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest(searchPrice) })
	const input = `{"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":0,"totalTokenCount":1000}}`
	const upstreamError = `{"error":{"code":503,"message":"Overloaded","status":"UNAVAILABLE"}}`
	for _, tc := range []struct {
		name      string
		format    types.RelayFormat
		frame     string
		disabled  bool
		wantQuota int
	}{
		{name: "input only", format: types.RelayFormatGemini},
		{name: "switch off", format: types.RelayFormatGemini, disabled: true, wantQuota: 1000},
		{name: "inline error", format: types.RelayFormatGemini, frame: upstreamError},
		{name: "no image", format: types.RelayFormatGemini, frame: `{"candidates":[{"finishReason":"NO_IMAGE"}]}`},
		{name: "malformed response", format: types.RelayFormatGemini, frame: `{"candidates":[{"finishReason":"MALFORMED_RESPONSE"}]}`},
		{name: "failure after output", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"MALFORMED_FUNCTION_CALL"}]}`, wantQuota: 1000},
		{name: "empty part", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"text":""}]},"finishReason":"FINISH_REASON_UNSPECIFIED"}]}`},
		{name: "prompt blocked", format: types.RelayFormatGemini, frame: `{"promptFeedback":{"blockReason":"SAFETY"}}`, wantQuota: 1000},
		{name: "normal empty finish", format: types.RelayFormatGemini, frame: `{"candidates":[{"finishReason":"STOP"}]}`, wantQuota: 1000},
		{name: "text", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"text":"hello"}]}}]}`, wantQuota: 1000},
		{name: "function", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"lookup","args":{}}}]}}]}`, wantQuota: 1000},
		{name: "grounded search", format: types.RelayFormatGemini, frame: `{"candidates":[{"groundingMetadata":{"webSearchQueries":["example"]}}]}`, wantQuota: 1500},
		{name: "reasoning usage", format: types.RelayFormatGemini, frame: `{"usageMetadata":{"thoughtsTokenCount":5,"totalTokenCount":1005}}`, wantQuota: 1000},
		{name: "inline image", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"YQ=="}}]}}]}`, wantQuota: 1000},
		{name: "non PCM audio", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/mpeg","data":"YQ=="}}]}}]}`, wantQuota: 1000},
		{name: "code", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"executableCode":{"language":"PYTHON","code":"print(1)"}}]}}]}`, wantQuota: 1000},
		{name: "chat", format: types.RelayFormatOpenAI},
		{name: "claude", format: types.RelayFormatClaude},
		{name: "responses", format: types.RelayFormatOpenAIResponses},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("input", p * 2)`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: !tc.disabled})
			require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{
				"type": constant.ChannelTypeGemini, "setting": fixture.channel.Setting, "model_mapping": `{"ws-billing":"gemini-2.5-flash"}`,
			}).Error)
			events := []string{input}
			if tc.frame != "" {
				events = append(events, tc.frame)
			}
			recorder := fixture.relayTextEvents(t, tc.format, true, "/v1beta/models/gemini-2.5-flash:streamGenerateContent", events)
			body := recorder.Body.String()
			assertResponsesWSAccounting(t, fixture, []int{tc.wantQuota})
			assert.Equal(t, http.StatusOK, recorder.Code)
			if tc.format == types.RelayFormatGemini {
				assert.Equal(t, "data: "+strings.Join(events, "\n\ndata: ")+"\n\n", body)
			} else {
				assert.NotContains(t, body, "empty_response")
				assert.NotContains(t, body, "response.failed")
			}
		})
	}
}

func TestNonStreamEmptyFailureBilling(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousAudioRatio := ratio_setting.AudioRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateAudioRatioByJSONString(`{"ws-billing":1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateAudioRatioByJSONString(previousAudioRatio)) })
	previousErrorLog, previousRetries := constant.ErrorLogEnabled, common.RetryTimes
	previousPolicy := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	constant.ErrorLogEnabled = false
	t.Cleanup(func() {
		constant.ErrorLogEnabled, common.RetryTimes = previousErrorLog, previousRetries
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = previousPolicy
	})
	const (
		chat      = "/v1/chat/completions"
		responses = "/v1/responses"
		claude    = "/v1/messages"
		gemini    = "/v1beta/models/gemini-2.5-flash:generateContent"
		chatUsage = `"usage":{"prompt_tokens":1000,"completion_tokens":0,"total_tokens":1000}`
		usage     = `"usage":{"input_tokens":1000,"output_tokens":0,"total_tokens":1000}`
		metadata  = `"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":0,"totalTokenCount":1000}`
		failed    = `{"status":"failed","error":{"code":"server_error","message":"failed"},"output":[],` + usage + `}`
		forwarded = `"billing_usage":{"source":"oai_responses","openai_usage":{"input_tokens":1000,"output_tokens":0}}`
	)
	for _, tc := range []struct {
		name            string
		client          types.RelayFormat
		upstream, body  string
		upstreamStatus  int
		disabled, fixed bool
		audio           bool
		wantQuota       int
	}{
		{name: "http failure", client: types.RelayFormatOpenAIResponses, upstream: responses, upstreamStatus: http.StatusServiceUnavailable, body: `{"error":{"type":"server_error","message":"unavailable"}}`, fixed: true},
		{name: "empty body", client: types.RelayFormatOpenAI, upstream: chat, fixed: true},
		{name: "responses failed", client: types.RelayFormatOpenAIResponses, upstream: responses, body: failed},
		{name: "responses switch off", client: types.RelayFormatOpenAIResponses, upstream: responses, body: failed, disabled: true, wantQuota: 1000},
		{name: "responses incomplete fixed", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","output":[]}`, fixed: true},
		{name: "responses encrypted reasoning", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","output":[{"type":"reasoning","summary":[],"encrypted_content":"opaque"}],` + usage + `}`, wantQuota: 1000},
		{name: "responses content filter", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[],` + usage + `}`, wantQuota: 1000},
		{name: "responses completed", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"completed","output":[],` + usage + `}`, wantQuota: 1000},
		{name: "responses queued", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"queued","output":[],` + usage + `}`, wantQuota: 1000},
		{name: "responses partial text", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]}],` + usage + `}`, wantQuota: 1000},
		{name: "forwarded responses text", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hello world"}]}],"usage":{"input_tokens":1000,` + forwarded + `}}`, wantQuota: 1020},
		{name: "forwarded chat text", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":"hello world"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,` + forwarded + `}}`, wantQuota: 1020},
		{name: "forwarded claude text", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"message","content":[{"type":"text","text":"hello world"}],"stop_reason":"end_turn","usage":{"input_tokens":1000,` + forwarded + `}}`, wantQuota: 1020},
		{name: "forwarded empty failure", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[],"usage":{"prompt_tokens":1000,` + forwarded + `}}`},
		{name: "responses reasoning", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","output":[],"usage":{"input_tokens":1000,"output_tokens_details":{"reasoning_tokens":5}}}`, wantQuota: 1000},
		{name: "chat error", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":null},"finish_reason":"error"}],` + chatUsage + `}`},
		{name: "chat empty text part", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":[{"type":"text","text":""}]},"finish_reason":"error"}],` + chatUsage + `}`},
		{name: "chat delivered text part", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":[{"type":"text","text":"ok"}]},"finish_reason":"error"}],` + chatUsage + `}`, wantQuota: 1000},
		{name: "chat no choices", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[],` + chatUsage + `}`},
		{name: "chat audio input only", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[],"usage":{"prompt_tokens":1000,"prompt_tokens_details":{"audio_tokens":50},"total_tokens":1000}}`, audio: true, fixed: true},
		{name: "chat audio output details", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens_details":{"audio_tokens":50},"total_tokens":1050}}`, audio: true, fixed: true, wantQuota: 1000},
		{name: "chat partial audio", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"audio":{"data":"YQ=="}},"finish_reason":"error"}],` + chatUsage + `}`, wantQuota: 1000},
		{name: "chat stopped", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":""},"finish_reason":"stop"}],` + chatUsage + `}`, wantQuota: 1000},
		{name: "chat tool", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"tool_calls":[{"type":"function","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":"error"}],` + chatUsage + `}`, wantQuota: 1000},
		{name: "claude no content", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"message","content":[],"stop_reason":null,` + usage + `}`},
		{name: "claude error", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"error","error":{"message":"failed"},` + usage + `}`},
		{name: "claude end turn", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"message","content":[],"stop_reason":"end_turn",` + usage + `}`, wantQuota: 1000},
		{name: "claude thinking", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"message","content":[{"type":"thinking","thinking":"hello"}],` + usage + `}`, wantQuota: 1000},
		{name: "gemini no candidates", client: types.RelayFormatGemini, upstream: gemini, body: `{` + metadata + `}`},
		{name: "gemini empty candidate", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"content":{"parts":[{"text":""}]}}],` + metadata + `}`},
		{name: "gemini forwarded thoughts", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"content":{"parts":[{"text":"hello world"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"billing_usage":{"source":"gemini_chat","gemini_usage_metadata":{"promptTokenCount":1000,"thoughtsTokenCount":3}}}}`, wantQuota: 1030},
		{name: "gemini all zero snapshot", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"content":{"parts":[{"text":"hello world"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"billing_usage":{"source":"oai_responses","openai_usage":{"input_tokens":0,"output_tokens":0}}}}`, wantQuota: 1020},
		{name: "gemini malformed function call", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"finishReason":"MALFORMED_FUNCTION_CALL"}],` + metadata + `}`},
		{name: "gemini malformed response", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"finishReason":"MALFORMED_RESPONSE"}],` + metadata + `}`},
		{name: "gemini blocked", client: types.RelayFormatGemini, upstream: gemini, body: `{"promptFeedback":{"blockReason":"SAFETY"},` + metadata + `}`, wantQuota: 1000},
		{name: "gemini audio", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/mpeg","data":"YQ=="}}]}}],` + metadata + `}`, wantQuota: 1000},
		{name: "chat via gemini", client: types.RelayFormatOpenAI, upstream: gemini, body: `{"candidates":[],` + metadata + `}`},
		{name: "claude via responses", client: types.RelayFormatClaude, upstream: responses, body: failed},
		{name: "chat via buffered responses", client: types.RelayFormatOpenAI, upstream: responses, body: "data: " + `{"type":"response.created","response":{"status":"in_progress"}}` + "\n\n", fixed: true},
		{name: "buffered partial output", client: types.RelayFormatOpenAI, upstream: responses, body: "data: " + `{"type":"response.output_text.delta","delta":"hello"}` + "\n\n", fixed: true, wantQuota: 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
				Enabled: tc.upstream == responses && tc.client != types.RelayFormatOpenAIResponses, AllChannels: true, ModelPatterns: []string{"^ws-billing$"},
			}
			price := `tier("tokens", p * 2 + c * 20)`
			if tc.fixed {
				price = `tier("request", fixed(0.002))`
			}
			fixture := newResponsesWSBillingTest(t, price, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: !tc.disabled})
			channel := map[string]any{"type": constant.ChannelTypeOpenAI, "setting": fixture.channel.Setting}
			switch tc.upstream {
			case claude:
				channel["type"] = constant.ChannelTypeAnthropic
			case gemini:
				channel["type"] = constant.ChannelTypeGemini
				channel["model_mapping"] = `{"ws-billing":"gemini-2.5-flash"}`
			}
			require.NoError(t, model.DB.Model(fixture.channel).Updates(channel).Error)
			var attempts atomic.Int32
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				assert.Equal(t, tc.upstream, r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				if strings.HasPrefix(tc.body, "data:") {
					w.Header().Set("Content-Type", "text/event-stream")
				}
				if tc.upstreamStatus != 0 {
					w.WriteHeader(tc.upstreamStatus)
				}
				_, _ = io.WriteString(w, tc.body)
			}
			// A failed generation in a valid reply must not cause a retry.
			// The HTTP and decode error controls exercise one failed attempt.
			common.RetryTimes = 2
			if tc.upstreamStatus != 0 || tc.body == "" {
				common.RetryTimes = 0
			}
			recorder := fixture.relayText(t, tc.client, false)
			assert.Equal(t, int32(1), attempts.Load())
			if tc.upstreamStatus != 0 || tc.body == "" {
				assertResponsesWSAccounting(t, fixture, nil)
				want := tc.upstreamStatus
				if want == 0 {
					want = http.StatusInternalServerError
				}
				assert.Equal(t, want, recorder.Code)
				return
			}
			assertResponsesWSAccounting(t, fixture, []int{tc.wantQuota})
			if tc.upstream == gemini && tc.client == types.RelayFormatOpenAI {
				// The converter already returned this error before settlement.
				assert.Equal(t, http.StatusInternalServerError, recorder.Code)
			} else {
				assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			}
			if tc.upstream == responses && tc.client == types.RelayFormatOpenAIResponses ||
				tc.upstream == chat || tc.upstream == claude || tc.client == types.RelayFormatGemini {
				assert.JSONEq(t, tc.body, recorder.Body.String())
			}
			var log model.Log
			require.NoError(t, model.LOG_DB.Where("token_id = ?", fixture.token.Id).Take(&log).Error)
			assert.False(t, log.IsStream)
			var other map[string]any
			require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
			assert.Equal(t, tc.wantQuota == 0 || tc.disabled, other["empty_failure"] == true)
			if tc.audio {
				assert.Equal(t, true, other["audio"])
			}
			assert.NotContains(t, other, "stream_status")
		})
	}
}

// Chat estimates the missing prompt for the client. Settlement still sees
// reasoning reported exclusively in the original output details.
func TestChatPartialUsageSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	const body = `{"choices":[],"usage":{"completion_tokens":0,"completion_tokens_details":{"reasoning_tokens":12}}}`
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
			require.NoError(t, model.DB.Model(fixture.channel).Update("setting", fixture.channel.Setting).Error)
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprintf(w, "data: %s\n\n", body)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			}
			recorder := fixture.relayText(t, types.RelayFormatOpenAI, stream)
			require.Equal(t, http.StatusOK, recorder.Code)
			if stream {
				assert.Equal(t, 1, strings.Count(recorder.Body.String(), "[DONE]"))
			} else {
				var response dto.OpenAITextResponse
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				assert.Positive(t, response.Usage.PromptTokens)
				assert.Zero(t, response.Usage.CompletionTokenDetails.ReasoningTokens)
			}
			assertResponsesWSAccounting(t, fixture, []int{1000})
		})
	}
}

// Settlement must not depend on the converter's final usage snapshot or on
// whether the client requested a buffered reply. Keep the waiver disabled.
func TestConvertedStreamSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	prev := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	operation_setting.SetToolPriceForTest("billing_lookup", 1)
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = prev
		operation_setting.DeleteToolPriceForTest("billing_lookup")
	})
	const start = `{"type":"response.created","response":{"id":"r","status":"in_progress","usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":500}}}}`
	const text = `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"hello world"}`
	const end = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"output_tokens":5,"total_tokens":1005}}}`
	const inputOnly = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000}}}`
	const call = `{"type":"function_call","id":"fc_1","call_id":"call1","name":"billing_lookup","arguments":"{}","status":"completed"}`
	const item = `{"type":"response.output_item.done","output_index":0,"item":` + call + `}`
	const terminal = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[` + call + `],"usage":{"input_tokens":1000}}}`
	const added = `{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call1","name":"billing_lookup","status":"in_progress"}}`
	const doneByCall = `{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"call1","name":"billing_lookup","arguments":"{}"}}`
	const finalByID = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"type":"function_call","id":"fc_1","name":"billing_lookup","arguments":"{}"}],"usage":{"input_tokens":1000}}}`
	const cleared = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000,"output_tokens":5,"input_tokens_details":{"cached_tokens":0}}}}`
	const partial = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"output_tokens":5,"total_tokens":1005,"billing_usage":{"source":"oai_responses","openai_usage":{"output_tokens":5,"total_tokens":1005}}}}}`
	const nativeZero = `"billing_usage":{"source":"oai_responses","openai_usage":{"input_tokens":1000,"output_tokens":0}}`
	const initialZero = `{"type":"response.created","response":{"id":"r","status":"in_progress","usage":{"input_tokens":1000,` + nativeZero + `}}}`
	const noCount = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000,"output_tokens":0,` + nativeZero + `}}}`
	const finalZero = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000,"output_tokens":5,"total_tokens":1005,` + nativeZero + `}}}`
	const claudeStart = `{"type":"message_start","message":{"id":"m","model":"gpt-4o","usage":{"input_tokens":1000}}}`
	const claudeText = `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}`
	const chat = types.RelayFormatOpenAI
	const messages = types.RelayFormatClaude
	const responsesPath = "/v1/responses"
	const claudePath = "/v1/messages"
	for _, tc := range []struct {
		name     string
		format   types.RelayFormat
		upstream string
		buffered bool
		events   []string
		wantBody string
		quota    int
	}{
		{"split usage", chat, responsesPath, false, []string{start, text, end}, "hello world", 600},
		{"buffered split usage", chat, responsesPath, true, []string{start, text, end}, "hello world", 600},
		{"buffered Claude split usage", messages, responsesPath, true, []string{start, text, end}, "hello world", 600},
		{"terminal cache correction", chat, responsesPath, false, []string{start, text, cleared}, "hello world", 1050},
		{"partial upstream billing usage", chat, responsesPath, false, []string{start, text, partial}, "hello world", 600},
		{"partial upstream billing usage buffered", messages, responsesPath, true, []string{start, text, partial}, "hello world", 600},
		{"initial zero still allows final output", chat, responsesPath, false, []string{initialZero, text, end}, "hello world", 1050},
		{"both counts zero with delivered text", chat, responsesPath, false, []string{text, noCount}, "hello world", 1020},
		{"forwarded zero keeps reported output", chat, responsesPath, false, []string{text, finalZero}, "hello world", 1050},
		{"missing output count", chat, responsesPath, false, []string{text, inputOnly}, "hello world", 1020},
		{"terminal tool", chat, responsesPath, false, []string{terminal}, "billing_lookup", 1500},
		{"replayed tool", chat, responsesPath, false, []string{item, item, terminal}, "billing_lookup", 1500},
		{"tool aliases across events", chat, responsesPath, false, []string{added, doneByCall, finalByID}, "billing_lookup", 1500},
		{"invalid Claude tool", chat, claudePath, false, []string{claudeStart, claudeText, `{"type":"content_block_start","content_block":{"type":"tool_use","name":"billing_lookup","id":"fn","input":{}}}`}, "missing index", 1010},
		{"orphan Claude arguments", chat, claudePath, false, []string{claudeStart, claudeText, `{"type":"content_block_delta","index":8,"delta":{"type":"input_json_delta","partial_json":"this should not be counted"}}`}, "unknown content block index", 1010},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viaResponses := tc.upstream == responsesPath
			model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
				Enabled: viaResponses, AllChannels: true, ModelPatterns: []string{"^ws-billing$"},
			}
			fixture := newResponsesWSBillingTest(t, `tier("tokens", p*2 + c*20 + cr*0.2)`, nil)
			if !viaResponses {
				require.NoError(t, model.DB.Model(fixture.channel).Update("type", constant.ChannelTypeAnthropic).Error)
			}
			rec := fixture.relayTextEvents(t, tc.format, !tc.buffered, tc.upstream, tc.events)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, 1, strings.Count(rec.Body.String(), tc.wantBody), rec.Body.String())
			if !viaResponses {
				assert.Contains(t, rec.Body.String(), "hello")
				assert.NotContains(t, rec.Body.String(), "billing_lookup")
				assert.Equal(t, 1, strings.Count(rec.Body.String(), "[DONE]"))
			}
			assertResponsesWSAccounting(t, fixture, []int{tc.quota})
		})
	}
}

func TestResponsesClaudeRoundTripSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	prev := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	t.Cleanup(func() { model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = prev })
	model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
		Enabled: true, AllChannels: true, ModelPatterns: []string{"^ws-billing$"},
	}
	f := newResponsesWSBillingTest(t, `tier("tokens", p*2 + c*20)`, nil)
	// Use the actual conversion as the next upstream. The original response omits
	// output_tokens, but the Claude message_delta serializes that counter as zero.
	first := f.relayTextEvents(t, types.RelayFormatClaude, true, "/v1/responses", []string{
		`{"type":"response.created","response":{"id":"r","model":"gpt-4o","status":"in_progress"}}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"hello world"}`,
		`{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000}}}`,
	})
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	var events []string
	for line := range strings.SplitSeq(first.Body.String(), "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			events = append(events, data)
		}
	}
	require.NotEmpty(t, events)
	require.NoError(t, model.DB.Model(f.channel).Update("type", constant.ChannelTypeAnthropic).Error)
	second := f.relayTextEvents(t, types.RelayFormatOpenAIResponses, true, "/v1/messages", events)
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	var terminal dto.ResponsesStreamResponse
	for line := range strings.SplitSeq(second.Body.String(), "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok && strings.Contains(data, `"response.completed"`) {
			require.NoError(t, common.UnmarshalJsonStr(data, &terminal))
		}
	}
	require.NotNil(t, terminal.Response)
	require.NotNil(t, terminal.Response.Usage)
	usage := terminal.Response.Usage
	assert.Equal(t, 2, usage.OutputTokens)
	require.NotNil(t, usage.BillingUsage)
	require.NotNil(t, usage.BillingUsage.OpenAIUsage)
	assert.Zero(t, usage.BillingUsage.OpenAIUsage.OutputTokens)
	assertResponsesWSAccounting(t, f, []int{1020, 1020})
}

func TestChatCacheCorrectionSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	const start = `{"choices":[{"index":0,"delta":{"role":"assistant"}}],"usage":{"prompt_tokens":1000,"prompt_tokens_details":{"cached_tokens":500}}}`
	const answer = `{"choices":[{"index":0,"delta":{"content":"answer"}}]}`
	const stop = `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	const cleared = `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":5,"total_tokens":1005,"prompt_tokens_details":{"cached_tokens":0}}}`
	const omitted = `{"choices":[],"usage":{"completion_tokens":5,"total_tokens":1005}}`
	const forwarded = `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":0,"billing_usage":{"source":"oai_responses","openai_usage":{"input_tokens":1000,"output_tokens":0}}}}`
	for _, tc := range []struct {
		name   string
		format types.RelayFormat
		last   string
		quota  int
	}{
		{"omitted", types.RelayFormatOpenAI, omitted, 600},
		{"cleared", types.RelayFormatOpenAI, cleared, 1050},
		{"cleared before Claude conversion", types.RelayFormatClaude, cleared, 1050},
		{"cleared before Responses conversion", types.RelayFormatOpenAIResponses, cleared, 1050},
		{"forwarded Chat", types.RelayFormatOpenAI, forwarded, 560},
		{"forwarded before Claude conversion", types.RelayFormatClaude, forwarded, 560},
		{"forwarded before Responses conversion", types.RelayFormatOpenAIResponses, forwarded, 560},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("tokens", p*2+c*20+cr*0.2)`, nil)
			const chat = "/v1/chat/completions"
			if tc.format == types.RelayFormatOpenAIResponses {
				fixture.channel.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{
					Routes: []dto.AdvancedCustomRoute{{IncomingPath: "/v1/responses", UpstreamPath: chat, Converter: relayconvert.ConverterOpenAIResponsesToOpenAIChat}},
				}})
				require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{"type": constant.ChannelTypeAdvancedCustom, "settings": fixture.channel.OtherSettings}).Error)
			}
			rec := fixture.relayTextEvents(t, tc.format, true, chat, []string{start, answer, stop, tc.last, "[DONE]"})
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Body.String(), "answer")
			if tc.format == types.RelayFormatOpenAI {
				assert.Contains(t, rec.Body.String(), tc.last)
				assert.Equal(t, 1, strings.Count(rec.Body.String(), "[DONE]"))
			}
			assertResponsesWSAccounting(t, fixture, []int{tc.quota})
		})
	}
}

func TestReplayedToolSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	operation_setting.SetToolPriceForTest("billing_lookup", 1)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest("billing_lookup") })
	const claudeTool = `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"same","name":"billing_lookup","input":{}}}`
	const geminiTool = `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"same","name":"billing_lookup","args":{}}}]}}]}`
	for _, tc := range []struct {
		name    string
		channel int
		format  types.RelayFormat
		path    string
		events  []string
	}{
		{"Claude to Chat", constant.ChannelTypeAnthropic, types.RelayFormatOpenAI, "/v1/messages", []string{
			`{"type":"message_start","message":{"id":"m","model":"gpt-4o","usage":{"input_tokens":1000}}}`,
			claudeTool, claudeTool, `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`, `{"type":"message_stop"}`,
		}},
		{"Gemini", constant.ChannelTypeGemini, types.RelayFormatGemini, "/v1beta/models/gemini-2.5-flash:streamGenerateContent", []string{
			geminiTool, geminiTool, `{"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":5,"totalTokenCount":1005}}`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("tokens",p*2+c*20)`, nil)
			fields := map[string]any{"type": tc.channel}
			if tc.channel == constant.ChannelTypeGemini {
				fields["model_mapping"] = `{"ws-billing":"gemini-2.5-flash"}`
			}
			require.NoError(t, model.DB.Model(fixture.channel).Updates(fields).Error)
			rec := fixture.relayTextEvents(t, tc.format, true, tc.path, tc.events)
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, 2, strings.Count(rec.Body.String(), "billing_lookup"), "preserve both upstream frames")
			assertResponsesWSAccounting(t, fixture, []int{1550})
		})
	}
}

func TestXAIOutputWithoutUsage(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("waiver=%t", enabled), func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("tokens",c*2)`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: enabled})
			require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{"type": constant.ChannelTypeXai, "setting": fixture.channel.Setting}).Error)
			var attempts atomic.Int32
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"hey"},"finish_reason":"stop"}]}`)
			}
			rec := fixture.relayText(t, types.RelayFormatOpenAI, false)
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, int32(1), attempts.Load())
			assert.Contains(t, rec.Body.String(), `"usage":null`)
			assert.Contains(t, rec.Body.String(), `"content":"hey"`)
			assertResponsesWSAccounting(t, fixture, []int{1})
		})
	}
}

func TestProviderEmptyFailureSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	const role = `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}` + "\n\n"
	const stop = `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	const ollama = `{"done":false,"message":{"role":"assistant","content":""}}`
	const sse = "text/event-stream"
	const jsonBody = "application/json"
	for _, tc := range []struct {
		name              string
		channel           int
		contentType, body string
		billable          bool
	}{
		{"xAI interrupted", constant.ChannelTypeXai, sse, role, false},
		{"xAI missing usage", constant.ChannelTypeXai, jsonBody, `{"choices":[]}`, false},
		{"xAI failed", constant.ChannelTypeXai, jsonBody, `{"choices":[{"message":{"content":""},"finish_reason":"error"}],"usage":{"prompt_tokens":10,"total_tokens":10}}`, false},
		{"xAI reasoning", constant.ChannelTypeXai, sse, `data: {"choices":[{"delta":{"reasoning_content":"hi"}}]}` + "\n\n", true},
		{"Cloudflare interrupted", constant.ChannelCloudflare, sse, role, false},
		{"Cloudflare failed", constant.ChannelCloudflare, jsonBody, `{"choices":[{"message":{"content":null},"finish_reason":"error"}]}`, false},
		{"Cloudflare normal stop", constant.ChannelCloudflare, sse, role + stop, true},
		{"Dify error", constant.ChannelTypeDify, sse, `data: {"event":"error","status":500}` + "\n\n", false},
		{"Dify workflow failure", constant.ChannelTypeDify, jsonBody, `{"data":{"status":"failed"}}`, false},
		{"Dify partial answer", constant.ChannelTypeDify, sse, `data: {"event":"message","answer":"hello"}` + "\n\n" + `data: {"event":"error"}` + "\n\n", true},
		{"Dify completed", constant.ChannelTypeDify, sse, `data: {"event":"message_end"}` + "\n\n", true},
		{"Cohere failed", constant.ChannelTypeCohere, jsonBody, `{"finish_reason":"ERROR","text":"","meta":{"billed_units":{"input_tokens":1000}}}`, false},
		{"Cohere completed", constant.ChannelTypeCohere, jsonBody, `{"finish_reason":"COMPLETE","text":""}`, true},
		{"Cohere stream failure", constant.ChannelTypeCohere, "application/x-ndjson", `{"event_type":"stream-end","is_finished":true,"finish_reason":"ERROR"}`, false},
		{"Cohere stream completed", constant.ChannelTypeCohere, "application/x-ndjson", `{"event_type":"stream-end","is_finished":true,"finish_reason":"COMPLETE"}`, true},
		{"Ollama interrupted", constant.ChannelTypeOllama, "application/x-ndjson", ollama, false},
		{"Ollama completed", constant.ChannelTypeOllama, "application/x-ndjson", `{"done":true,"message":{"role":"assistant","content":""}}`, true},
		{"Ollama unfinished JSON", constant.ChannelTypeOllama, jsonBody, ollama, false},
		{"Ollama partial tool", constant.ChannelTypeOllama, "application/x-ndjson", `{"done":false,"message":{"tool_calls":[{"function":{"name":"lookup"}}]}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
			require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{"type": tc.channel, "setting": fixture.channel.Setting}).Error)
			var attempts atomic.Int32
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = io.WriteString(w, tc.body)
			}
			rec := fixture.relayText(t, types.RelayFormatOpenAI, tc.contentType != jsonBody)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, int32(1), attempts.Load())
			if tc.contentType == sse {
				assert.Equal(t, 1, strings.Count(rec.Body.String(), "[DONE]"))
			}
			quota := 0
			if tc.billable {
				quota = 1000
			}
			assertResponsesWSAccounting(t, fixture, []int{quota})
		})
	}
}

// Input-only APIs must still charge for their work with the waiver enabled.
// Gemini embeddings share a relay mode with generation.
func TestInputOnlySettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	const batch = `{"embeddings":[{"values":[1,2]},{"values":[3,4]}],"usageMetadata":{"promptTokenCount":1000}}`
	for _, tc := range []struct {
		name                    string
		format                  types.RelayFormat
		channel                 int
		path, request, response string
	}{
		{"embedding", types.RelayFormatEmbedding, constant.ChannelTypeOpenAI, "/v1/embeddings",
			`{"model":"ws-billing","input":"hello"}`,
			`{"object":"list","data":[{"embedding":[1,2]}],"usage":{"prompt_tokens":1000,"total_tokens":1000}}`},
		{"gemini embedding", types.RelayFormatGemini, constant.ChannelTypeGemini, "/v1beta/models/ws-billing:embedContent",
			`{"model":"models/ws-billing","content":{"parts":[{"text":"hello"}]}}`,
			`{"embedding":{"values":[1,2]},"usageMetadata":{"promptTokenCount":1000}}`},
		{"gemini batch embedding", types.RelayFormatGemini, constant.ChannelTypeGemini, "/v1beta/models/ws-billing:batchEmbedContents",
			`{"requests":[{"model":"models/ws-billing","content":{"parts":[{"text":"hello"}]}},{"model":"models/ws-billing","content":{"parts":[{"text":"world"}]}}]}`,
			batch},
		{"OpenAI embedding via Gemini", types.RelayFormatEmbedding, constant.ChannelTypeGemini, "/v1/embeddings",
			`{"model":"ws-billing","input":["hello","world"]}`, batch},
		{"rerank", types.RelayFormatRerank, constant.ChannelTypeOpenAI, "/v1/rerank",
			`{"model":"ws-billing","query":"hello","documents":["hi","world"]}`,
			`{"results":[{"index":0,"relevance_score":0.8}],"usage":{"total_tokens":1000}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("input", p * 2)`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
			fields := map[string]any{"type": tc.channel, "setting": fixture.channel.Setting}
			convertedEmbedding := tc.format == types.RelayFormatEmbedding && tc.channel == constant.ChannelTypeGemini
			if tc.channel == constant.ChannelTypeGemini {
				// The requested action must survive mapping to a model without an embedding prefix.
				fields["model_mapping"] = `{"ws-billing":"vector-v2"}`
			}
			require.NoError(t, model.DB.Model(fixture.channel).Updates(fields).Error)
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				if convertedEmbedding {
					assert.Equal(t, "/v1beta/models/vector-v2:batchEmbedContents", r.URL.Path)
				}
				if tc.format == types.RelayFormatGemini {
					assert.Equal(t, strings.Replace(tc.path, "ws-billing", "vector-v2", 1), r.URL.Path)
					body, err := io.ReadAll(r.Body)
					if assert.NoError(t, err) {
						assert.JSONEq(t, strings.ReplaceAll(tc.request, "models/ws-billing", "models/vector-v2"), string(body))
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.response)
			}
			recorder := fixture.relayHTTP(t, tc.format, tc.path, tc.request)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			if tc.format == types.RelayFormatGemini {
				assert.JSONEq(t, tc.response, recorder.Body.String())
			}
			if convertedEmbedding {
				var reply dto.OpenAIEmbeddingResponse
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &reply))
				require.Len(t, reply.Data, 2)
				assert.Equal(t, 1, reply.Data[1].Index)
			}
			assertResponsesWSAccounting(t, fixture, []int{1000})
			var log model.Log
			require.NoError(t, model.LOG_DB.Where("token_id = ?", fixture.token.Id).Take(&log).Error)
			assert.Zero(t, log.CompletionTokens)
			assert.NotContains(t, log.Other, "empty_failure")
		})
	}
}

func TestUnsupportedGeminiBatchEmbeddingDoesNotGenerate(t *testing.T) {
	require.NoError(t, i18n.Init())
	prevRetries, prevLog := common.RetryTimes, constant.ErrorLogEnabled
	common.RetryTimes, constant.ErrorLogEnabled = 1, false
	t.Cleanup(func() { common.RetryTimes, constant.ErrorLogEnabled = prevRetries, prevLog })
	fixture := newResponsesWSBillingTest(t, `tier("request",fixed(0.002))`, nil)
	fixture.channel.SetOtherSettings(dto.ChannelOtherSettings{VertexKeyType: dto.VertexKeyTypeAPIKey})
	require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{
		"type": constant.ChannelTypeVertexAi, "settings": fixture.channel.OtherSettings,
		"model_mapping": `{"ws-billing":"gemini-embedding-001"}`,
	}).Error)
	var attempts atomic.Int32
	fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	rec := fixture.relayHTTP(t, types.RelayFormatGemini, "/v1beta/models/ws-billing:batchEmbedContents",
		`{"requests":[{"model":"models/ws-billing","content":{"parts":[{"text":"hello"}]}}]}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), `"code":"invalid_request"`)
	assert.Zero(t, attempts.Load())
	assertResponsesWSAccounting(t, fixture, nil)
}

func TestSubscriptionEmptyFailureSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, nil)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}))
	plan := &model.SubscriptionPlan{Title: "Text settlement", DurationUnit: model.SubscriptionDurationDay, DurationValue: 1, TotalAmount: 10000, QuotaResetPeriod: model.SubscriptionResetNever, Enabled: true}
	require.NoError(t, model.DB.Create(plan).Error)
	now := model.GetDBTimestamp()
	sub := &model.UserSubscription{UserId: fixture.user.Id, PlanId: plan.Id, AmountTotal: 10000, AmountUsed: 300, StartTime: now, EndTime: now + 3600, Status: "active"}
	require.NoError(t, model.DB.Create(sub).Error)
	t.Cleanup(func() {
		require.NoError(t, model.DB.Where("user_id = ?", fixture.user.Id).Delete(&model.SubscriptionPreConsumeRecord{}).Error)
		require.NoError(t, model.DB.Delete(sub).Error)
		require.NoError(t, model.DB.Delete(plan).Error)
		require.NoError(t, model.PurgeSubscriptionPlanCache())
	})
	require.NoError(t, model.UpdateUserSetting(fixture.user.Id, dto.UserSetting{BillingPreference: "subscription_only"}))
	fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
	require.NoError(t, model.DB.Model(fixture.channel).Update("setting", fixture.channel.Setting).Error)
	const reply = `{"status":"incomplete","output":[],"usage":{"input_tokens":1000,"output_tokens":0}}`
	fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	}
	recorder := fixture.relayText(t, types.RelayFormatOpenAIResponses, false)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, reply, recorder.Body.String())
	var reservation model.SubscriptionPreConsumeRecord
	require.NoError(t, model.DB.Where("user_id = ?", fixture.user.Id).Take(&reservation).Error)
	assert.EqualValues(t, 1000, reservation.PreConsumed)
	require.NoError(t, model.DB.First(sub, sub.Id).Error)
	assert.EqualValues(t, 300, sub.AmountUsed)
	assertResponsesWSAccounting(t, fixture, []int{0})
	assert.Zero(t, fixture.user.RequestCount)
}

// TEST_RESPONSES_SQL_DSN / TEST_RESPONSES_LOG_SQL_DSN optionally run these
// entry-point regressions against isolated real MySQL/PostgreSQL databases.
func TestResponsesStreamOutcomesPreserveAccounting(t *testing.T) {
	for _, transport := range []string{"websocket", "http-sse"} {
		for _, tc := range []struct {
			name, expression, terminal string
			// sseTerminal is the flat error envelope used by the Responses SSE
			// protocol; the WebSocket protocol nests the error instead.
			sseTerminal string
			delta       bool
			failed      bool
			ignored     bool
		}{
			{name: "failed-null-fixed", expression: `tier("request", fixed(0.002))`, terminal: `{"type":"response.failed","response":{"id":"first","status":"failed","usage":null,"error":{"code":"server_error","message":"sensitive upstream detail"}}}`, failed: true},
			{name: "failed-missing-fixed", expression: `tier("request", fixed(0.002))`, terminal: `{"type":"response.failed","response":{"id":"first","status":"failed"}}`, failed: true},
			{name: "failed-actual-usage", expression: `tier("input", p * 2)`, terminal: `{"type":"response.failed","response":{"id":"first","status":"failed","usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`, failed: true},
			{name: "failed-estimated-output", expression: `tier("output", c * 2000)`, terminal: `{"type":"response.failed","response":{"id":"first","status":"failed","usage":null}}`, delta: true, failed: true},
			{name: "error-after-created", expression: `tier("request", fixed(0.002))`, terminal: `{"type":"error","status":500,"error":{"type":"server_error","code":"server_error","message":"Internal server error"}}`, sseTerminal: `{"type":"error","code":"server_error","message":"Internal server error","param":null,"sequence_number":2}`, failed: true},
			{name: "business-error-after-created", expression: `tier("request", fixed(0.002))`, terminal: `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"Input too long"}}`, sseTerminal: `{"type":"error","code":"context_length_exceeded","message":"Input too long","param":null,"sequence_number":2}`, failed: true, ignored: true},
			{name: "completed-at-output-limit", expression: `tier("request", fixed(0.002))`, terminal: `{"type":"response.incomplete","response":{"id":"first","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":1000,"output_tokens":1,"total_tokens":1001}}}`},
			{name: "completed-zero-fixed", expression: `tier("request", fixed(0.002))`, terminal: `{"type":"response.completed","response":{"id":"first","status":"completed","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}}`},
		} {
			t.Run(transport+"/"+tc.name, func(t *testing.T) {
				events := []string{`{"type":"response.created","response":{"id":"first","status":"in_progress"}}`}
				if tc.delta {
					events = append(events, `{"type":"response.output_text.delta","delta":"hello"}`)
				}
				terminal := tc.terminal
				if transport == "http-sse" && tc.sseTerminal != "" {
					terminal = tc.sseTerminal
				}
				events = append(events, terminal)
				fixture := newResponsesWSBillingTest(t, tc.expression, func(ws *websocket.Conn, _ *http.Request) {
					for turn := 0; ; turn++ {
						_, request, err := ws.ReadMessage()
						if err != nil {
							return
						}
						var body map[string]any
						if !assert.NoError(t, common.Unmarshal(request, &body)) {
							return
						}
						assert.Equal(t, "planner", body["stream_id"])
						assert.Equal(t, "gpt-4o", body["model"])
						output := events
						if transport == "http-sse" || turn > 0 {
							output = []string{`{"type":"response.completed","stream_id":"planner","response":{"id":"second","status":"completed","usage":{"input_tokens":1000,"output_tokens":1,"total_tokens":1001}}}`}
						}
						for _, event := range output {
							if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
								return
							}
						}
					}
				}, events...)
				setting.ModelRequestRateLimitEnabled = true
				setting.ModelRequestRateLimitDurationMinutes = 1
				setting.ModelRequestRateLimitSuccessCount = 1
				setting.ModelRequestRateLimitCount = 0
				if transport == "http-sse" {
					request, err := http.NewRequest(http.MethodPost, fixture.gatewayURL+"/v1/responses", strings.NewReader(`{"model":"ws-billing","input":"hi","stream":true,"max_output_tokens":1}`))
					require.NoError(t, err)
					request.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
					request.Header.Set("Content-Type", "application/json")
					response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
					require.NoError(t, err)
					body, err := io.ReadAll(response.Body)
					require.NoError(t, err)
					require.NoError(t, response.Body.Close())
					assert.Equal(t, http.StatusOK, response.StatusCode)
					assert.Contains(t, string(body), terminal)
				} else {
					require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","stream_id":"planner","model":"ws-billing","input":"hi","max_output_tokens":1}`)))
					for _, expected := range events {
						actual, err := common.Marshal(readResponsesWSTestEvent(t, fixture.client))
						require.NoError(t, err)
						assert.JSONEq(t, expected, string(actual), "upstream frames must be delivered once and unchanged")
					}
				}
				quotas := []int{1000}
				if tc.failed {
					// The first terminal must complete settlement and middleware before
					// admitting this immediately following request.
					require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","stream_id":"planner","model":"ws-billing","input":"next","max_output_tokens":1}`)))
					assert.Equal(t, "response.completed", readResponsesWSTestEvent(t, fixture.client)["type"])
					quotas = append(quotas, 1000)
				}
				require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","event_id":"limited","stream_id":"planner","model":"ws-billing","input":"limited"}`)))
				limited := readResponsesWSTestEvent(t, fixture.client)
				assert.Equal(t, float64(http.StatusTooManyRequests), limited["status"])
				assert.Equal(t, "planner", limited["stream_id"])
				assert.Equal(t, "limited", limited["event_id"])
				fixture.closeAndWait(t)
				assertResponsesWSAccounting(t, fixture, quotas)
				var logs []model.Log
				require.NoError(t, model.LOG_DB.Where("token_id = ? AND type = ?", fixture.token.Id, model.LogTypeConsume).Order("id").Find(&logs).Error)
				require.Len(t, logs, len(quotas))
				var other map[string]any
				require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &other))
				stream := other["stream_status"].(map[string]any)
				if tc.failed {
					assert.Equal(t, "error", stream["status"])
					assert.Equal(t, "failed", stream["response_status"])
				} else {
					assert.Equal(t, "ok", stream["status"])
					if tc.name == "completed-at-output-limit" {
						assert.Equal(t, "incomplete", stream["response_status"])
					} else {
						assert.Equal(t, "completed", stream["response_status"])
					}
				}
				assert.NotContains(t, logs[0].Other, "sensitive upstream detail")
				expectedRequests := int64(len(quotas))
				if tc.ignored {
					expectedRequests--
				}
				requests, successes := waitPerfCounters(t, expectedRequests)
				assert.Equal(t, expectedRequests, requests)
				assert.Equal(t, int64(1), successes)
			})
		}
	}
}

func TestResponsesHTTPHealthCountsFinalResult(t *testing.T) {
	for _, tc := range []struct {
		name, code            string
		firstStatus, attempts int
		success               bool
		ignored               bool
	}{
		{"business rejection", "context_length_exceeded", 400, 1, false, true},
		{"credentials rejected as 400", "invalid_api_key", 400, 1, false, false},
		{"retry succeeds", "server_error", 500, 2, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(*websocket.Conn, *http.Request) {})
			oldRetries := common.RetryTimes
			common.RetryTimes = 1
			t.Cleanup(func() { common.RetryTimes = oldRetries })
			var attempts atomic.Int64
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if attempts.Add(1) == 1 {
					w.WriteHeader(tc.firstStatus)
					_, _ = fmt.Fprintf(w, `{"error":{"type":"%s","code":"%s","message":"test rejection"}}`, tc.code, tc.code)
					return
				}
				_, _ = fmt.Fprint(w, `{"id":"completed","status":"completed","usage":{"input_tokens":1000,"output_tokens":1,"total_tokens":1001}}`)
			}))
			t.Cleanup(upstream.Close)
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("name = ?", "responses-ws-upstream").Update("base_url", upstream.URL).Error)
			request, err := http.NewRequest(http.MethodPost, fixture.gatewayURL+"/v1/responses", strings.NewReader(`{"model":"ws-billing","input":"hello"}`))
			require.NoError(t, err)
			request.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
			request.Header.Set("Content-Type", "application/json")
			response, err := http.DefaultClient.Do(request)
			require.NoError(t, err)
			_, err = io.Copy(io.Discard, response.Body)
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
			select {
			case <-fixture.httpDone:
			case <-time.After(3 * time.Second):
				t.Fatal("HTTP request did not finish")
			}
			fixture.closeAndWait(t)
			assert.Equal(t, int64(tc.attempts), attempts.Load())
			if !tc.success {
				assert.Equal(t, tc.firstStatus, response.StatusCode)
			} else {
				assert.Equal(t, http.StatusOK, response.StatusCode)
			}
			if tc.ignored {
				keys, err := common.RDB.Keys(context.Background(), "perf:ws-billing:*").Result()
				require.NoError(t, err)
				assert.Empty(t, keys)
				return
			}
			requests, successes := waitPerfCounters(t, 1)
			assert.Equal(t, int64(1), requests)
			if tc.success {
				assert.Equal(t, int64(1), successes)
			} else {
				assert.Zero(t, successes)
			}
		})
	}
}

func TestResponsesWebSocketLocalErrorsKeepStreamIdentity(t *testing.T) {
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(*websocket.Conn, *http.Request) {
		t.Error("local rejection reached upstream")
	})
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","event_id":"invalid","stream_id":"planner","model":"ws-billing","max_output_tokens":18446744073709551615}`)))
	invalid := readResponsesWSTestEvent(t, fixture.client)
	assert.Equal(t, float64(http.StatusBadRequest), invalid["status"])
	assert.Equal(t, "planner", invalid["stream_id"])
	assert.Equal(t, "invalid", invalid["event_id"])
	fixture.token.Status = common.TokenStatusDisabled
	require.NoError(t, fixture.token.SelectUpdate())
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","event_id":"revoked","stream_id":"planner","model":"ws-billing","input":"hi"}`)))
	revoked := readResponsesWSTestEvent(t, fixture.client)
	assert.Equal(t, float64(http.StatusUnauthorized), revoked["status"])
	assert.Equal(t, "planner", revoked["stream_id"])
	assert.Equal(t, "revoked", revoked["event_id"])
	fixture.closeAndWait(t)
	assertResponsesWSAccounting(t, fixture, nil)
}

func TestResponsesWebSocketAmbiguousControlErrorClosesAndSettlesOnce(t *testing.T) {
	const terminal = `{"type":"error","status":500,"error":{"type":"server_error","code":"server_error","message":"Internal server error"}}`
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
		if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"active","status":"in_progress"}}`))) {
			return
		}
		_, cancel, err := ws.ReadMessage()
		if !assert.NoError(t, err) {
			return
		}
		assert.Contains(t, string(cancel), `"type":"response.cancel"`)
		if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(terminal))) {
			return
		}
		_, _, _ = ws.ReadMessage()
	})
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
	assert.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.cancel","response_id":"active"}`)))
	body, err := common.Marshal(readResponsesWSTestEvent(t, fixture.client))
	require.NoError(t, err)
	assert.JSONEq(t, terminal, string(body))
	_, _, err = fixture.client.ReadMessage()
	// A dropped socket would read as a synthetic 1006; 1011 is the gateway's frame.
	var closeErr *websocket.CloseError
	require.ErrorAs(t, err, &closeErr, "an unattributed error must close the connection instead of remaining busy")
	assert.Equal(t, websocket.CloseInternalServerErr, closeErr.Code)
	fixture.closeAndWait(t)
	assertResponsesWSAccounting(t, fixture, []int{1000})
}

// Every way a session ends sends the client a close frame whose code says
// why. A dropped socket would read as a synthetic 1006 close error, so a
// received 1000, 1001, 1008 or 1011 proves the gateway sent the frame.
func TestResponsesWebSocketCloseCodes(t *testing.T) {
	require.NoError(t, i18n.Init())
	const (
		created   = `{"type":"response.created","response":{"id":"active","status":"in_progress"}}`
		delta     = `{"type":"response.output_text.delta","delta":"hello"}`
		completed = `{"type":"response.completed","response":{"id":"active","status":"completed","usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`
	)
	for _, tc := range []struct {
		name   string
		events []string // upstream events after the create, all relayed
		// After the events, and after the client read them with waitClient,
		// upstream sends upstreamClose or drops the socket. Otherwise it reads
		// until the gateway closes the connection.
		upstreamClose    int
		drop, waitClient bool
		timeout          bool
		end              func(*testing.T, *responsesWSBillingTest)
		code             int
		reason           string
		upstreamCode     int // the close code upstream receives, when checked
	}{
		{name: "upstream closes after completion", events: []string{completed}, upstreamClose: websocket.CloseNormalClosure, code: websocket.CloseNormalClosure, reason: "upstream connection closed"},
		{name: "idle upstream goes away", events: []string{completed}, waitClient: true, upstreamClose: websocket.CloseGoingAway, code: websocket.CloseGoingAway, reason: "upstream connection closed"},
		{name: "idle upstream drops", events: []string{completed}, waitClient: true, drop: true, code: websocket.CloseInternalServerErr, reason: "upstream connection closed"},
		// A normal upstream close still truncates the active response.
		{name: "upstream closes mid-response", events: []string{created, delta}, upstreamClose: websocket.CloseNormalClosure, code: websocket.CloseInternalServerErr, reason: "upstream connection closed"},
		{name: "upstream drops mid-response", events: []string{created, delta}, drop: true, code: websocket.CloseInternalServerErr, reason: "upstream connection closed"},
		{name: "upstream response times out", events: []string{created}, timeout: true, code: websocket.CloseInternalServerErr, reason: "upstream response timed out", upstreamCode: websocket.CloseInternalServerErr},
		{name: "client closes", events: []string{completed}, end: func(t *testing.T, fixture *responsesWSBillingTest) {
			require.NoError(t, fixture.client.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second)))
		}, code: websocket.CloseNormalClosure, upstreamCode: websocket.CloseNormalClosure},
		{name: "channel disabled", events: []string{completed}, end: func(t *testing.T, fixture *responsesWSBillingTest) {
			require.Equal(t, 1, service.CloseActiveWebSocketsForChannel(fixture.channel.Id, service.ChannelDisabledCloseReason))
		}, code: websocket.ClosePolicyViolation, reason: service.ChannelDisabledCloseReason, upstreamCode: websocket.ClosePolicyViolation},
		{name: "token revoked", events: []string{completed}, end: func(t *testing.T, fixture *responsesWSBillingTest) {
			fixture.token.Status = common.TokenStatusDisabled
			require.NoError(t, fixture.token.SelectUpdate())
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"again"}`)))
			assert.Equal(t, float64(http.StatusUnauthorized), readResponsesWSTestEvent(t, fixture.client)["status"])
		}, code: websocket.ClosePolicyViolation, upstreamCode: websocket.ClosePolicyViolation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clientRead := make(chan struct{})
			upstreamCodes := make(chan int, 2)
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
				defaultClose := ws.CloseHandler()
				ws.SetCloseHandler(func(code int, text string) error {
					upstreamCodes <- code
					return defaultClose(code, text)
				})
				if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
					return
				}
				for _, event := range tc.events {
					if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
						return
					}
				}
				if tc.waitClient {
					<-clientRead
				}
				if tc.drop {
					return
				}
				if tc.upstreamClose != 0 && !assert.NoError(t, ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(tc.upstreamClose, "upstream shutdown"), time.Now().Add(time.Second))) {
					return
				}
				for {
					if _, _, err := ws.ReadMessage(); err != nil {
						return
					}
				}
			})
			if tc.timeout {
				constant.StreamingTimeout = 1
			}
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
			for _, event := range tc.events {
				actual, err := common.Marshal(readResponsesWSTestEvent(t, fixture.client))
				require.NoError(t, err)
				assert.JSONEq(t, event, string(actual))
			}
			close(clientRead)
			if tc.end != nil {
				tc.end(t, fixture)
			}
			require.NoError(t, fixture.client.SetReadDeadline(time.Now().Add(5*time.Second)))
			_, _, err := fixture.client.ReadMessage()
			var closeErr *websocket.CloseError
			require.ErrorAs(t, err, &closeErr)
			assert.Equal(t, tc.code, closeErr.Code)
			assert.Equal(t, tc.reason, closeErr.Text)
			fixture.closeAndWait(t)
			assertResponsesWSAccounting(t, fixture, []int{1000})
			if tc.upstreamCode != 0 {
				require.Len(t, upstreamCodes, 1)
				assert.Equal(t, tc.upstreamCode, <-upstreamCodes)
			}
		})
	}
}

// A control event queued while another is still outstanding is rejected
// locally instead of reaching upstream twice.
func TestResponsesWebSocketRejectsSecondControlWhileOnePending(t *testing.T) {
	receivedCancel := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
		if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"active","status":"in_progress"}}`))) {
			return
		}
		_, cancel, err := ws.ReadMessage()
		if !assert.NoError(t, err) || !assert.Contains(t, string(cancel), `"event_id":"first-cancel"`) {
			return
		}
		receivedCancel <- struct{}{}
		<-release
		if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"active","status":"completed","usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`))) {
			return
		}
		_, _, _ = ws.ReadMessage()
	})
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
	assert.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.cancel","event_id":"first-cancel","response_id":"active"}`)))
	select {
	case <-receivedCancel:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not receive the first cancel")
	}
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.cancel","event_id":"second-cancel","response_id":"active"}`)))
	rejected := readResponsesWSTestEvent(t, fixture.client)
	assert.Equal(t, "error", rejected["type"])
	assert.Equal(t, float64(http.StatusBadRequest), rejected["status"])
	assert.Equal(t, "second-cancel", rejected["event_id"])
	rejectedError, _ := rejected["error"].(map[string]any)
	assert.Contains(t, rejectedError["message"], "already pending")
	release <- struct{}{}
	assert.Equal(t, "response.completed", readResponsesWSTestEvent(t, fixture.client)["type"])
	fixture.closeAndWait(t)
	assertResponsesWSAccounting(t, fixture, []int{1000})
}

// A control error resolves the outstanding control, so a corrected cancel is
// forwarded instead of being rejected as still pending.
func TestResponsesWebSocketAcceptsCancelAfterControlError(t *testing.T) {
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
		if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"active","status":"in_progress"}}`))) {
			return
		}
		_, cancel, err := ws.ReadMessage()
		if !assert.NoError(t, err) || !assert.JSONEq(t, `{"type":"response.cancel","response_id":"wrong"}`, string(cancel)) {
			return
		}
		if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"response_not_found","message":"No such response"}}`))) {
			return
		}
		_, cancel, err = ws.ReadMessage()
		if !assert.NoError(t, err) || !assert.JSONEq(t, `{"type":"response.cancel","response_id":"active"}`, string(cancel)) {
			return
		}
		if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.cancelled","response":{"id":"active","status":"cancelled","usage":{"input_tokens":1000,"output_tokens":0,"total_tokens":1000}}}`))) {
			return
		}
		_, _, _ = ws.ReadMessage()
	})
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
	assert.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.cancel","response_id":"wrong"}`)))
	cancelError := readResponsesWSTestEvent(t, fixture.client)
	assert.Equal(t, "error", cancelError["type"])
	assert.Equal(t, float64(http.StatusBadRequest), cancelError["status"])
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.cancel","response_id":"active"}`)))
	assert.Equal(t, "response.cancelled", readResponsesWSTestEvent(t, fixture.client)["type"])
	fixture.closeAndWait(t)
	assertResponsesWSAccounting(t, fixture, []int{1000})
}

// A late error that names the previous response must not end the request
// that follows it on the same connection, whether that response completed or
// failed.
func TestResponsesWebSocketIgnoresLateErrorForPreviousResponse(t *testing.T) {
	for _, tc := range []struct {
		name, firstTerminal, firstTerminalType string
	}{
		{name: "after completed", firstTerminalType: "response.completed", firstTerminal: `{"type":"response.completed","response":{"id":"first","status":"completed","usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`},
		{name: "after error", firstTerminalType: "error", firstTerminal: `{"type":"error","response_id":"first","status":500,"error":{"type":"server_error","code":"server_error","message":"Internal server error"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
				for _, turn := range [][]string{
					{`{"type":"response.created","response":{"id":"first","status":"in_progress"}}`, tc.firstTerminal},
					{
						`{"type":"error","response_id":"first","status":500,"error":{"type":"server_error","code":"server_error","message":"late failure"}}`,
						`{"type":"response.created","response":{"id":"second","status":"in_progress"}}`,
						`{"type":"response.completed","response":{"id":"second","status":"completed","usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`,
					},
				} {
					if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
						return
					}
					for _, event := range turn {
						if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
							return
						}
					}
				}
				_, _, _ = ws.ReadMessage()
			})
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"first"}`)))
			assert.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
			assert.Equal(t, tc.firstTerminalType, readResponsesWSTestEvent(t, fixture.client)["type"])
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"second"}`)))
			created := readResponsesWSTestEvent(t, fixture.client)
			require.Equal(t, "response.created", created["type"], "the late error must not reach the client or end the request: %v", created)
			assert.Equal(t, "response.completed", readResponsesWSTestEvent(t, fixture.client)["type"])
			fixture.closeAndWait(t)
			assertResponsesWSAccounting(t, fixture, []int{1000, 1000})
		})
	}
}

// An error that names a different response than the active one is relayed to
// the client and leaves the active generation running.
func TestResponsesWebSocketForwardsErrorForOtherResponseWithoutEndingRequest(t *testing.T) {
	const strayError = `{"type":"error","response_id":"other","status":500,"error":{"type":"server_error","code":"server_error","message":"unrelated failure"}}`
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
		if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		for _, event := range []string{
			`{"type":"response.created","response":{"id":"active","status":"in_progress"}}`,
			strayError,
			`{"type":"response.completed","response":{"id":"active","status":"completed","usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010}}}`,
		} {
			if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
				return
			}
		}
		_, _, _ = ws.ReadMessage()
	})
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
	assert.Equal(t, "response.created", readResponsesWSTestEvent(t, fixture.client)["type"])
	stray, err := common.Marshal(readResponsesWSTestEvent(t, fixture.client))
	require.NoError(t, err)
	assert.JSONEq(t, strayError, string(stray))
	assert.Equal(t, "response.completed", readResponsesWSTestEvent(t, fixture.client)["type"])
	fixture.closeAndWait(t)
	assertResponsesWSAccounting(t, fixture, []int{1000})
	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).Find(&logs).Error)
	require.Len(t, logs, 1)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &other))
	stream, _ := other["stream_status"].(map[string]any)
	assert.Equal(t, "ok", stream["status"])
	assert.Equal(t, "completed", stream["response_status"])
}

// Requests rejected before a RelayInfo exists reach the model health sampler
// with the HTTP classification: routing failures count against the model,
// business rejections such as a token model limit do not.
func TestResponsesWebSocketPreRoutingRejectionsFollowHealthClassification(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		name    string
		reject  func(*testing.T, *responsesWSBillingTest)
		status  int
		sampled bool
	}{
		{name: "no eligible channel", status: http.StatusServiceUnavailable, sampled: true, reject: func(t *testing.T, fixture *responsesWSBillingTest) {
			require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", fixture.channel.Id).Update("enabled", false).Error)
		}},
		{name: "token model limit", status: http.StatusForbidden, reject: func(t *testing.T, fixture *responsesWSBillingTest) {
			// Update through the model so the cached token is invalidated.
			fixture.token.ModelLimitsEnabled = true
			fixture.token.ModelLimits = "other-model"
			require.NoError(t, fixture.token.Update())
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(*websocket.Conn, *http.Request) {
				t.Error("rejected request reached upstream")
			})
			tc.reject(t, fixture)
			require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
			rejected := readResponsesWSTestEvent(t, fixture.client)
			assert.Equal(t, "error", rejected["type"])
			assert.Equal(t, float64(tc.status), rejected["status"])
			fixture.closeAndWait(t)
			assertResponsesWSAccounting(t, fixture, nil)
			if !tc.sampled {
				keys, err := common.RDB.Keys(context.Background(), "perf:ws-billing:*").Result()
				require.NoError(t, err)
				assert.Empty(t, keys, "a business rejection must not affect model health")
				return
			}
			requests, successes := waitPerfCounters(t, 1)
			assert.Equal(t, int64(1), requests)
			assert.Zero(t, successes)
		})
	}
}
