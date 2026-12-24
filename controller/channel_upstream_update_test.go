package controller

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAdvancedCustomModelListChannel(baseURL string, key string, upstreamPath string, auth *dto.AdvancedCustomRouteAuth) *model.Channel {
	config := &dto.AdvancedCustomConfig{
		Routes: []dto.AdvancedCustomRoute{
			{
				IncomingPath: dto.AdvancedCustomModelListPath,
				UpstreamPath: upstreamPath,
				Converter:    "none",
				Auth:         auth,
			},
		},
	}
	channel := &model.Channel{
		Type:    constant.ChannelTypeAdvancedCustom,
		Key:     key,
		BaseURL: &baseURL,
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: config})
	return channel
}

func TestParseOpenAIModelIDsStrictResponseContract(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		want      []string
		wantError string
	}{
		{name: "malformed JSON", body: `{"data":`, wantError: "invalid OpenAI Models response"},
		{name: "missing data", body: `{"object":"list"}`, wantError: "data is required"},
		{name: "null data", body: `{"data":null}`, wantError: "data is required"},
		{name: "empty data", body: `{"data":[]}`, wantError: "no valid model IDs"},
		{name: "partial page", body: `{"data":[{"id":"gpt"}],"has_more":true}`, wantError: "Failed to fetch models"},
		{name: "continuation token", body: `{"data":[{"id":"gpt"}],"next_page_token":"next"}`, wantError: "Failed to fetch models"},
		{name: "all IDs empty", body: `{"data":[{"id":""},{"id":"   "}]}`, wantError: "no valid model IDs"},
		{
			name: "filters empty IDs and normalizes valid IDs",
			body: `{"data":[{"id":" gpt-4.1 "},{"id":""},{"id":"gpt-4.1"},{"id":"o3"}]}`,
			want: []string{"gpt-4.1", "o3"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			models, err := parseOpenAIModelIDs([]byte(test.body), &model.Channel{Type: constant.ChannelTypeAdvancedCustom})
			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				require.Nil(t, models)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.want, models)
		})
	}
}

func TestFetchAdvancedCustomModelsAppliesHeaderOverrideAfterRouteAuth(t *testing.T) {
	type receivedRequest struct {
		Headers http.Header
		Host    string
	}
	received := make(chan receivedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- receivedRequest{Headers: r.Header.Clone(), Host: r.Host}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1"}]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "secret-key", "/provider/models", &dto.AdvancedCustomRouteAuth{
		Type:  dto.AdvancedCustomAuthTypeHeader,
		Name:  "X-Route-Key",
		Value: "route-{api_key}",
	})
	headerOverride := `{
		"X-Route-Key":"global-{api_key}",
		"X-Static":"static-value",
		"X-Client":"{client_header:X-Client}",
		"Host":"models.example.test",
		"*":""
	}`
	channel.HeaderOverride = &headerOverride

	models, err := fetchChannelUpstreamModelIDs(channel)
	require.NoError(t, err)
	require.Equal(t, []string{"gpt-4.1"}, models)

	request := <-received
	require.Equal(t, "global-secret-key", request.Headers.Get("X-Route-Key"))
	require.Equal(t, "static-value", request.Headers.Get("X-Static"))
	require.Empty(t, request.Headers.Get("X-Client"))
	require.Equal(t, "models.example.test", request.Host)
}

func TestFetchAdvancedCustomModelsUsesEnabledSavedMultiKey(t *testing.T) {
	authorization := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization <- r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1-mini"}]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "disabled-key\nenabled-key", "/v1/models", nil)
	channel.ChannelInfo = model.ChannelInfo{
		IsMultiKey: true,
		MultiKeyStatusList: map[int]int{
			0: common.ChannelStatusManuallyDisabled,
			1: common.ChannelStatusEnabled,
		},
	}

	models, err := fetchChannelUpstreamModelIDs(channel)
	require.NoError(t, err)
	require.Equal(t, []string{"gpt-4.1-mini"}, models)
	require.Equal(t, "Bearer enabled-key", <-authorization)
}

func TestFetchAdvancedCustomModelsRejectsNonOKResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"data":[{"id":"must-not-be-used"}]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "secret-key", "/v1/models", nil)
	models, err := fetchChannelUpstreamModelIDs(channel)
	require.ErrorContains(t, err, "status code: 502")
	require.Nil(t, models)
}

func TestFetchAdvancedCustomModelsRedactsQueryKeyFromTransportErrors(t *testing.T) {
	const secret = "secret key/+"
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	baseURL := server.URL
	server.Close()

	channel := newAdvancedCustomModelListChannel(baseURL, secret, "/v1/models", &dto.AdvancedCustomRouteAuth{
		Type:  dto.AdvancedCustomAuthTypeQuery,
		Name:  "custom-token",
		Value: "prefix-{api_key}",
	})

	_, err := fetchChannelUpstreamModelIDs(channel)
	require.Error(t, err)
	require.NotContains(t, err.Error(), secret)
	require.NotContains(t, err.Error(), "custom-token")
	require.NotContains(t, err.Error(), "prefix-")

	direct := sanitizeFetchModelsError(&url.Error{
		Op:  http.MethodGet,
		URL: baseURL + "/v1/models?custom-token=prefix-" + url.QueryEscape(secret),
		Err: errors.New("connection refused"),
	}, secret)
	require.EqualError(t, direct, "connection refused")

	queryValue := "prefix-" + secret
	queryError := sanitizeAdvancedCustomRequestError(
		errors.New("dial "+queryValue+": connection refused"),
		queryValue,
		baseURL+"/v1/models?custom-token="+url.QueryEscape(queryValue),
	)
	require.NotContains(t, queryError.Error(), queryValue)
	require.EqualError(t, queryError, "dial [REDACTED]: connection refused")
}

func TestFetchOrdinaryOpenAIModelsKeepsExistingEmptyDataBehavior(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list"}`))
	}))
	defer server.Close()

	baseURL := server.URL
	channel := &model.Channel{
		Type:    constant.ChannelTypeOpenAI,
		Key:     "ordinary-key",
		BaseURL: &baseURL,
	}
	models, err := fetchChannelUpstreamModelIDs(channel)
	require.NoError(t, err)
	require.Empty(t, models)
}

func TestFetchModelsAdvancedCustomCreatePreview(t *testing.T) {
	receivedAuthorization := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuthorization <- r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":[{"id":"preview-model"}]}`))
	}))
	defer server.Close()

	config := dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{
		IncomingPath: dto.AdvancedCustomModelListPath,
		UpstreamPath: "/preview/models",
		Converter:    "none",
	}}}
	configBytes, err := common.Marshal(config)
	require.NoError(t, err)
	rawConfig := string(configBytes)
	baseURL := server.URL
	emptyProxy := ""
	req := fetchModelsRequest{
		BaseURL:        &baseURL,
		Type:           constant.ChannelTypeAdvancedCustom,
		Key:            "create-preview-key",
		AdvancedCustom: &rawConfig,
		Proxy:          &emptyProxy,
	}
	body, err := common.Marshal(req)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	FetchModels(ctx)

	var response struct {
		Success bool     `json:"success"`
		Message string   `json:"message"`
		Data    []string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, response.Message)
	require.Equal(t, []string{"preview-model"}, response.Data)
	require.Equal(t, "Bearer create-preview-key", <-receivedAuthorization)
}

func TestFetchModelsAdvancedCustomEditPreviewUsesSavedKeyAndExplicitClears(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	receivedHeaders := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders <- r.Header.Clone()
		_, _ = w.Write([]byte(`{"data":[{"id":"edited-preview-model"}]}`))
	}))
	defer server.Close()

	savedChannel := newAdvancedCustomModelListChannel("http://127.0.0.1:1", "disabled-saved-key\nenabled-saved-key", "/saved/models", nil)
	savedChannel.Name = "saved advanced channel"
	savedChannel.Models = "old-model"
	savedChannel.ChannelInfo = model.ChannelInfo{
		IsMultiKey: true,
		MultiKeyStatusList: map[int]int{
			0: common.ChannelStatusManuallyDisabled,
			1: common.ChannelStatusEnabled,
		},
	}
	savedHeaderOverride := `{"X-Saved":"must-not-be-sent"}`
	savedChannel.HeaderOverride = &savedHeaderOverride
	savedChannel.SetSetting(dto.ChannelSettings{Proxy: "http://127.0.0.1:1"})
	require.NoError(t, db.Create(savedChannel).Error)

	preserved, err := buildAdvancedCustomModelPreviewChannel(fetchModelsRequest{ChannelID: savedChannel.Id})
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:1", preserved.GetBaseURL())
	require.Equal(t, savedHeaderOverride, *preserved.HeaderOverride)
	require.Equal(t, "http://127.0.0.1:1", preserved.GetSetting().Proxy)

	previewConfig := dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{
		IncomingPath: dto.AdvancedCustomModelListPath,
		UpstreamPath: "/edited/models",
		Converter:    "none",
	}}}
	configBytes, err := common.Marshal(previewConfig)
	require.NoError(t, err)
	rawConfig := string(configBytes)
	baseURL := server.URL
	explicitEmpty := ""
	req := fetchModelsRequest{
		ChannelID:      savedChannel.Id,
		BaseURL:        &baseURL,
		Type:           constant.ChannelTypeAdvancedCustom,
		Key:            "request-key-must-be-ignored",
		AdvancedCustom: &rawConfig,
		HeaderOverride: &explicitEmpty,
		Proxy:          &explicitEmpty,
	}
	cleared, err := buildAdvancedCustomModelPreviewChannel(fetchModelsRequest{
		ChannelID:      savedChannel.Id,
		BaseURL:        &explicitEmpty,
		AdvancedCustom: &rawConfig,
		HeaderOverride: &explicitEmpty,
		Proxy:          &explicitEmpty,
	})
	require.NoError(t, err)
	require.NotNil(t, cleared.BaseURL)
	require.Empty(t, *cleared.BaseURL)
	require.NotNil(t, cleared.HeaderOverride)
	require.Empty(t, *cleared.HeaderOverride)
	require.Empty(t, cleared.GetSetting().Proxy)

	body, err := common.Marshal(req)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	FetchModels(ctx)

	var response struct {
		Success bool     `json:"success"`
		Message string   `json:"message"`
		Data    []string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, response.Message)
	require.Equal(t, []string{"edited-preview-model"}, response.Data)
	require.NotContains(t, recorder.Body.String(), "enabled-saved-key")
	require.NotContains(t, recorder.Body.String(), "request-key-must-be-ignored")

	headers := <-receivedHeaders
	require.Equal(t, "Bearer enabled-saved-key", headers.Get("Authorization"))
	require.Empty(t, headers.Get("X-Saved"))
}

func TestManagedMappingPreservesOriginalAndRollsBackFailedEdit(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.SystemTask{}))
	ch := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "fixture", Name: "managed", Status: common.ChannelStatusEnabled, Group: "default", Models: "A/current,current", ModelMapping: common.GetPointer(`{"A/current":"current"}`), ModelMappingManaged: common.GetPointer(`{"A/current":{"target":"current","source":"rule","owns_original":true}}`)}
	require.NoError(t, ch.Insert())
	before, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_model BEFORE INSERT ON abilities WHEN NEW.model='invalid' BEGIN SELECT RAISE(ABORT, 'reject'); END`).Error)
	edit := *before
	edit.Models = "invalid"
	edit.ModelMappingManaged = nil
	err = edit.UpdateWithLockedKeyChange(before, func(locked *model.Channel) error { locked.Key = "replacement"; return nil }, true)
	require.Error(t, err)
	saved, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, before.Key, saved.Key)
	assert.Equal(t, before.Models, saved.Models)
	assert.Equal(t, before.ModelMappingManaged, saved.ModelMappingManaged)
	metadata := model.Model{ModelName: "A/current"}
	require.NoError(t, db.Create(&metadata).Error)
	_, err = model.DeleteModelMetadata([]int{metadata.Id}, true, false)
	require.NoError(t, err)
	saved, err = model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, "current", saved.Models)
	assert.Nil(t, saved.ModelMappingManaged)
	assert.JSONEq(t, "{}", saved.GetModelMapping())
	var abilities []string
	require.NoError(t, db.Model(&model.Ability{}).Where("channel_id = ?", ch.Id).Pluck("model", &abilities).Error)
	assert.Equal(t, []string{"current"}, abilities)
}

func TestManagedMappingBatchLifecycle(t *testing.T) {
	setupModelListControllerTestDB(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer enabled", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":[{"id":"raw"}]}`))
	}))
	defer server.Close()
	ch := model.Channel{Type: constant.ChannelTypeOpenAI, BaseURL: &server.URL, Key: "disabled\nenabled", Name: "multi", Group: "default", Models: "A/raw,mine", ModelMapping: common.GetPointer(`{"A/raw":"raw","mine":"raw"}`), ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeyMode: constant.MultiKeyModePolling, MultiKeyStatusList: map[int]int{0: common.ChannelStatusManuallyDisabled}}}
	require.NoError(t, prepareChannelModelEdit(&ch, &model.Channel{}, []ModelMappingAction{{Action: "track", Alias: "A/raw", Target: "raw"}}))
	assert.Equal(t, 0, ch.ChannelInfo.MultiKeyPollingIndex)
	require.NoError(t, ch.Insert())
	before, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	edit := *before
	require.NoError(t, prepareChannelModelEdit(&edit, before, []ModelMappingAction{{Action: "release", Alias: "A/raw", Target: "raw"}, {Action: "adopt", Alias: "mine", Target: "raw"}}))
	require.NotNil(t, edit.ModelMappingManaged)
	assert.JSONEq(t, `{"mine":{"target":"raw","source":"batch"}}`, *edit.ModelMappingManaged)
	excluded := edit
	require.NoError(t, prepareChannelModelEdit(&excluded, &edit, []ModelMappingAction{{Action: "exclude", Alias: "mine", Target: "raw"}}))
	assert.Equal(t, "A/raw", excluded.Models)
	assert.JSONEq(t, `{"A/raw":"raw"}`, excluded.GetModelMapping())
	assert.Nil(t, excluded.ModelMappingManaged)
	assert.Equal(t, []string{"raw"}, excluded.GetOtherSettings().UpstreamModelUpdateIgnoredModels)
}

func TestManagedMappingRulePreviewAndDistribution(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"data":[{"id":"gpt-6.3"}]}`)) }))
	defer server.Close()
	for _, prefix := range []string{"渠道A/", "渠道B/"} {
		alias := prefix + "gpt-6.3"
		rule := &dto.UpstreamModelMappingRule{Type: "add-prefix", Value: prefix, Enabled: true}
		channel := model.Channel{Type: constant.ChannelTypeOpenAI, BaseURL: &server.URL, Name: prefix, Key: "fixture", Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-6.3,custom", ModelMapping: common.GetPointer(`{"custom":"gpt-6.3"}`)}
		require.NoError(t, channel.Insert())
		before, err := model.GetChannelById(channel.Id, true)
		require.NoError(t, err)
		body, err := common.Marshal(gin.H{"channel_id": channel.Id, "rule": rule, "upstream_models": []string{"gpt-6.3"}})
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		PreviewChannelModelMapping(ctx)
		var res struct {
			Success bool
			Data    struct{ State model.ChannelModelState }
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &res))
		require.True(t, res.Success, rec.Body.String())
		assert.Equal(t, []string{"custom", alias}, res.Data.State.Models)
		var count int64
		require.NoError(t, db.Model(&model.Ability{}).Where("model=?", alias).Count(&count).Error)
		assert.Zero(t, count)
		channel.SetOtherSettings(dto.ChannelOtherSettings{UpstreamModelMappingRule: rule})
		require.ErrorContains(t, prepareChannelModelEdit(&channel, before, []ModelMappingAction{{Action: "apply_rule", Upstream: []string{"stale"}}}), "Reload")
		require.NoError(t, prepareChannelModelEdit(&channel, before, []ModelMappingAction{{Action: "apply_rule", Upstream: []string{"gpt-6.3"}}}))
		require.NoError(t, channel.UpdateFrom(before))
		selected, err := model.GetChannel("default", alias, 0, nil)
		require.NoError(t, err)
		require.NotNil(t, selected)
		assert.Equal(t, channel.Id, selected.Id)
		ctx.Set("model_mapping", selected.GetModelMapping())
		info := &relaycommon.RelayInfo{OriginModelName: alias}
		require.NoError(t, helper.ModelMappedHelper(ctx, info, nil))
		assert.Equal(t, "gpt-6.3", info.UpstreamModelName)
		require.ErrorContains(t, model.CommitChannelModelSync(before, &channel, true), "Reload")
		legacy := *selected
		legacy.OtherSettings = "{}"
		require.NoError(t, prepareChannelModelEdit(&legacy, selected, nil))
		assert.NotNil(t, legacy.GetOtherSettings().UpstreamModelMappingRule)
		restore := *selected
		restore.OtherSettings = `{"upstream_model_mapping_rule":null}`
		require.NoError(t, prepareChannelModelEdit(&restore, selected, []ModelMappingAction{{Action: "restore"}}))
		assert.Nil(t, restore.ModelMappingManaged)
		assert.ElementsMatch(t, []string{"custom", "gpt-6.3"}, restore.GetModels())
		assert.JSONEq(t, `{"custom":"gpt-6.3"}`, restore.GetModelMapping())
	}
	raw, err := model.GetChannel("default", "gpt-6.3", 0, nil)
	require.NoError(t, err)
	assert.Nil(t, raw)
}

func TestManagedMappingOnlySelectedAndExplicitEmptyList(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.SystemTask{}, &model.CasbinRule{}, &model.AuthzRole{}, &model.AuthFlow{}, &model.Log{}, &model.AuditLog{}))
	require.NoError(t, authz.Init(db))
	service.InitHttpClient()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"one"},{"id":"two"}]}`))
	}))
	defer server.Close()
	rule := &dto.UpstreamModelMappingRule{Type: "add-prefix", Value: "A/", Enabled: true}
	ch := model.Channel{Type: constant.ChannelTypeOpenAI, BaseURL: &server.URL, Name: "selection", Key: "fixture", Status: common.ChannelStatusEnabled, Group: "default", Models: "old"}
	ch.SetOtherSettings(dto.ChannelOtherSettings{UpstreamModelMappingRule: rule})
	require.NoError(t, ch.Insert())
	upstream := []string{"one", "two"}
	selection := []string{"one"}
	preview, err := common.Marshal(gin.H{"channel_id": ch.Id, "models": "", "rule": rule, "upstream_models": upstream, "selected": selection})
	require.NoError(t, err)
	response, raw := callChannelAPI(t, PreviewChannelModelMapping, http.MethodPost, "/", string(preview))
	require.True(t, response.Success, raw)
	var result struct {
		State model.ChannelModelState
		Plan  service.ChannelModelMappingPlan
	}
	require.NoError(t, common.Unmarshal(response.Data, &result))
	assert.Equal(t, []string{"A/one"}, result.State.Models)
	assert.Equal(t, map[string]string{"one": "A/one"}, result.Plan.Aliases)
	request, err := common.Marshal(gin.H{"id": ch.Id, "models": "", "mapping_actions": []ModelMappingAction{{Action: "apply_rule", Upstream: upstream, Selected: selection}}})
	require.NoError(t, err)
	response, raw = callChannelAPI(t, UpdateChannel, http.MethodPut, "/api/channel", string(request))
	require.True(t, response.Success, raw)
	saved, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, "A/one", saved.Models)
	assert.JSONEq(t, `{"A/one":"one"}`, saved.GetModelMapping())
	edit := *saved
	require.NoError(t, prepareChannelModelEdit(&edit, saved, []ModelMappingAction{{Action: "apply_rule", Upstream: upstream, Selected: []string{"two"}}}))
	assert.Equal(t, "A/one,A/two", edit.Models)
	request, err = common.Marshal(gin.H{"id": ch.Id, "models": nil, "mapping_actions": []ModelMappingAction{{Action: "apply_rule", Upstream: upstream, Selected: []string{"two"}}}})
	require.NoError(t, err)
	response, raw = callChannelAPI(t, UpdateChannel, http.MethodPut, "/api/channel", string(request))
	require.True(t, response.Success, raw)
	updated, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, edit.Models, updated.Models)
	require.Error(t, prepareChannelModelEdit(&edit, saved, []ModelMappingAction{{Action: "apply_rule", Upstream: upstream, Selected: []string{"unknown"}}}))
}

func TestManagedMappingChainAndKeyStatus(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	ch := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "one\ntwo", Status: common.ChannelStatusEnabled, Group: "default", Models: "A,B", ModelMapping: common.GetPointer(`{"A":"B","B":"vendor/gpt"}`), ModelMappingManaged: common.GetPointer(`{"A":{"source":"batch","target":"B"}}`)}
	ch.ChannelInfo.IsMultiKey = true
	ch.ChannelInfo.MultiKeySize = 2
	require.NoError(t, ch.Insert())
	before, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	ch.ChannelInfo.MultiKeyStatusList = map[int]int{0: common.ChannelStatusManuallyDisabled}
	require.NoError(t, db.Model(&ch).Update("channel_info", ch.ChannelInfo).Error)
	require.ErrorContains(t, model.CommitChannelModelSync(before, before, false), "Reload")
	require.NoError(t, ch.ReconcileModelList(db, "B", nil))
	assert.Equal(t, []string{"vendor/gpt"}, ch.GetOtherSettings().UpstreamModelUpdateIgnoredModels)
	ch.Setting = common.GetPointer("{")
	_, _, err = channelModelChanges(&ch, dto.ChannelOtherSettings{UpstreamModelMappingRule: &dto.UpstreamModelMappingRule{Enabled: true, Type: "add-prefix", Value: "A/"}})
	require.ErrorContains(t, err, "passthrough")
	assert.Equal(t, "{", *ch.Setting)
}

func TestManagedMappingRuleSafety(t *testing.T) {
	for _, tt := range []struct {
		rule dto.UpstreamModelMappingRule
		want string
	}{
		{dto.UpstreamModelMappingRule{Type: "add-prefix", Value: "A/"}, "A/vendor/gpt-v1"},
		{dto.UpstreamModelMappingRule{Type: "add-suffix", Value: "-a"}, "vendor/gpt-v1-a"},
		{dto.UpstreamModelMappingRule{Type: "strip-prefix", Values: []string{"x/", "vendor/"}}, "gpt-v1"},
		{dto.UpstreamModelMappingRule{Type: "strip-suffix", Values: []string{"-v1"}}, "vendor/gpt"},
		{dto.UpstreamModelMappingRule{Type: "replace", Find: "vendor", ReplaceWith: "$&"}, "$&/gpt-v1"},
	} {
		tt.rule.Enabled = true
		s, err := (&model.Channel{}).ReadModelState()
		require.NoError(t, err)
		_, err = applyChannelRule(s, dto.ChannelOtherSettings{UpstreamModelMappingRule: &tt.rule}, []string{"vendor/gpt-v1"}, nil, false)
		require.NoError(t, err)
		assert.Equal(t, []string{tt.want}, s.Models)
		assert.Equal(t, "vendor/gpt-v1", s.Managed[tt.want].Target)
	}
	state, err := (&model.Channel{Models: "manual", ModelMapping: common.GetPointer(`{"manual":"custom"}`)}).ReadModelState()
	require.NoError(t, err)
	rule := &dto.UpstreamModelMappingRule{Enabled: true, Type: "strip-prefix", Values: []string{"a/", "b/"}}
	settings := dto.ChannelOtherSettings{UpstreamModelMappingRule: rule, UpstreamModelUpdateIgnoredModels: []string{"regex:^skip"}}
	plan, err := applyChannelRule(state, settings, []string{"a/manual", "a/same", "b/same", "skip", "plain"}, nil, false)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"a/manual", "a/same", "b/same"}, plan.Conflicts)
	assert.Equal(t, []string{"manual"}, state.Models)
	assert.Equal(t, "custom", state.Mapping["manual"])
	rule.Enabled = false
	plan, err = service.BuildChannelModelMappingPlan(state, []string{"new"}, settings)
	require.NoError(t, err)
	assert.Empty(t, plan.Add)
	rule.Enabled = true
	rule.KeepOriginal = true
	_, err = applyChannelRule(state, settings, []string{"a/one"}, nil, false)
	require.NoError(t, err)
	assert.True(t, state.Managed["one"].OwnsOriginal)
	assert.True(t, state.RemoveManaged("one"))
	assert.Equal(t, []string{"manual"}, state.Models)
	require.Error(t, service.ValidateUpstreamModelMappingRule(&dto.UpstreamModelMappingRule{Type: "add-prefix", Value: strings.Repeat("x", 256)}))
}

func TestManagedMappingRejectsMissingProviderIDs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"models":[{"name":"one","slug":"one"},{}]}`))
	}))
	defer server.Close()
	ch := &model.Channel{Type: constant.ChannelTypeOllama, Key: "fixture", BaseURL: &server.URL, ModelMappingManaged: common.GetPointer(`{}`)}
	models, err := fetchChannelUpstreamModelIDs(ch)
	require.ErrorContains(t, err, "Invalid upstream model name")
	assert.Empty(t, models)
	_, models, err = service.FetchCodexModels(t.Context(), server.Client(), server.URL, &service.CodexOAuthKey{AccessToken: "fixture", AccountID: "example"}, "test")
	require.ErrorContains(t, err, "Invalid upstream model name")
	assert.Empty(t, models)
}

func TestManagedMappingRejectsIncompleteGeminiCatalog(t *testing.T) {
	var secondPage atomic.Value
	secondPage.Store(`{}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("pageToken") == "next" {
			_, _ = w.Write([]byte(secondPage.Load().(string)))
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini"}],"nextPageToken":"next"}`))
	}))
	defer server.Close()
	ch := &model.Channel{Type: constant.ChannelTypeGemini, Key: "fixture", BaseURL: &server.URL}
	for _, body := range []string{`{}`, `{"models":null}`, `{"models":[{"name":42}]}`, `{"models":[{"name":" models/ "}]}`, `{"models":[{"name":"models/gemini"}],"nextPageToken":"next"}`} {
		secondPage.Store(body)
		models, err := fetchChannelUpstreamModelIDs(ch)
		require.Error(t, err)
		assert.Empty(t, models)
	}
	secondPage.Store(`{"models":[{"name":" models/other "}]}`)
	models, err := fetchChannelUpstreamModelIDs(ch)
	require.NoError(t, err)
	assert.Equal(t, []string{"gemini", "other"}, models)
}

func TestManagedMappingRechecksRemoval(t *testing.T) {
	setupModelListControllerTestDB(t)
	var response atomic.Value
	response.Store(`{"data":[{"id":"other"}]}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(response.Load().(string))) }))
	defer server.Close()
	settings := dto.ChannelOtherSettings{UpstreamModelUpdateCheckEnabled: true, UpstreamModelUpdateAutoSyncEnabled: true, UpstreamModelUpdateAutoRemoveManaged: true}
	ch := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "fixture", BaseURL: &server.URL, Name: "managed", Group: "default", Models: "A/raw,other", ModelMapping: common.GetPointer(`{"A/raw":"raw"}`), ModelMappingManaged: common.GetPointer(`{"A/raw":{"source":"batch","target":"raw"}}`)}
	ch.SetOtherSettings(settings)
	require.NoError(t, ch.Insert())
	_, _, err := checkAndPersistChannelUpstreamModelUpdates(&ch, &settings, true, true)
	require.NoError(t, err)
	require.Contains(t, settings.UpstreamModelMappingMissing, "A/raw")
	request, err := common.Marshal(gin.H{"id": ch.Id, "remove_models": []string{"A/raw"}, "preview": gin.H{"models": ch.Models, "model_mapping": ch.ModelMapping, "model_mapping_managed": `{"A/raw":{"source":"batch","target":"raw","owns_original":true}}`}})
	require.NoError(t, err)
	reply, raw := callChannelAPI(t, ApplyChannelUpstreamModelUpdates, http.MethodPost, "/", string(request))
	assert.False(t, reply.Success, raw)
	assert.Contains(t, raw, "Channel changed")
	response.Store(`{"data":[{"id":"other"},{}]}`)
	_, _, err = checkAndPersistChannelUpstreamModelUpdates(&ch, &settings, true, true)
	require.Error(t, err)
	assert.Empty(t, settings.UpstreamModelMappingMissing)
	assert.Contains(t, ch.GetModels(), "A/raw")
	response.Store(`{"data":[{"id":"other"}],"has_more":true}`)
	_, _, err = checkAndPersistChannelUpstreamModelUpdates(&ch, &settings, true, true)
	require.Error(t, err)
	assert.Empty(t, settings.UpstreamModelMappingMissing)
	assert.Contains(t, ch.GetModels(), "A/raw")
	response.Store(`{"data":[]}`)
	_, _, err = checkAndPersistChannelUpstreamModelUpdates(&ch, &settings, true, true)
	require.Error(t, err)
	assert.Empty(t, settings.UpstreamModelMappingMissing)
	response.Store(`{"data":[{"id":"other"}]}`)
	changed, _, err := checkAndPersistChannelUpstreamModelUpdates(&ch, &settings, true, true)
	require.NoError(t, err)
	assert.False(t, changed)
	response.Store(`{"data":[{"id":"other"},{"id":"raw"}]}`)
	_, removed, _, _, changed, err := applyChannelUpstreamModelUpdates(&ch, nil, nil, []string{"A/raw"})
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Empty(t, removed)
	assert.Contains(t, ch.GetModels(), "A/raw")
	assert.Empty(t, ch.GetOtherSettings().UpstreamModelMappingMissing)
}

func TestManagedMappingIndirectReferences(t *testing.T) {
	s, err := (&model.Channel{Models: "gpt@thinking:on"}).ReadModelState()
	require.NoError(t, err)
	settings := dto.ChannelOtherSettings{UpstreamModelMappingRule: &dto.UpstreamModelMappingRule{Enabled: true, Type: "strip-prefix", Values: []string{"vendor/"}}}
	plan, err := service.BuildChannelModelMappingPlan(s, []string{"vendor/gpt"}, settings)
	require.NoError(t, err)
	assert.Empty(t, plan.Add)
	assert.Equal(t, []string{"vendor/gpt"}, plan.Conflicts)
	s.Mapping["gpt"] = "vendor/gpt"
	s.Managed["gpt"] = model.ManagedModelMapping{Source: model.MappingBatch, Target: "vendor/gpt"}
	assert.False(t, s.RemoveManaged("gpt"))
	plan, err = service.BuildChannelModelMappingPlan(s, []string{"vendor/gpt"}, settings)
	require.NoError(t, err)
	assert.Empty(t, plan.Remove)
	empty, err := (&model.Channel{}).ReadModelState()
	require.NoError(t, err)
	settings.UpstreamModelMappingRule.KeepOriginal = true
	empty.Mapping["custom"] = "gpt"
	settings.UpstreamModelUpdateIgnoredModels = []string{model.IgnoredModelID("regex:.*")}
	plan, err = service.BuildChannelModelMappingPlan(empty, []string{"gpt", "gpt@thinking:on", "regex:.*"}, settings)
	require.NoError(t, err)
	assert.Equal(t, []string{"regex:.*"}, plan.Ignored)
	assert.Equal(t, []string{"gpt", "gpt@thinking:on"}, plan.Add)
	empty.Models = []string{"custom", "gpt"}
	plan, err = service.BuildChannelModelMappingPlan(empty, []string{"other"}, settings)
	require.NoError(t, err)
	assert.Equal(t, []string{"gpt"}, plan.Remove)
	assert.Empty(t, plan.Targets)
}

func TestManagedMappingRemovalLimits(t *testing.T) {
	for _, tt := range []struct{ total, missing, want int }{{1, 1, 0}, {4, 2, 2}, {10, 3, 0}, {11, 3, 3}, {100, 20, 0}} {
		s, err := (&model.Channel{}).ReadModelState()
		require.NoError(t, err)
		settings := dto.ChannelOtherSettings{UpstreamModelUpdateCheckEnabled: true, UpstreamModelUpdateAutoSyncEnabled: true, UpstreamModelUpdateAutoRemoveManaged: true}
		upstream := []string{"other"}
		for i := range tt.total {
			target := fmt.Sprint(i)
			alias := "A/" + target
			s.Managed[alias] = model.ManagedModelMapping{Source: model.MappingBatch, Target: target}
			s.Mapping[alias] = target
			s.Models = append(s.Models, alias)
			if i >= tt.missing {
				upstream = append(upstream, target)
			}
		}
		p, err := service.BuildChannelModelMappingPlan(s, upstream, settings)
		require.NoError(t, err)
		assert.Empty(t, service.ManagedRemovals(s, p, &settings))
		assert.Len(t, service.ManagedRemovals(s, p, &settings), tt.want)
	}
}

func TestManagedMappingSync(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt"},{"id":"next"}]}`))
	}))
	defer upstream.Close()
	ch := &model.Channel{Name: "managed", Type: constant.ChannelTypeOpenAI, Key: "fixture", BaseURL: &upstream.URL, Group: "default", Status: common.ChannelStatusEnabled, Models: "mine,A/old,manual", ModelMapping: common.GetPointer(`{"mine":"gpt","A/old":"old","manual":"old"}`), ModelMappingManaged: common.GetPointer(`{"A/old":{"source":"batch","target":"old"}}`)}
	settings := dto.ChannelOtherSettings{UpstreamModelUpdateCheckEnabled: true, UpstreamModelUpdateAutoSyncEnabled: true, UpstreamModelUpdateAutoRemoveManaged: true, UpstreamModelMappingRule: &dto.UpstreamModelMappingRule{Enabled: true, Type: "add-prefix", Value: "A/"}}
	ch.SetOtherSettings(settings)
	require.NoError(t, ch.Insert())
	changed, n, err := checkAndPersistChannelUpstreamModelUpdates(ch, &settings, true, true)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 2, n)
	assert.Equal(t, []string{"A/old"}, settings.UpstreamModelUpdateLastRemovedModels)
	_, _, err = checkAndPersistChannelUpstreamModelUpdates(ch, &settings, true, false)
	require.NoError(t, err)
	assert.Contains(t, ch.GetModels(), "A/old")
	changed, n, err = checkAndPersistChannelUpstreamModelUpdates(ch, &settings, true, true)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Zero(t, n)
	stored, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"mine", "manual", "A/gpt", "A/next"}, stored.GetModels())
	assert.JSONEq(t, `{"mine":"gpt","manual":"old","A/gpt":"gpt","A/next":"next"}`, stored.GetModelMapping())
	require.NotNil(t, stored.ModelMappingManaged)
	assert.NotContains(t, *stored.ModelMappingManaged, "A/old")
	var names []string
	require.NoError(t, db.Model(&model.Ability{}).Where("channel_id = ?", ch.Id).Pluck("model", &names).Error)
	assert.ElementsMatch(t, stored.GetModels(), names)
	changed, n, err = checkAndPersistChannelUpstreamModelUpdates(ch, &settings, true, true)
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Zero(t, n)
}

func TestFailedAdvancedCustomDetectionDoesNotStageFullRemoval(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "secret-key", "/v1/models", nil)
	channel.Name = "empty discovery response"
	channel.Models = "gpt-4.1,o3"
	settings := channel.GetOtherSettings()
	settings.UpstreamModelUpdateCheckEnabled = true
	settings.UpstreamModelUpdateAutoSyncEnabled = true
	channel.SetOtherSettings(settings)
	require.NoError(t, db.Create(channel).Error)

	modelsChanged, autoAdded, err := checkAndPersistChannelUpstreamModelUpdates(channel, &settings, true, true)
	require.ErrorContains(t, err, "no valid model IDs")
	require.False(t, modelsChanged)
	require.Zero(t, autoAdded)
	require.Empty(t, settings.UpstreamModelUpdateLastDetectedModels)
	require.Empty(t, settings.UpstreamModelUpdateLastRemovedModels)

	reloaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	persistedSettings := reloaded.GetOtherSettings()
	require.Empty(t, persistedSettings.UpstreamModelUpdateLastDetectedModels)
	require.Empty(t, persistedSettings.UpstreamModelUpdateLastRemovedModels)
	require.Equal(t, "gpt-4.1,o3", reloaded.Models)
}

func TestFetchModelsUsesSharedChannelFetchBehavior(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "first-key" {
			t.Errorf("unexpected x-api-key header: %s", r.Header.Get("x-api-key"))
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected Authorization header: %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":" claude-sonnet "},{"id":"claude-sonnet"}]}`))
	}))
	t.Cleanup(server.Close)

	body, err := common.Marshal(map[string]any{
		"base_url": server.URL,
		"type":     constant.ChannelTypeAnthropic,
		"key":      "first-key\nsecond-key",
	})
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")

	FetchModels(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"success":true,"message":"","data":["claude-sonnet"]}`, recorder.Body.String())
}

func TestFetchNewAPIModelsUsesOpenAIContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		assert.Equal(t, "Bearer new-api-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{"data":[{"id":"gpt-5"},{"id":" gpt-5-mini "}]}`))
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)

	baseURL := server.URL
	channel := &model.Channel{
		Type:    constant.ChannelTypeNewAPI,
		Key:     "new-api-key",
		BaseURL: &baseURL,
	}

	models, err := fetchChannelUpstreamModelIDs(channel)

	require.NoError(t, err)
	require.Equal(t, []string{"gpt-5", "gpt-5-mini"}, models)
}

func TestNormalizeModelNames(t *testing.T) {
	result := normalizeModelNames([]string{
		" gpt-4o ",
		"",
		"gpt-4o",
		"gpt-4.1",
		"   ",
	})

	require.Equal(t, []string{"gpt-4o", "gpt-4.1"}, result)
}

func TestMergeModelNames(t *testing.T) {
	result := mergeModelNames(
		[]string{"gpt-4o", "gpt-4.1"},
		[]string{"gpt-4.1", " gpt-4.1-mini ", "gpt-4o"},
	)

	require.Equal(t, []string{"gpt-4o", "gpt-4.1", "gpt-4.1-mini"}, result)
}

func TestSubtractModelNames(t *testing.T) {
	result := subtractModelNames(
		[]string{"gpt-4o", "gpt-4.1", "gpt-4.1-mini"},
		[]string{"gpt-4.1", "not-exists"},
	)

	require.Equal(t, []string{"gpt-4o", "gpt-4.1-mini"}, result)
}

func TestIntersectModelNames(t *testing.T) {
	result := intersectModelNames(
		[]string{"gpt-4o", "gpt-4.1", "gpt-4.1", "not-exists"},
		[]string{"gpt-4.1", "gpt-4o-mini", "gpt-4o"},
	)

	require.Equal(t, []string{"gpt-4o", "gpt-4.1"}, result)
}

func TestApplySelectedModelChanges(t *testing.T) {
	t.Run("add and remove together", func(t *testing.T) {
		result := applySelectedModelChanges(
			[]string{"gpt-4o", "gpt-4.1", "claude-3"},
			[]string{"gpt-4.1-mini"},
			[]string{"claude-3"},
		)

		require.Equal(t, []string{"gpt-4o", "gpt-4.1", "gpt-4.1-mini"}, result)
	})

	t.Run("add wins when conflict with remove", func(t *testing.T) {
		result := applySelectedModelChanges(
			[]string{"gpt-4o"},
			[]string{"gpt-4.1"},
			[]string{"gpt-4.1"},
		)

		require.Equal(t, []string{"gpt-4o", "gpt-4.1"}, result)
	})
}

func TestCollectPendingApplyUpstreamModelChanges(t *testing.T) {
	settings := dto.ChannelOtherSettings{
		UpstreamModelUpdateLastDetectedModels: []string{" gpt-4o ", "gpt-4o", "gpt-4.1"},
		UpstreamModelUpdateLastRemovedModels:  []string{" old-model ", "", "old-model"},
	}

	pendingAddModels, pendingRemoveModels := collectPendingApplyUpstreamModelChanges(settings)

	require.Equal(t, []string{"gpt-4o", "gpt-4.1"}, pendingAddModels)
	require.Equal(t, []string{"old-model"}, pendingRemoveModels)
}

func TestNormalizeChannelModelMapping(t *testing.T) {
	modelMapping := `{
		" alias-model ": " upstream-model ",
		"": "invalid",
		"invalid-target": ""
	}`
	channel := &model.Channel{
		ModelMapping: &modelMapping,
	}

	result := normalizeChannelModelMapping(channel)
	require.Equal(t, map[string]string{
		"alias-model": "upstream-model",
	}, result)
}

func TestCollectPendingUpstreamModelChangesFromModels_WithModelMapping(t *testing.T) {
	pendingAddModels, pendingRemoveModels := collectPendingUpstreamModelChangesFromModels(
		[]string{"alias-model", "gpt-4o", "stale-model"},
		[]string{"gpt-4o", "gpt-4.1", "mapped-target"},
		[]string{"gpt-4.1"},
		map[string]string{
			"alias-model": "mapped-target",
		},
	)

	require.Equal(t, []string{}, pendingAddModels)
	require.Equal(t, []string{"stale-model"}, pendingRemoveModels)
}

func TestCollectPendingUpstreamModelChangesFromModels_WithIgnoredRegexPatterns(t *testing.T) {
	pendingAddModels, pendingRemoveModels := collectPendingUpstreamModelChangesFromModels(
		[]string{"gpt-4o"},
		[]string{"gpt-4o", "claude-3-5-sonnet", "sora-video", "gpt-4.1", "gemini-next"},
		[]string{"regex: ^sora-.*$", "gpt-4.1", "re:^gemini-", "re:("},
		nil,
	)

	require.Equal(t, []string{"claude-3-5-sonnet"}, pendingAddModels)
	require.Equal(t, []string{}, pendingRemoveModels)
}

func TestBuildUpstreamModelUpdateTaskNotificationContent_OmitOverflowDetails(t *testing.T) {
	channelSummaries := make([]upstreamModelUpdateChannelSummary, 0, 12)
	for i := range 12 {
		channelSummaries = append(channelSummaries, upstreamModelUpdateChannelSummary{
			ChannelName: "channel-" + string(rune('A'+i)),
			AddCount:    i + 1,
			RemoveCount: i,
		})
	}

	require.NoError(t, i18n.Init())
	content := buildUpstreamModelUpdateTaskNotificationContent(
		i18n.LangEn,
		24,
		12,
		56,
		21,
		9,
		[]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12},
		channelSummaries,
		[]string{
			"gpt-4.1", "gpt-4.1-mini", "o3", "o4-mini", "gemini-2.5-pro", "claude-3.7-sonnet",
			"qwen-max", "deepseek-r1", "llama-3.3-70b", "mistral-large", "command-r-plus", "doubao-pro-32k",
			"hunyuan-large",
		},
		[]string{
			"gpt-3.5-turbo", "claude-2.1", "gemini-1.5-pro", "mixtral-8x7b", "qwen-plus", "glm-4",
			"yi-large", "moonshot-v1", "doubao-lite",
		},
	)

	require.Contains(t, content, i18n.Translate(i18n.LangEn, i18n.MsgChannelUpstreamUpdateMoreChannels, map[string]any{"Count": 4}))
	require.Contains(t, content, i18n.Translate(i18n.LangEn, i18n.MsgChannelUpstreamUpdateMoreOmitted, map[string]any{"Count": 1}))
	require.Contains(t, content, i18n.Translate(i18n.LangEn, i18n.MsgChannelUpstreamUpdateFailedChannels, map[string]any{
		"Shown": 10,
		"Total": 12,
		"Ids":   "1, 2, 3, 4, 5, 6, 7, 8, 9, 10",
	}))
	require.Contains(t, content, i18n.Translate(i18n.LangEn, i18n.MsgChannelUpstreamUpdateMoreOmitted, map[string]any{"Count": 2}))
}

func TestShouldSendUpstreamModelUpdateNotification(t *testing.T) {
	channelUpstreamModelUpdateNotifyState.Lock()
	channelUpstreamModelUpdateNotifyState.lastNotifiedAt = 0
	channelUpstreamModelUpdateNotifyState.lastChangedChannels = 0
	channelUpstreamModelUpdateNotifyState.lastFailedChannels = 0
	channelUpstreamModelUpdateNotifyState.Unlock()

	baseTime := int64(2000000)

	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime, 6, 0))
	require.False(t, shouldSendUpstreamModelUpdateNotification(baseTime+3600, 6, 0))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+3600, 7, 0))
	require.False(t, shouldSendUpstreamModelUpdateNotification(baseTime+7200, 7, 0))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+8000, 0, 3))
	require.False(t, shouldSendUpstreamModelUpdateNotification(baseTime+9000, 0, 3))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+10000, 0, 4))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+90000, 7, 0))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+90001, 0, 0))
}

func TestDetectAllChannelUpstreamModelUpdatesRejectsExistingActiveTask(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))

	existing, err := model.CreateSystemTask(model.SystemTaskTypeModelUpdate, nil, nil)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/upstream-models/detect-all", nil)

	DetectAllChannelUpstreamModelUpdates(ctx)

	require.Equal(t, http.StatusConflict, recorder.Code)
	require.Contains(t, recorder.Body.String(), existing.TaskID)
	require.Contains(t, recorder.Body.String(), "A model update task is already running or queued")
}

func TestManagedMappingTagPermissions(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.CasbinRule{}, &model.AuthzRole{}, &model.AuthFlow{}, &model.Log{}))
	require.NoError(t, authz.Init(db))
	require.NoError(t, authz.SetUserPermissions(42, authz.PermissionsMap{authz.ResourceChannel: {authz.ActionWrite: true}}))
	require.True(t, authz.Can(42, common.RoleAdminUser, authz.ChannelWrite))
	require.False(t, authz.Can(42, common.RoleAdminUser, authz.ChannelSensitiveWrite))
	first := model.Channel{Name: "first", Key: "fixture", Tag: new("shared"), Models: "manual"}
	require.NoError(t, first.Insert())
	owned := model.Channel{
		Name: "managed", Key: "fixture", Tag: new("shared"), Models: "A/raw,extra",
		ModelMapping:        new(`{"A/raw":"raw"}`),
		ModelMappingManaged: new(`{"A/raw":{"source":"rule","target":"raw"}}`),
	}
	require.NoError(t, owned.Insert())
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"tag":"shared","model_mapping":"{\"A/raw\":\"other\"}"}`, false},
		{`{"tag":"shared","models":"extra"}`, false},
		{`{"tag":"shared","priority":11}`, true},
	} {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", 42)
		ctx.Set("role", common.RoleAdminUser)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/tag", strings.NewReader(tc.body))
		EditTagChannels(ctx)
		var reply channelAPIResponse
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &reply))
		assert.Equal(t, tc.want, reply.Success, rec.Body.String())
		if !tc.want {
			assert.Contains(t, rec.Body.String(), "Unauthorized, insufficient privileges")
		}
	}
	for _, before := range []*model.Channel{&first, &owned} {
		saved, err := model.GetChannelById(before.Id, true)
		require.NoError(t, err)
		assert.Equal(t, before.Models, saved.Models)
		assert.Equal(t, before.ModelMapping, saved.ModelMapping)
		assert.Equal(t, before.ModelMappingManaged, saved.ModelMappingManaged)
		assert.Equal(t, int64(11), saved.GetPriority())
	}
	result, raw := callChannelAPI(t, EditTagChannels, http.MethodPut, "/api/channel/tag", `{"tag":"shared","models":"extra"}`)
	require.True(t, result.Success, raw)
	after, err := model.GetChannelById(owned.Id, true)
	require.NoError(t, err)
	assert.Nil(t, after.ModelMappingManaged)
	assert.Equal(t, []string{"raw"}, after.GetOtherSettings().UpstreamModelUpdateIgnoredModels)
}

func TestManagedMappingBulkRetainsPendingRemovals(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.Log{}))
	service.InitHttpClient()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"id":"new"}]}`))
	}))
	defer server.Close()
	ch := model.Channel{
		Type: constant.ChannelTypeOpenAI, Name: "managed", Key: "fixture", BaseURL: &server.URL,
		Status: common.ChannelStatusEnabled, Group: "default", Models: "A/raw",
		ModelMapping:        new(`{"A/raw":"raw"}`),
		ModelMappingManaged: new(`{"A/raw":{"source":"rule","target":"raw"}}`),
	}
	settings := dto.ChannelOtherSettings{
		UpstreamModelUpdateCheckEnabled: true,
		UpstreamModelMappingRule:        &dto.UpstreamModelMappingRule{Enabled: true, Type: "add-prefix", Value: "A/"},
	}
	ch.SetOtherSettings(settings)
	require.NoError(t, ch.Insert())
	_, _, err := checkAndPersistChannelUpstreamModelUpdates(&ch, &settings, true, false)
	require.NoError(t, err)
	require.Equal(t, []string{"A/raw"}, settings.UpstreamModelUpdateLastRemovedModels)
	preview, body := callChannelAPI(t, GetPendingChannelUpstreamModelUpdates, http.MethodGet, "/", "", idParam(ch.Id))
	require.True(t, preview.Success, body)
	assert.Equal(t, int32(1), calls.Load())
	assert.NotContains(t, body, "fixture")
	assert.NotContains(t, body, "settings")
	var pending detectChannelUpstreamModelUpdatesResult
	require.NoError(t, common.Unmarshal(preview.Data, &pending))
	assert.Equal(t, map[string]string{"new": "A/new"}, pending.Aliases)
	assert.Equal(t, map[string]string{"A/raw": "raw"}, pending.ManagedTargets)
	assert.Equal(t, ch.ModelMappingManaged, pending.Managed)
	result, raw := callChannelAPI(t, ApplyAllChannelUpstreamModelUpdates, http.MethodPost, "/", "{}")
	require.True(t, result.Success, raw)
	after, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"A/raw", "A/new"}, after.GetModels())
	assert.Equal(t, map[string]string{"A/raw": "raw"}, after.GetOtherSettings().UpstreamModelMappingPending)
	assert.Equal(t, []string{"A/raw"}, after.GetOtherSettings().UpstreamModelUpdateLastRemovedModels)
	_, removed, _, _, _, err := applyChannelUpstreamModelUpdates(after, nil, nil, []string{"A/raw"})
	require.NoError(t, err)
	assert.Equal(t, []string{"A/raw"}, removed)
	var names []string
	require.NoError(t, db.Model(&model.Ability{}).Where("channel_id=?", ch.Id).Pluck("model", &names).Error)
	assert.Equal(t, []string{"A/new"}, names)
}

func TestManagedMappingDatabaseMatrix(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			dsn := os.Getenv(dialect.env)
			if dialect.env != "" && dsn == "" {
				t.Skipf("%s not configured", dialect.env)
			}
			db := modelManagementDB(t, dialect.kind, dsn)
			require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
			ch := model.Channel{Name: "case", Key: "fixture", Status: common.ChannelStatusEnabled, Group: "default", Models: "minimax"}
			require.NoError(t, ch.Insert())
			before, err := model.GetChannelById(ch.Id, true)
			require.NoError(t, err)
			s, err := before.ReadModelState()
			require.NoError(t, err)
			rule := &dto.UpstreamModelMappingRule{Type: "replace", Find: "minimax", ReplaceWith: "MiniMax", Enabled: true, KeepOriginal: true}
			p, err := applyChannelRule(s, dto.ChannelOtherSettings{UpstreamModelMappingRule: rule}, []string{"minimax"}, nil, false)
			require.NoError(t, err)
			// The MySQL fixture uses utf8mb4_unicode_ci for the abilities primary key.
			if dialect.kind == "mysql" {
				assert.Equal(t, []string{"minimax"}, p.Conflicts)
				assert.Empty(t, p.Add)
				assert.Equal(t, []string{"minimax"}, s.Models)
			} else {
				assert.Empty(t, p.Conflicts)
				assert.ElementsMatch(t, []string{"minimax", "MiniMax"}, s.Models)
			}
			// Even an edit that skipped the preview must not silently lose a route.
			after := *before
			after.Models = "minimax,MiniMax"
			after.ModelMapping = new(`{"MiniMax":"minimax"}`)
			after.ModelMappingManaged = new(`{"MiniMax":{"source":"rule","target":"minimax"}}`)
			err = model.CommitChannelModelSync(before, &after, true)
			if dialect.kind == "mysql" {
				require.ErrorContains(t, err, "Model mapping conflict")
			} else {
				require.NoError(t, err)
			}
			saved, err := model.GetChannelById(ch.Id, true)
			require.NoError(t, err)
			assert.ElementsMatch(t, s.Models, saved.GetModels())
			var names []string
			require.NoError(t, db.Model(&model.Ability{}).Where("channel_id=?", ch.Id).Pluck("model", &names).Error)
			assert.ElementsMatch(t, saved.GetModels(), names)
			rule.KeepOriginal = false
			s, err = before.ReadModelState()
			require.NoError(t, err)
			p, err = applyChannelRule(s, dto.ChannelOtherSettings{UpstreamModelMappingRule: rule}, []string{"minimax"}, nil, false)
			require.NoError(t, err)
			assert.Empty(t, p.Conflicts)
			assert.Equal(t, []string{"MiniMax"}, s.Models)
		})
	}
}

type catalogTransport func(*http.Request) (*http.Response, error)

func (f catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestManagedMappingCodexRefresh(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	service.InitHttpClient()
	client := service.GetHttpClient()
	original := client.Transport
	t.Cleanup(func() { client.Transport = original })
	for _, concurrent := range []string{"none", "before refresh", "during refresh", "after refresh"} {
		t.Run(concurrent, func(t *testing.T) {
			ch := model.Channel{
				Name: "codex", Type: constant.ChannelTypeCodex, BaseURL: new("https://catalog.example"),
				Key:    `{"account_id":"local","access_token":"old","refresh_token":"initial"}`,
				Models: "kept", Status: common.ChannelStatusEnabled, Group: "default",
			}
			s := dto.ChannelOtherSettings{
				UpstreamModelUpdateCheckEnabled:    true,
				UpstreamModelUpdateAutoSyncEnabled: true,
				UpstreamModelMappingRule:           &dto.UpstreamModelMappingRule{Type: "add-prefix", Value: "A/", Enabled: true},
			}
			ch.SetOtherSettings(s)
			require.NoError(t, ch.Insert())
			const other = `{"account_id":"other","access_token":"updated","refresh_token":"replacement"}`
			if concurrent == "before refresh" {
				require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("key", other).Error)
			}
			client.Transport = catalogTransport(func(r *http.Request) (*http.Response, error) {
				w := httptest.NewRecorder()
				switch r.URL.Host {
				case "api.github.com":
					w.WriteString(`{"name":"1.0.0"}`)
				case "auth.openai.com":
					require.NotEqual(t, "before refresh", concurrent)
					if concurrent == "during refresh" {
						require.NoError(t, db.Model(&model.Channel{}).Where("id=?", ch.Id).Update("key", other).Error)
					}
					w.WriteString(`{"access_token":"renewed","refresh_token":"next","expires_in":3600}`)
				case "catalog.example":
					if r.Header.Get("Authorization") == "Bearer old" {
						w.WriteHeader(http.StatusUnauthorized)
						break
					}
					require.Equal(t, "Bearer renewed", r.Header.Get("Authorization"))
					if concurrent == "after refresh" {
						require.NoError(t, db.Model(&model.Channel{}).Where("id=?", ch.Id).Update("key", other).Error)
					}
					w.WriteString(`{"models":[{"slug":"fresh"}]}`)
				default:
					return nil, errors.New("unexpected HTTP request")
				}
				return w.Result(), nil
			})
			_, _, syncErr := checkAndPersistChannelUpstreamModelUpdates(&ch, &s, true, true)
			saved, err := model.GetChannelById(ch.Id, true)
			require.NoError(t, err)
			if concurrent != "none" {
				require.Error(t, syncErr)
				assert.Equal(t, other, saved.Key)
				assert.Equal(t, "kept", saved.Models)
				return
			}
			require.NoError(t, syncErr)
			assert.Contains(t, saved.Key, `"access_token":"renewed"`)
			assert.JSONEq(t, `{"A/fresh":"fresh"}`, saved.GetModelMapping())
			assert.Contains(t, saved.GetModels(), "A/fresh")
		})
	}
}
