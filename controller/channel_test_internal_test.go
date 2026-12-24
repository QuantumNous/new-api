package controller

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetChannelDefaultBaseURLsUsesBuiltInDefaults(t *testing.T) {
	originalBaseURLs := constant.ChannelBaseURLs
	constant.ChannelBaseURLs = append([]string(nil), originalBaseURLs...)
	constant.ChannelBaseURLs[constant.ChannelTypeDeepSeek] = "https://deepseek.server.example"
	t.Cleanup(func() {
		constant.ChannelBaseURLs = originalBaseURLs
	})

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/default_base_urls", nil)
	GetChannelDefaultBaseURLs(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool           `json:"success"`
		Data    map[int]string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	assert.Equal(t, "https://deepseek.server.example", response.Data[constant.ChannelTypeDeepSeek])
	assert.Equal(t, "https://api.openai.com", response.Data[constant.ChannelTypeOpenAI])
	assert.NotContains(t, response.Data, constant.ChannelTypeAzure)
	assert.NotContains(t, response.Data, constant.ChannelTypeNewAPI)
	assert.NotContains(t, response.Data, constant.ChannelTypeTaskPlugin)
	assert.Equal(t, "https://opencode.ai/inference/openai", response.Data[constant.ChannelTypeOpenCode])
}

func TestValidateChannelProxy(t *testing.T) {
	tests := []struct {
		name    string
		proxy   string
		wantErr bool
	}{
		{name: "empty"},
		{name: "http", proxy: "http://proxy.example:8080"},
		{name: "https", proxy: "https://proxy.example:8443"},
		{name: "socks5", proxy: "socks5://proxy.example"},
		{name: "socks5h", proxy: "socks5h://proxy.example:1080/"},
		{name: "unsupported", proxy: "ftp://proxy.example", wantErr: true},
		{name: "path", proxy: "socks5://proxy.example:1080/path", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setting, err := common.Marshal(dto.ChannelSettings{Proxy: test.proxy})
			require.NoError(t, err)
			channel := &model.Channel{
				Type:    constant.ChannelTypeOpenAI,
				Setting: common.GetPointer(string(setting)),
			}

			err = validateChannel(channel, false)

			if test.wantErr {
				require.ErrorContains(t, err, "invalid channel proxy")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestValidateChannelRequiresNewAPIBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		baseURL *string
		wantErr bool
	}{
		{name: "missing", wantErr: true},
		{name: "blank", baseURL: common.GetPointer("  "), wantErr: true},
		{name: "configured", baseURL: common.GetPointer("https://new-api.example")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			channel := &model.Channel{
				Type:    constant.ChannelTypeNewAPI,
				BaseURL: test.baseURL,
			}

			err := validateChannel(channel, false)

			if test.wantErr {
				require.ErrorContains(t, err, "New API channel base URL cannot be empty")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestNewAPIChannelRegistration(t *testing.T) {
	apiType, ok := common.ChannelType2APIType(constant.ChannelTypeNewAPI)

	require.True(t, ok)
	assert.Equal(t, constant.APITypeNewAPI, apiType)
	assert.Equal(t, "New API", constant.GetChannelTypeName(constant.ChannelTypeNewAPI))
	require.Greater(t, len(constant.ChannelBaseURLs), constant.ChannelTypeNewAPI)
	assert.Empty(t, constant.ChannelBaseURLs[constant.ChannelTypeNewAPI])
}

func TestOpenCodeChannelRegistration(t *testing.T) {
	apiType, ok := common.ChannelType2APIType(constant.ChannelTypeOpenCode)

	require.True(t, ok)
	assert.Equal(t, constant.APITypeOpenCode, apiType)
	assert.Equal(t, "OpenCode", constant.GetChannelTypeName(constant.ChannelTypeOpenCode))
	assert.Equal(t, "https://opencode.ai/inference/openai", constant.GetChannelBaseURL(constant.ChannelTypeOpenCode))
	assert.Equal(t, "opencode", channelOwnerName(constant.ChannelTypeOpenCode))
	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
	}, common.GetEndpointTypesByChannelType(constant.ChannelTypeOpenCode, "deepseek-v4.1-flash"))
	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAIResponse,
	}, common.GetEndpointTypesByChannelType(constant.ChannelTypeOpenCode, "o3-pro"))
	assert.Equal(t, []constant.EndpointType{
		constant.EndpointTypeImageGeneration,
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
	}, common.GetEndpointTypesByChannelType(constant.ChannelTypeOpenCode, "gpt-image-2.5-sunburst"))
}

func TestResponsesCompactChannelSupport(t *testing.T) {
	tests := []struct {
		name        string
		channelType int
		apiType     int
		want        bool
	}{
		{name: "OpenAI", channelType: constant.ChannelTypeOpenAI, apiType: constant.APITypeOpenAI, want: true},
		{name: "Azure", channelType: constant.ChannelTypeAzure, apiType: constant.APITypeOpenAI, want: true},
		{name: "Codex", channelType: constant.ChannelTypeCodex, apiType: constant.APITypeCodex, want: true},
		{name: "Advanced Custom", channelType: constant.ChannelTypeAdvancedCustom, apiType: constant.APITypeAdvancedCustom, want: true},
		{name: "Sub2API", channelType: constant.ChannelTypeSub2API, apiType: constant.APITypeSub2API, want: true},
		{name: "New API", channelType: constant.ChannelTypeNewAPI, apiType: constant.APITypeNewAPI, want: true},
		{name: "OpenCode", channelType: constant.ChannelTypeOpenCode, apiType: constant.APITypeOpenCode, want: false},
		{name: "Anthropic", channelType: constant.ChannelTypeAnthropic, apiType: constant.APITypeAnthropic, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, common.SupportsResponsesCompact(test.channelType, test.apiType))
		})
	}
}

func TestMultiprotocolGatewayEndpointTypes(t *testing.T) {
	want := []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
		constant.EndpointTypeOpenAIResponseCompact,
		constant.EndpointTypeAnthropic,
		constant.EndpointTypeGemini,
		constant.EndpointTypeOpenAIAlphaSearch,
	}

	assert.Equal(t, want, common.GetEndpointTypesByChannelType(constant.ChannelTypeNewAPI, "gpt-5"))
	assert.Equal(t, want, common.GetEndpointTypesByChannelType(constant.ChannelTypeSub2API, "gpt-5"))
}

func TestCopyChannelRejectsInvalidLegacyProxySettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	settingBytes, err := common.Marshal(dto.ChannelSettings{
		Proxy: "socks5://proxy.example/legacy-path",
	})
	require.NoError(t, err)
	setting := string(settingBytes)
	origin := &model.Channel{
		Type:    constant.ChannelTypeOpenAI,
		Name:    "legacy proxy channel",
		Key:     "test-key",
		Models:  "gpt-test",
		Group:   "default",
		Setting: &setting,
	}
	require.NoError(t, db.Create(origin).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", origin.Id)}}
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/copy", nil)

	CopyChannel(ctx)

	assert.Contains(t, recorder.Body.String(), "invalid channel settings")
	var channelCount int64
	require.NoError(t, db.Model(&model.Channel{}).Count(&channelCount).Error)
	assert.Equal(t, int64(1), channelCount)
}

func TestDeleteChannelResetsProxyCacheWhenPreReadFails(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}))
	service.ResetProxyClientCache()
	t.Cleanup(service.ResetProxyClientCache)

	proxyURL := "http://proxy.example:8080"
	beforeDelete, err := service.GetHttpClientWithProxy(proxyURL)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{{Key: "id", Value: "999999"}}
	ctx.Request = httptest.NewRequest(http.MethodDelete, "/api/channel/999999", nil)

	DeleteChannel(ctx)

	assert.Contains(t, recorder.Body.String(), `"success":true`)
	afterDelete, err := service.GetHttpClientWithProxy(proxyURL)
	require.NoError(t, err)
	assert.NotSame(t, beforeDelete, afterDelete)
}

func TestDeleteChannelBatchReportsAndAuditsActualDeletedCount(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}))
	channel := &model.Channel{Name: "existing", Key: "test-key"}
	require.NoError(t, db.Create(channel).Error)

	requestBody, err := common.Marshal(ChannelBatch{Ids: []int{channel.Id, 999999}})
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodDelete, "/api/channel/batch", bytes.NewReader(requestBody))
	ctx.Request.Header.Set("Content-Type", "application/json")

	DeleteChannelBatch(ctx)

	var response struct {
		Success bool  `json:"success"`
		Data    int64 `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.Equal(t, int64(1), response.Data)

	var auditLog model.AuditLog
	require.NoError(t, db.Order("id desc").First(&auditLog).Error)
	var auditData struct {
		Operation struct {
			Params map[string]any `json:"params"`
		} `json:"op"`
	}
	encodedAudit, err := common.Marshal(auditLog.Other)
	require.NoError(t, err)
	require.NoError(t, common.Unmarshal(encodedAudit, &auditData))
	assert.Equal(t, float64(1), auditData.Operation.Params["count"])
}

func TestSettleTestQuotaUsesTieredBilling(t *testing.T) {
	info := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:   "tiered_expr",
			ExprString:    `param("stream") == true ? tier("stream", p * 3) : tier("base", p * 2)`,
			ExprHash:      billingexpr.ExprHashString(`param("stream") == true ? tier("stream", p * 3) : tier("base", p * 2)`),
			GroupRatio:    1,
			EstimatedTier: "stream",
			QuotaPerUnit:  common.QuotaPerUnit,
			ExprVersion:   1,
		},
		BillingRequestInput: &billingexpr.RequestInput{
			Body: []byte(`{"stream":true}`),
		},
	}

	quota, result := settleTestQuota(info, types.PriceData{
		ModelRatio:      1,
		CompletionRatio: 2,
	}, &dto.Usage{
		PromptTokens: 1000,
	})

	require.Equal(t, 1500, quota)
	require.NotNil(t, result)
	require.Equal(t, "stream", result.MatchedTier)
}

func TestBuildTestLogOtherInjectsTieredInfo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	info := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode: "tiered_expr",
			ExprString:  `tier("base", p * 2)`,
		},
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	priceData := types.PriceData{
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1},
	}
	usage := &dto.Usage{
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 12,
		},
	}

	requestRules := []billingexpr.RequestRuleTrace{{
		Cond:       `param("service_tier") == "fast"`,
		Multiplier: 2,
		Matched:    true,
	}}
	other := buildTestLogOther(ctx, info, priceData, usage, &billingexpr.TieredResult{
		MatchedTier:  "base",
		RequestRules: requestRules,
	})

	fields := other.Snapshot()
	require.Equal(t, "tiered_expr", fields["billing_mode"])
	require.Equal(t, "base", fields["matched_tier"])
	require.Equal(t, requestRules, fields["request_rules"])
	require.NotEmpty(t, fields["expr_b64"])
}

func TestResolveChannelTestUserIDUsesRequestUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("id", 2)

	userID, err := resolveChannelTestUserID(ctx)

	require.NoError(t, err)
	require.Equal(t, 2, userID)
}

func TestSelectChannelsForAutomaticTestPassiveRecoveryOnlyUsesAutoDisabled(t *testing.T) {
	channels := []*model.Channel{
		{Id: 1, Status: common.ChannelStatusEnabled},
		{Id: 2, Status: common.ChannelStatusAutoDisabled},
		{Id: 3, Status: common.ChannelStatusManuallyDisabled},
	}

	selected := selectChannelsForAutomaticTest(channels, operation_setting.ChannelTestModePassiveRecovery)

	require.Len(t, selected, 1)
	require.Equal(t, 2, selected[0].Id)
}

func TestSelectChannelsForAutomaticTestScheduledSkipsManualDisabled(t *testing.T) {
	channels := []*model.Channel{
		{Id: 1, Status: common.ChannelStatusEnabled},
		{Id: 2, Status: common.ChannelStatusAutoDisabled},
		{Id: 3, Status: common.ChannelStatusManuallyDisabled},
	}

	selected := selectChannelsForAutomaticTest(channels, operation_setting.ChannelTestModeScheduledAll)

	require.Len(t, selected, 2)
	require.Equal(t, 1, selected[0].Id)
	require.Equal(t, 2, selected[1].Id)
}

func TestSelectChannelsForAutomaticTestAutoBanOnlyUsesEligibleChannels(t *testing.T) {
	autoBanEnabled := 1
	autoBanDisabled := 0
	channels := []*model.Channel{
		{Id: 1, Status: common.ChannelStatusEnabled, AutoBan: &autoBanEnabled},
		{Id: 2, Status: common.ChannelStatusEnabled, AutoBan: &autoBanDisabled},
		{Id: 3, Status: common.ChannelStatusAutoDisabled, AutoBan: &autoBanEnabled},
		{Id: 4, Status: common.ChannelStatusManuallyDisabled, AutoBan: &autoBanEnabled},
		{Id: 5, Status: common.ChannelStatusEnabled},
	}

	selected := selectChannelsForAutomaticTest(channels, operation_setting.ChannelTestModeAutoBanOnly)

	require.Len(t, selected, 2)
	require.Equal(t, 1, selected[0].Id)
	require.Equal(t, 3, selected[1].Id)
}

func TestRunChannelTestWorkersHonorsConfiguredConcurrency(t *testing.T) {
	originalInterval := common.RequestInterval
	common.RequestInterval = 0
	t.Cleanup(func() { common.RequestInterval = originalInterval })

	channels := []*model.Channel{
		{Id: 1, Status: common.ChannelStatusEnabled},
		{Id: 2, Status: common.ChannelStatusEnabled},
		{Id: 3, Status: common.ChannelStatusEnabled},
		{Id: 4, Status: common.ChannelStatusEnabled},
	}
	started := make(chan struct{}, len(channels))
	release := make(chan struct{})
	var active atomic.Int32
	var maxActive atomic.Int32
	progress := make([]int, 0, len(channels)+1)
	summaryResult := make(chan channelTestSummary, 1)

	go func() {
		summaryResult <- runChannelTestWorkers(
			context.Background(),
			channels,
			2,
			func(_ context.Context, _ *model.Channel) channelTestSummary {
				current := active.Add(1)
				defer active.Add(-1)
				for {
					observed := maxActive.Load()
					if current <= observed || maxActive.CompareAndSwap(observed, current) {
						break
					}
				}
				started <- struct{}{}
				<-release
				return channelTestSummary{Tested: 1, Succeeded: 1}
			},
			func(processed, _ int) {
				progress = append(progress, processed)
			},
		)
	}()

	<-started
	<-started
	select {
	case <-started:
		t.Fatal("started more channel tests than the configured concurrency")
	default:
	}
	close(release)

	summary := <-summaryResult

	assert.Equal(t, int32(2), maxActive.Load())
	assert.Equal(t, channelTestSummary{Tested: 4, Succeeded: 4}, summary)
	assert.Equal(t, []int{0, 1, 2, 3, 4}, progress)
}

func TestRunChannelTestWorkersStopsAfterCancellation(t *testing.T) {
	originalInterval := common.RequestInterval
	common.RequestInterval = 0
	t.Cleanup(func() { common.RequestInterval = originalInterval })

	ctx, cancel := context.WithCancel(context.Background())
	channels := []*model.Channel{
		{Id: 1, Status: common.ChannelStatusEnabled},
		{Id: 2, Status: common.ChannelStatusEnabled},
		{Id: 3, Status: common.ChannelStatusEnabled},
		{Id: 4, Status: common.ChannelStatusEnabled},
	}
	started := make(chan struct{}, len(channels))
	progress := make([]int, 0, 1)
	summaryResult := make(chan channelTestSummary, 1)

	go func() {
		summaryResult <- runChannelTestWorkers(
			ctx,
			channels,
			2,
			func(ctx context.Context, _ *model.Channel) channelTestSummary {
				started <- struct{}{}
				<-ctx.Done()
				return channelTestSummary{Tested: 1, Succeeded: 1}
			},
			func(processed, _ int) {
				progress = append(progress, processed)
			},
		)
	}()

	<-started
	<-started
	cancel()

	summary := <-summaryResult

	select {
	case <-started:
		t.Fatal("started another channel test after cancellation")
	default:
	}
	assert.Equal(t, channelTestSummary{Tested: 2, Succeeded: 2}, summary)
	assert.Equal(t, []int{0}, progress)
}

func TestTestAllChannelsRejectsExistingActiveTask(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))

	existing, err := model.CreateSystemTask(model.SystemTaskTypeChannelTest, nil, nil)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/test", nil)

	TestAllChannels(ctx)

	require.Equal(t, http.StatusConflict, recorder.Code)
	require.Contains(t, recorder.Body.String(), existing.TaskID)
	require.Contains(t, recorder.Body.String(), "A channel test task is already running or queued")
}

func TestGPUStackDiscovery(t *testing.T) {
	service.InitHttpClient()
	assert.Empty(t, constant.GetChannelBaseURL(constant.ChannelTypeGPUStack))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
		// Echo the requested path as a model ID to check preview and saved discovery.
		_, _ = fmt.Fprintf(w, `{"data":[{"id":%q}]}`, r.URL.Path)
	}))
	defer server.Close()

	for _, tc := range []struct{ input, prefix string }{
		{"/gpu", "/gpu"}, {"/gpu/", "/gpu"}, {"/gpu/v1", "/gpu"},
		{"/gpu/v1/", "/gpu"}, {"/gpu/v1/v1", "/gpu/v1"},
	} {
		ch := &model.Channel{Type: constant.ChannelTypeGPUStack, BaseURL: common.GetPointer(server.URL + tc.input), Key: "test-token"}
		body, err := common.Marshal(ch)
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(body))
		FetchModels(ctx)
		want := tc.prefix + "/v1/models"
		require.Contains(t, rec.Body.String(), `"data":["`+want+`"]`)
		require.NoError(t, validateChannel(ch, true))
		assert.Equal(t, server.URL+tc.prefix, ch.GetBaseURL())
		ids, err := fetchChannelUpstreamModelIDs(ch)
		require.NoError(t, err)
		assert.Equal(t, []string{want}, ids)
	}
	for _, url := range []string{"", "   ", "/v1", "file:///tmp", "https://x:y@host", "https://host?key=x", "https://host#fragment"} {
		ch := &model.Channel{Type: constant.ChannelTypeGPUStack, BaseURL: &url, Key: "test-token"}
		assert.Error(t, validateChannel(ch, true))
	}
}

func TestGPUStackChannelEdits(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}))

	ch := &model.Channel{
		Type: constant.ChannelTypeGPUStack, Status: common.ChannelStatusEnabled, Name: "gpu",
		Key: "test-key", Models: "chat", Group: "default", BaseURL: common.GetPointer("https://host/gpu/v1"),
	}
	require.NoError(t, model.DB.Create(ch).Error)
	for _, tc := range []struct {
		patch, wantURL string
		invalid        bool
	}{
		{`"type":65,"base_url":"https://host/gpu/v1"`, "https://host/gpu/v1", false},
		{`"base_url":"https://host/gpu/v1/"`, "https://host/gpu/v1", false},
		{`"type":65,"name":"renamed"`, "https://host/gpu/v1", false},
		{`"base_url":"https://second.example:8443/gpu/v1"`, "https://second.example:8443/gpu/v1", false},
		{`"base_url":"https://new.example/v1"`, "https://new.example", false},
		{`"base_url":"file:///invalid"`, "https://new.example", true},
		{`"base_url":""`, "https://new.example", true},
	} {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", 1)
		ctx.Set("role", common.RoleRootUser)
		body := fmt.Sprintf(`{"id":%d,%s}`, ch.Id, tc.patch)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/", strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		UpdateChannel(ctx)
		if tc.invalid {
			assert.Contains(t, rec.Body.String(), `"success":false`)
			assert.Contains(t, rec.Body.String(), `"message_key":"Invalid GPUStack server URL"`)
		} else {
			require.Contains(t, rec.Body.String(), `"success":true`)
		}
		saved, err := model.GetChannelById(ch.Id, true)
		require.NoError(t, err)
		assert.Equal(t, tc.wantURL, saved.GetBaseURL())
		assert.Equal(t, ch.Key, saved.Key)
		assert.Equal(t, ch.Type, saved.Type)
	}
}

func TestGPUStackStaleChannelEdit(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}))
	original := &model.Channel{
		Type: constant.ChannelTypeOpenAI, Key: "original", Models: "chat", Group: "default",
		BaseURL: common.GetPointer("https://old.example"),
	}
	require.NoError(t, model.DB.Create(original).Error)

	// A URL-only edit passed validation while the channel was still OpenAI.
	stale := &model.Channel{Id: original.Id, BaseURL: common.GetPointer("file:///invalid")}
	require.NoError(t, normalizeGPUStackBaseURL(stale, original))
	converted := &model.Channel{Id: original.Id, Type: constant.ChannelTypeGPUStack, BaseURL: common.GetPointer("https://gpu.example")}
	require.NoError(t, normalizeGPUStackBaseURL(converted, original))
	require.NoError(t, converted.UpdateFrom(original, nil))
	replace := func(string) (string, error) { return "replacement", nil }
	require.ErrorIs(t, stale.UpdateFrom(original, replace), model.ErrChannelEndpointChanged)
	current, err := model.GetChannelById(original.Id, true)
	require.NoError(t, err)
	assert.Equal(t, constant.ChannelTypeGPUStack, current.Type)
	assert.Equal(t, "https://gpu.example", current.GetBaseURL())
	assert.Equal(t, "original", current.Key)

	// Two edits of the same provider must also agree on the original path.
	changed := &model.Channel{Id: current.Id, BaseURL: common.GetPointer("https://gpu.example/prefix")}
	require.NoError(t, changed.UpdateFrom(current, replace))
	require.ErrorIs(t, converted.UpdateFrom(current, nil), model.ErrChannelEndpointChanged)
	saved, err := model.GetChannelById(current.Id, true)
	require.NoError(t, err)
	assert.Equal(t, "https://gpu.example/prefix", saved.GetBaseURL())
	assert.Equal(t, "replacement", saved.Key)
}

func TestMultiKeyEditPreservesKeyState(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}))
	for _, tc := range []struct {
		name, before, after string
		target              int
	}{
		{"reorder", "a\nb\nc", "b\na\nc", 0},
		{"remove earlier", "a\nb\nc", "c\nb", 1},
		{"remove disabled", "a\nb\nc", "c\nd", -1},
		{"append", "a\nb", "a\nb\nc", 1},
		{"duplicate", "b\nb\nc", "b\nc\nb", 2},
		{"JSON", `["a","b"]`, `["b","c"]`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := &model.Channel{
				Type: constant.ChannelTypeOpenAI, Key: tc.before, Models: "chat", Group: "default",
				ChannelInfo: model.ChannelInfo{
					IsMultiKey: true, MultiKeyPollingIndex: 1, MultiKeyMode: constant.MultiKeyModePolling,
					MultiKeyStatusList:     map[int]int{1: 2},
					MultiKeyDisabledReason: map[int]string{1: "disabled"},
					MultiKeyDisabledTime:   map[int]int64{1: 123},
				},
			}
			require.NoError(t, model.DB.Create(ch).Error)
			edit := &model.Channel{Id: ch.Id, Key: tc.after}
			edit.ChannelInfo.MultiKeyMode = constant.MultiKeyModeRandom
			require.NoError(t, edit.UpdateFrom(ch, func(string) (string, error) { return tc.after, nil }))
			saved, err := model.GetChannelById(ch.Id, true)
			require.NoError(t, err)
			info := saved.ChannelInfo
			assert.Equal(t, tc.after, saved.Key)
			assert.Equal(t, len(saved.GetKeys()), info.MultiKeySize)
			assert.Equal(t, constant.MultiKeyModeRandom, info.MultiKeyMode)
			if tc.target < 0 {
				assert.Empty(t, info.MultiKeyStatusList)
				assert.Empty(t, info.MultiKeyDisabledReason)
				assert.Empty(t, info.MultiKeyDisabledTime)
				assert.Zero(t, info.MultiKeyPollingIndex)
				return
			}
			assert.Equal(t, map[int]int{tc.target: 2}, info.MultiKeyStatusList)
			assert.Equal(t, map[int]string{tc.target: "disabled"}, info.MultiKeyDisabledReason)
			assert.Equal(t, map[int]int64{tc.target: 123}, info.MultiKeyDisabledTime)
			assert.Equal(t, tc.target, info.MultiKeyPollingIndex)
		})
	}
}

func TestGPUStackMappingCycleFailsHealthCheck(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	ch := &model.Channel{Type: constant.ChannelTypeGPUStack, Models: "a", ModelMapping: common.GetPointer(`{"a":"b","b":"a"}`)}
	require.NoError(t, model.DB.Create(ch).Error)
	result := testChannel(t.Context(), ch, 1, "a", "", false)
	require.Error(t, result.localErr)
	require.NotNil(t, result.context)
	require.NotNil(t, result.context.Request)
	assert.Equal(t, 1, result.context.GetInt("id"))
	assert.NotPanics(t, func() { _ = result.context.ClientIP() })
	require.NotNil(t, result.newAPIError)
	assert.Equal(t, relaytypes.ErrorCodeChannelModelMappedError, result.newAPIError.GetErrorCode())
	summary := testChannelForHealthCheck(t.Context(), ch, 1, false, 60000)
	assert.Equal(t, 1, summary.Failed)
	assert.Zero(t, summary.Succeeded)
}

func TestGPUStackModelProbes(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  constant.EndpointType
	}{
		{"vision-chat", constant.EndpointTypeOpenAI},
		{"Qwen3-VL-Embedding-8B", constant.EndpointTypeEmbeddings},
		{"bge-large-en-v1.5", constant.EndpointTypeEmbeddings},
		{"bge-reranker-v2-m3", constant.EndpointTypeJinaRerank},
		{"Qwen3-ASR-1.7B", gpuStackTranscription},
		{"whisper-1", gpuStackTranscription},
		{"Qwen3-TTS-CustomVoice", gpuStackSpeech},
	} {
		assert.Equal(t, tc.want, gpuStackTestEndpoint(tc.model), tc.model)
	}
}

func TestGPUStackRoutes(t *testing.T) {
	apiType, ok := common.ChannelType2APIType(constant.ChannelTypeGPUStack)
	require.True(t, ok)
	channel := model.Channel{Type: constant.ChannelTypeGPUStack}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: channel.Type, ChannelBaseUrl: "https://inference.example/prefix",
			ChannelOtherSettings: channel.GetOtherSettings(), ApiKey: "test-key", UpstreamModelName: "chat",
		},
		OriginModelName: "chat", IsStream: true,
	}
	for _, path := range []string{
		"/v1/chat/completions", "/v1/completions", "/v1/responses", "/v1/messages",
		"/v1/embeddings", "/v1/images/generations", "/v1/images/edits",
		"/v1/audio/speech", "/v1/audio/transcriptions", "/v1/rerank", "/rerank",
	} {
		info.RequestURLPath = path
		adaptor := relay.GetAdaptor(apiType)
		require.NotNil(t, adaptor)
		adaptor.Init(info)
		upstream, err := adaptor.GetRequestURL(info)
		require.NoError(t, err)
		assert.Equal(t, "https://inference.example/prefix/v1"+strings.TrimPrefix(path, "/v1"), upstream)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, path, nil)
		headers := http.Header{}
		require.NoError(t, adaptor.SetupRequestHeader(c, &headers, info))
		assert.Equal(t, "Bearer test-key", headers.Get("Authorization"))
		if path == "/v1/chat/completions" {
			assert.Empty(t, adaptor.GetModelList())
			req := &dto.GeneralOpenAIRequest{Model: "chat", Stream: common.GetPointer(true), StreamOptions: &dto.StreamOptions{IncludeUsage: true}}
			converted, err := adaptor.ConvertOpenAIRequest(c, info, req)
			require.NoError(t, err)
			body, err := common.Marshal(converted)
			require.NoError(t, err)
			assert.Contains(t, string(body), `"include_usage":true`)
		}
	}
}

func TestGPUStackRerankUsage(t *testing.T) {
	apiType, ok := common.ChannelType2APIType(constant.ChannelTypeGPUStack)
	require.True(t, ok)
	for _, tc := range []struct {
		body   string
		tokens int
		local  bool
	}{
		{`{"results":[{"index":0,"relevance_score":0.9}],"meta":{"tokens":null}}`, 17, true},
		{`{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":12}}`, 12, false},
		{`{"results":[{"index":0,"relevance_score":0.9}],"usage":{"prompt_tokens":11}}`, 11, false},
		{`{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":0}}`, 0, false},
		{`{"results":[{"index":0,"relevance_score":0.9}],"usage":{"prompt_tokens":0}}`, 0, false},
		{`{"results":[]}`, 0, false},
	} {
		channel := model.Channel{Type: constant.ChannelTypeGPUStack}
		info := &relaycommon.RelayInfo{
			ChannelMeta:    &relaycommon.ChannelMeta{ChannelType: channel.Type, ChannelOtherSettings: channel.GetOtherSettings()},
			RequestURLPath: "/v1/rerank", RelayMode: relayconstant.RelayModeRerank,
			RerankerInfo: &relaycommon.RerankerInfo{Documents: []any{"first"}},
		}
		info.SetEstimatePromptTokens(17)
		adaptor := relay.GetAdaptor(apiType)
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, info.RequestURLPath, nil)
		resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body))}
		result, apiErr := adaptor.DoResponse(c, resp, info)
		require.Nil(t, apiErr)
		usage, ok := result.(*dto.Usage)
		require.True(t, ok)
		assert.Equal(t, tc.tokens, usage.PromptTokens)
		assert.Equal(t, tc.tokens, usage.TotalTokens)
		assert.Equal(t, tc.local, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
	}
}

func TestGPUStackAudioProbes(t *testing.T) {
	speech, err := relaycommon.ApplyParamOverride([]byte(`{"model":"tts","response_format":"wav"}`), map[string]any{"response_format": "mp3", "voice": "alloy"}, nil)
	require.NoError(t, err)
	require.Contains(t, string(speech), `"mp3"`)
	speech, ct, err := gpuStackAudioProbeBody(relayconstant.RelayModeAudioSpeech, speech)
	require.NoError(t, err)
	assert.Equal(t, "application/json", ct)
	assert.JSONEq(t, `{"model":"tts","response_format":"wav","voice":"alloy"}`, string(speech))

	fields, err := relaycommon.ApplyParamOverride([]byte(`{"model":"whisper-1"}`), map[string]any{
		"language": "en", "temperature": 0, "stream": true, "response_format": "text",
		"flag": false, "file": "ignored", "timestamp_granularities[]": []string{"word", "segment"},
	}, nil)
	require.NoError(t, err)
	body, contentType, err := gpuStackAudioProbeBody(relayconstant.RelayModeAudioTranscription, fields)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	require.NoError(t, req.ParseMultipartForm(1024*1024))
	defer req.MultipartForm.RemoveAll()
	assert.Equal(t, "whisper-1", req.FormValue("model"))
	assert.Equal(t, "en", req.FormValue("language"))
	assert.Equal(t, "0", req.FormValue("temperature"))
	assert.Equal(t, "false", req.FormValue("stream"))
	assert.Equal(t, "json", req.FormValue("response_format"))
	assert.Equal(t, "false", req.FormValue("flag"))
	assert.Equal(t, []string{"word", "segment"}, req.MultipartForm.Value["timestamp_granularities[]"])
	assert.NotContains(t, req.MultipartForm.Value, "file")
	file, _, err := req.FormFile("file")
	require.NoError(t, err)
	defer file.Close()
	wav, err := io.ReadAll(file)
	require.NoError(t, err)
	require.Len(t, wav, 32044)
	assert.NoError(t, validateGPUStackProbe(gpuStackSpeech, wav))
	assert.NoError(t, validateGPUStackProbe(gpuStackTranscription, []byte(`{"text":""}`)))
	for _, ep := range []constant.EndpointType{gpuStackSpeech, gpuStackTranscription, constant.EndpointTypeJinaRerank, constant.EndpointTypeEmbeddings, constant.EndpointTypeOpenAI} {
		assert.Error(t, validateGPUStackProbe(ep, []byte(`{"error":"backend unavailable"}`)))
	}
}
