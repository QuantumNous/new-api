package controller

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelTagPagination(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			channels := []model.Channel{
				{Id: 1, Tag: new("b"), Name: "hit-b", Models: "target", Group: "vip", Type: 1},
				{Id: 2, Tag: new("a"), Name: "hit-a", Models: "target", Group: "default,vip", Type: 1},
				{Id: 3, Tag: new("a"), Name: "sibling", Models: "other", Group: "vip", Type: 1},
				{Id: 4, Tag: new("a"), Name: "another type", Group: "vip", Type: 2},
				{Id: 5, Tag: new("a"), Name: "another group", Group: "default", Type: 1},
				{Id: 6, Tag: new("0-disabled"), Name: "hit-disabled", Models: "target", Group: "vip", Type: 1, Status: common.ChannelStatusAutoDisabled},
				{Id: 7, Tag: new("0-other"), Name: "hit-other", Models: "target", Group: "vip", Type: 2},
				{Id: 8, Tag: new("c"), Name: "hit-c", Models: "other", Group: "vip", Type: 1},
				{Id: 9, Tag: new(""), Name: "hit-empty", Models: "target", Group: "vip", Type: 1},
				{Id: 10, Name: "hit-untagged", Models: "target", Group: "vip", Type: 1},
			}
			require.NoError(t, db.Create(&channels).Error)

			const filters = "group=vip&status=enabled&type=1&sort_by=id"
			const search = "/api/channel/search?keyword=hit&model=target&" + filters
			const tags = search + "&tag_mode=true&page_size=1"
			tagCounts := map[int]int{1: 3, 2: 2}
			for _, tc := range []struct {
				name    string
				handler gin.HandlerFunc
				path    string
				total   int
				ids     []int
				counts  map[int]int
			}{
				{"list", GetAllChannels, "/api/channel/?" + filters + "&tag_mode=true&page_size=1", 3, []int{3, 2}, map[int]int{1: 6, 2: 2}},
				{"first tag", SearchChannels, tags + "&p=1", 2, []int{3, 2}, tagCounts},
				{"second tag", SearchChannels, tags + "&p=2", 2, []int{1}, tagCounts},
				{"past last tag", SearchChannels, tags + "&p=3", 2, []int{}, tagCounts},
				{"overflowing offset", SearchChannels, fmt.Sprintf("%s&tag_mode=true&page_size=2&p=%d", search, math.MaxInt), 2, []int{}, tagCounts},
				{"no matches", SearchChannels, "/api/channel/search?tag_mode=true&keyword=missing", 0, []int{}, map[int]int{}},
				{"sort within tags", SearchChannels, search + "&tag_mode=true&page_size=2&sort_order=asc", 2, []int{2, 3, 1}, tagCounts},
				{"individual channels", SearchChannels, search + "&page_size=1&p=2", 4, []int{9}, map[int]int{1: 4, 2: 1}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var result struct {
						Success bool
						Data    struct {
							Total      int
							Items      []model.Channel
							TypeCounts map[int]int `json:"type_counts"`
						}
					}
					recorder := modelManagementRequest(t, tc.handler, http.MethodGet, tc.path, nil, &result)
					require.True(t, result.Success, recorder.Body.String())
					assert.Equal(t, tc.total, result.Data.Total)
					ids := make([]int, len(result.Data.Items))
					for i, item := range result.Data.Items {
						ids[i] = item.Id
					}
					assert.Equal(t, tc.ids, ids)
					assert.Equal(t, tc.counts, result.Data.TypeCounts)
				})
			}
		})
	}
}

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

	selected := selectChannelsForAutomaticTest(channels, channelTestTaskPayload{Mode: operation_setting.ChannelTestModePassiveRecovery})

	require.Len(t, selected, 1)
	require.Equal(t, 2, selected[0].Id)
}

func TestSelectChannelsForAutomaticTestScheduledSkipsManualDisabled(t *testing.T) {
	channels := []*model.Channel{
		{Id: 1, Status: common.ChannelStatusEnabled},
		{Id: 2, Status: common.ChannelStatusAutoDisabled},
		{Id: 3, Status: common.ChannelStatusManuallyDisabled},
	}

	selected := selectChannelsForAutomaticTest(channels, channelTestTaskPayload{Mode: operation_setting.ChannelTestModeScheduledAll})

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

	selected := selectChannelsForAutomaticTest(channels, channelTestTaskPayload{Mode: operation_setting.ChannelTestModeAutoBanOnly})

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

func TestChannelTestSchedulesCarryIndependentStartTimes(t *testing.T) {
	settings := &operation_setting.MonitorSetting{
		AutoTestChannelEnabled: true, AutoTestChannelMinutes: 5,
		ChannelRecoveryMinutes: 2, ChannelTestMode: operation_setting.ChannelTestModeScheduledAll,
	}
	channels := []*model.Channel{
		{Id: 1, Status: common.ChannelStatusEnabled},
		{Id: 2, Status: common.ChannelStatusAutoDisabled},
		{Id: 3, Status: common.ChannelStatusManuallyDisabled},
	}
	// A legacy row has no payload or recorded start. After a long round
	// recovery is already due when its lease is released.
	latest := &model.SystemTask{CreatedAt: 1000, UpdatedAt: 1120}
	for _, step := range []struct {
		now, started int64
		want         []*model.Channel
	}{
		{1120, 1130, channels[1:2]},
		{1240, 0, nil}, // queued for ten seconds, so the next start is 1250
		{1250, 1250, channels[1:2]},
		{1300, 1300, channels[:1]},
		{1370, 1370, channels[1:2]},
		{1600, 1600, channels[:2]}, // coalesce overdue work, no catch-up loop
	} {
		payload, due := nextChannelTest(settings, latest, step.now)
		require.Equal(t, step.want != nil, due, "at %d", step.now)
		if !due {
			continue
		}
		assert.Equal(t, step.want, selectChannelsForAutomaticTest(channels, payload), "at %d", step.now)
		encoded, err := common.Marshal(payload)
		require.NoError(t, err)
		result, err := common.Marshal(channelTestSummary{StartedAt: step.started})
		require.NoError(t, err)
		latest = &model.SystemTask{CreatedAt: step.now, UpdatedAt: step.started + 30, Payload: string(encoded), Result: string(result)}
	}

	settings.ChannelTestMode = operation_setting.ChannelTestModePassiveRecovery
	passive, due := nextChannelTest(settings, nil, 2000)
	require.True(t, due)
	assert.Equal(t, channels[1:2], selectChannelsForAutomaticTest(channels, passive))
	settings.ChannelTestMode = operation_setting.ChannelTestModeAutoBanOnly
	filtered, due := nextChannelTest(settings, latest, 1720)
	require.True(t, due)
	assert.Empty(t, selectChannelsForAutomaticTest(channels, filtered))
}

func TestChannelMonitorOptionsAndLegacyRunner(t *testing.T) {
	t.Setenv("CHANNEL_TEST_ENABLED", "true")
	t.Setenv("CHANNEL_TEST_FREQUENCY", "10")
	current := config.GlobalConfig.Get("monitor_setting").(*operation_setting.MonitorSetting)
	previous, options := *current, common.OptionMap
	t.Cleanup(func() {
		*current, common.OptionMap = previous, options
	})
	*current = operation_setting.MonitorSetting{
		AutoTestChannelMinutes: 5, ChannelRecoveryMinutes: 2,
		ChannelTestMode: operation_setting.ChannelTestModeAutoBanOnly, ChannelTestConcurrency: 10,
	}
	common.OptionMap = map[string]string{"monitor_setting.auto_test_channel_minutes": "5"}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	GetOptions(ctx)
	var response struct {
		Data    []model.Option                            `json:"data"`
		Monitor operation_setting.EffectiveMonitorSetting `json:"channel_monitor"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Contains(t, response.Data, model.Option{Key: "monitor_setting.auto_test_channel_minutes", Value: "5"})
	assert.True(t, response.Monitor.AutoTestChannelEnabled)
	assert.Equal(t, "CHANNEL_TEST_ENABLED", response.Monitor.EnabledBy)
	assert.Equal(t, "CHANNEL_TEST_FREQUENCY", response.Monitor.IntervalBy)
	assert.Equal(t, 10.0, response.Monitor.AutoTestChannelMinutes)
	assert.Equal(t, 2.0, response.Monitor.ChannelRecoveryMinutes)
	assert.Equal(t, "auto_ban_only", response.Monitor.ChannelTestMode)

	payload, due := (channelTestHandler{}).NextRun(&model.SystemTask{CreatedAt: 1000}, 1120)
	require.True(t, due)
	encoded, err := common.Marshal(payload)
	require.NoError(t, err)
	var legacy struct {
		Mode string `json:"mode"`
	}
	require.NoError(t, common.Unmarshal(encoded, &legacy))
	assert.Equal(t, "passive_recovery", legacy.Mode)
}

func TestChannelTestModelSelection(t *testing.T) {
	channel := &model.Channel{Models: "default-model,other-model"}
	assert.Equal(t, "default-model", resolveChannelTestModel(channel, ""))
	channel.TestModel = new(" configured-model ")
	assert.Equal(t, "configured-model", resolveChannelTestModel(channel, ""))
	assert.Equal(t, "manual", resolveChannelTestModel(channel, "manual"))
	assert.Equal(t, "gpt-4o-mini", resolveChannelTestModel(&model.Channel{}, ""))
}

func TestChannelRecoveryDatabaseMatrix(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			disable, enable := common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled
			t.Cleanup(func() {
				common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = disable, enable
			})
			common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = true, true
			channel := &model.Channel{Name: "probe", Type: 1, Status: common.ChannelStatusAutoDisabled, Models: "probe-a,probe-b", Group: "default", Key: "fixture-key"}
			require.NoError(t, channel.Insert())
			result := testResult{model: "mapped-a"}
			slow := applyChannelHealthCheck(channel, result, 49000, false, 20000)
			assert.Equal(t, 1, slow.Failed)
			assert.Equal(t, []channelRecoveryFailure{{
				ChannelID: channel.Id, Model: "mapped-a", Reason: "slow", ElapsedMS: 49000, ThresholdMS: 20000,
			}}, slow.RecoveryFailures)
			local := applyChannelHealthCheck(channel, testResult{localErr: fmt.Errorf("missing user")}, 1, false, 20000)
			assert.Equal(t, 1, local.Failed)
			assert.Zero(t, local.Succeeded)
			common.AutomaticEnableChannelEnabled = false
			off := applyChannelHealthCheck(channel, result, 1, false, 20000)
			require.Len(t, off.RecoveryFailures, 1)
			assert.Equal(t, "disabled", off.RecoveryFailures[0].Reason)
			common.AutomaticEnableChannelEnabled = true
			var current model.Channel
			require.NoError(t, db.First(&current, channel.Id).Error)
			assert.Equal(t, common.ChannelStatusAutoDisabled, current.Status)
			ok := applyChannelHealthCheck(channel, result, 20000, false, 20000)
			assert.Equal(t, 1, ok.Enabled)
			assert.Empty(t, ok.RecoveryFailures)
			require.NoError(t, db.First(&current, channel.Id).Error)
			assert.Equal(t, common.ChannelStatusEnabled, current.Status)
			// Simulate the operator disabling it while the last probe was in flight.
			require.NoError(t, db.Model(&current).Update("status", common.ChannelStatusManuallyDisabled).Error)
			stale := applyChannelHealthCheck(channel, result, 2000, false, 20000)
			assert.Zero(t, stale.Enabled)
			require.Len(t, stale.RecoveryFailures, 1)
			assert.Equal(t, "unchanged", stale.RecoveryFailures[0].Reason)
			require.NoError(t, db.First(&current, channel.Id).Error)
			assert.Equal(t, common.ChannelStatusManuallyDisabled, current.Status)
		})
	}
}

func TestChannelRecoveryTaskRecordsActualProbe(t *testing.T) {
	t.Setenv("TEST_CHANNEL_SQL_DSN", "")
	setupChannelCreateTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
	fetch := system_setting.GetFetchSetting()
	previousFetch, previousRatios := *fetch, ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() {
		*fetch = previousFetch
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
	})
	fetch.AllowPrivateIp = true
	fetch.AllowedPorts = []string{"1-65535"}
	service.InitHttpClient()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o-mini":1,"probe":1}`))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model string `json:"model"`
		}
		assert.NoError(t, common.DecodeJson(r.Body, &request))
		assert.Equal(t, "gpt-4o-mini", request.Model)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(524)
		_, _ = w.Write([]byte(`{"error":{"message":"private upstream details"}}`))
	}))
	t.Cleanup(upstream.Close)
	channel := model.Channel{
		Name: "recovery", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusAutoDisabled,
		Key: "fixture-key", BaseURL: &upstream.URL, Group: "default", Models: "probe,other",
		ModelMapping: new(`{"probe":"gpt-4o-mini"}`),
	}
	require.NoError(t, channel.Insert())
	handler := channelTestHandler{}
	task, err := model.CreateSystemTask(handler.Type(), channelTestTaskPayload{Mode: operation_setting.ChannelTestModePassiveRecovery, Recover: true}, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(task.ID, task.Type, "worker", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, ok)
	handler.Run(t.Context(), claimed, "worker")
	stored, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, stored)
	require.Equal(t, model.SystemTaskStatusSucceeded, stored.Status, stored.Error)
	var result channelTestSummary
	require.NoError(t, common.UnmarshalJsonStr(stored.Result, &result))
	assert.NotZero(t, result.StartedAt)
	assert.Equal(t, 1, result.Failed)
	require.Len(t, result.RecoveryFailures, 1)
	failure := result.RecoveryFailures[0]
	assert.Equal(t, channel.Id, failure.ChannelID)
	assert.Equal(t, "gpt-4o-mini", failure.Model)
	assert.Equal(t, "upstream", failure.Reason)
	assert.Equal(t, 524, failure.StatusCode)
	assert.NotContains(t, stored.Result, "private upstream details")
	assert.NotContains(t, stored.Result, channel.Key)
}

func TestChannelRecoveryEnablesUnsupportedProbe(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	disable, enable := common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = disable, enable
	})
	common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = true, true
	channel := &model.Channel{Name: "task-plugin-probe", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusAutoDisabled, Models: "jev", Group: "default", Key: "fixture-key"}
	require.NoError(t, channel.Insert())

	got := applyChannelHealthCheck(channel, testResult{unsupported: true, localErr: fmt.Errorf("Channel tests only support synchronous image generation for task endpoints")}, 5, false, 20000)

	assert.Equal(t, 1, got.Enabled)
	assert.Empty(t, got.RecoveryFailures)
	assert.Equal(t, 0, got.Tested)
	assert.Equal(t, 0, got.Failed)

	var current model.Channel
	require.NoError(t, db.First(&current, channel.Id).Error)
	assert.Equal(t, common.ChannelStatusEnabled, current.Status)
}

func TestChannelRecoveryUnsupportedProbeRestoresAutoDisabledKey(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	disable, enable := common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = disable, enable
	})
	common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = true, true
	channel := &model.Channel{
		Name: "task-plugin-multi-key", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusAutoDisabled,
		Models: "jev", Group: "default", Key: "key-a\nkey-b\nkey-c",
		ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 3, MultiKeyStatusList: map[int]int{
			0: common.ChannelStatusAutoDisabled,
			1: common.ChannelStatusManuallyDisabled,
			2: common.ChannelStatusAutoDisabled,
		}},
	}
	require.NoError(t, channel.Insert())

	got := applyChannelHealthCheck(channel, testResult{unsupported: true, localErr: fmt.Errorf("Channel tests only support synchronous image generation for task endpoints")}, 5, false, 20000)

	assert.Equal(t, 1, got.Enabled)
	assert.Empty(t, got.RecoveryFailures)
	var current model.Channel
	require.NoError(t, db.First(&current, channel.Id).Error)
	assert.Equal(t, common.ChannelStatusEnabled, current.Status)
	_, firstDisabled := current.ChannelInfo.MultiKeyStatusList[0]
	assert.False(t, firstDisabled, "first auto-disabled key should be restored")
	assert.Equal(t, common.ChannelStatusManuallyDisabled, current.ChannelInfo.MultiKeyStatusList[1], "manually disabled key must stay disabled")
	assert.Equal(t, common.ChannelStatusAutoDisabled, current.ChannelInfo.MultiKeyStatusList[2])
}

func TestChannelRecoveryUnsupportedProbeSkipsWhenAllKeysManuallyDisabled(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	disable, enable := common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = disable, enable
	})
	common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = true, true
	channel := &model.Channel{
		Name: "task-plugin-all-manual", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusAutoDisabled,
		Models: "jev", Group: "default", Key: "key-a\nkey-b",
		ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyStatusList: map[int]int{
			0: common.ChannelStatusManuallyDisabled,
			1: common.ChannelStatusManuallyDisabled,
		}},
	}
	require.NoError(t, channel.Insert())

	got := applyChannelHealthCheck(channel, testResult{unsupported: true, localErr: fmt.Errorf("unsupported probe")}, 5, false, 20000)

	assert.Equal(t, 0, got.Enabled)
	require.Len(t, got.RecoveryFailures, 1)
	assert.Equal(t, "unchanged", got.RecoveryFailures[0].Reason)
	var current model.Channel
	require.NoError(t, db.First(&current, channel.Id).Error)
	assert.Equal(t, common.ChannelStatusAutoDisabled, current.Status)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, current.ChannelInfo.MultiKeyStatusList[0])
	assert.Equal(t, common.ChannelStatusManuallyDisabled, current.ChannelInfo.MultiKeyStatusList[1])
}

func TestChannelRecoveryUnsupportedProbeRotatesRestoredKey(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	disable, enable := common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = disable, enable
	})
	common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = true, true
	channel := &model.Channel{
		Name: "task-plugin-rotate", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusAutoDisabled,
		Models: "jev", Group: "default", Key: "key-a\nkey-b",
		ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2,
			MultiKeyStatusList: map[int]int{
				0: common.ChannelStatusAutoDisabled,
				1: common.ChannelStatusAutoDisabled,
			},
			MultiKeyDisabledTime: map[int]int64{0: 200, 1: 100},
		},
	}
	require.NoError(t, channel.Insert())

	got := applyChannelHealthCheck(channel, testResult{unsupported: true, localErr: fmt.Errorf("unsupported probe")}, 5, false, 20000)
	assert.Equal(t, 1, got.Enabled)
	var current model.Channel
	require.NoError(t, db.First(&current, channel.Id).Error)
	assert.Equal(t, common.ChannelStatusEnabled, current.Status)
	// Key 1 has been disabled longer, so it is the one restored; key 0 stays auto-disabled.
	_, key0Disabled := current.ChannelInfo.MultiKeyStatusList[0]
	_, key1Disabled := current.ChannelInfo.MultiKeyStatusList[1]
	assert.True(t, key0Disabled, "key 0 should stay auto-disabled")
	assert.False(t, key1Disabled, "key 1 should be restored")
}

func TestChannelRecoveryUnsupportedProbeSkipsLoginDisabledChannel(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	disable, enable := common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = disable, enable
	})
	common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = true, true
	channel := &model.Channel{
		Name: "task-plugin-login", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusAutoDisabled,
		Models: "jev", Group: "default", Key: "key-a",
		OtherInfo: `{"status_reason":"` + model.ChannelStatusReasonPluginNeedsLogin + `"}`,
	}
	require.NoError(t, channel.Insert())

	got := applyChannelHealthCheck(channel, testResult{unsupported: true, localErr: fmt.Errorf("unsupported probe")}, 5, false, 20000)

	assert.Equal(t, 0, got.Enabled)
	require.Len(t, got.RecoveryFailures, 1)
	var current model.Channel
	require.NoError(t, db.First(&current, channel.Id).Error)
	assert.Equal(t, common.ChannelStatusAutoDisabled, current.Status)
	assert.Equal(t, model.ChannelStatusReasonPluginNeedsLogin, current.GetOtherInfo()["status_reason"])
}

func TestChannelRecoveryUnsupportedProbeSkipsLoginDisabledMultiKey(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	disable, enable := common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = disable, enable
	})
	common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled = true, true
	channel := &model.Channel{
		Name: "task-plugin-login-keys", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusAutoDisabled,
		Models: "jev", Group: "default", Key: "key-a\nkey-b",
		ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2,
			MultiKeyStatusList: map[int]int{
				0: common.ChannelStatusAutoDisabled,
				1: common.ChannelStatusAutoDisabled,
			},
			MultiKeyDisabledReason: map[int]string{
				0: model.ChannelStatusReasonPluginNeedsLogin,
				1: model.ChannelStatusReasonPluginNeedsLogin,
			},
			MultiKeyDisabledTime: map[int]int64{0: 100, 1: 200},
		},
	}
	require.NoError(t, channel.Insert())

	got := applyChannelHealthCheck(channel, testResult{unsupported: true, localErr: fmt.Errorf("unsupported probe")}, 5, false, 20000)

	assert.Equal(t, 0, got.Enabled)
	var current model.Channel
	require.NoError(t, db.First(&current, channel.Id).Error)
	assert.Equal(t, common.ChannelStatusAutoDisabled, current.Status)
	assert.Equal(t, common.ChannelStatusAutoDisabled, current.ChannelInfo.MultiKeyStatusList[0])
	assert.Equal(t, common.ChannelStatusAutoDisabled, current.ChannelInfo.MultiKeyStatusList[1])
}
