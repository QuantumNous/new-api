package plugins

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var expectedKeys = []string{"alibaba", "doubao", "google", "hailuo", "jimeng", "kling", "sora", "sunoapi", "ucloud", "vertex-ai", "vidu", "xai", "yisu"}

func TestBuiltInVendorPluginsDeclareNativeRoutesAndLegacyChannelTypes(t *testing.T) {
	generation := jsplugin.DefaultRegistry.Generation()
	require.NotNil(t, generation)

	// Each declared vendor path is also served under /{key} (pinned); a route
	// whose first segment is the key or a proper prefix of it (/ali, /suno)
	// is the plugin's own address and gets no copy.
	const vertexModel = "/projects/:project/locations/:location/publishers/google/models/:model"
	routes := []struct {
		method    string
		path      string
		key       string
		routeType jsplugin.RouteType
		action    string
		renderer  string
		pinned    bool
		ownPrefix bool
	}{
		{"POST", "/v1/videos/text2video", "kling", jsplugin.RouteTypeSubmit, "text_to_video", "taskCreated", false, false},
		{"POST", "/kling/v1/videos/text2video", "kling", jsplugin.RouteTypeSubmit, "text_to_video", "taskCreated", true, false},
		{"POST", "/v1/videos/image2video", "kling", jsplugin.RouteTypeSubmit, "image_to_video", "taskCreated", false, false},
		{"GET", "/v1/videos/text2video/:task_id", "kling", jsplugin.RouteTypeQuery, "", "taskStatus", false, false},
		{"GET", "/kling/v1/videos/image2video/:task_id", "kling", jsplugin.RouteTypeQuery, "", "taskStatus", true, false},
		{"POST", "/api/common/v3/submit_task_v2", "jimeng", jsplugin.RouteTypeSubmit, "", "taskSubmitted", false, false},
		{"POST", "/api/common/v3/get_result_v2", "jimeng", jsplugin.RouteTypeDynamic, "", "taskResult", false, false},
		{"POST", "/jimeng/api/common/v3/submit_task_v2", "jimeng", jsplugin.RouteTypeSubmit, "", "taskSubmitted", true, false},
		{"POST", "/suno/submit/:action", "sunoapi", jsplugin.RouteTypeSubmit, "", "renderSubmit", false, true},
		{"POST", "/suno/fetch", "sunoapi", jsplugin.RouteTypeDynamic, "", "renderTasks", false, true},
		{"GET", "/suno/fetch/:task_id", "sunoapi", jsplugin.RouteTypeQuery, "", "renderTask", false, true},
		{"POST", "/api/v3/contents/generations/tasks", "doubao", jsplugin.RouteTypeSubmit, "", "taskCreated", false, false},
		{"GET", "/api/v3/contents/generations/tasks/:task_id", "doubao", jsplugin.RouteTypeQuery, "", "taskStatus", false, false},
		{"POST", "/api/v3/images/generations", "doubao", jsplugin.RouteTypeSubmit, "", "imageCreated", false, false},
		{"GET", "/doubao/api/v3/contents/generations/tasks/:task_id", "doubao", jsplugin.RouteTypeQuery, "", "taskStatus", true, false},
		{"POST", "/api/v1/services/aigc/video-generation/video-synthesis", "alibaba", jsplugin.RouteTypeSubmit, "", "taskCreated", false, false},
		{"POST", "/alibaba/api/v1/services/aigc/video-generation/video-synthesis", "alibaba", jsplugin.RouteTypeSubmit, "", "taskCreated", true, false},
		{"POST", "/ali/api/v1/services/aigc/video-generation/video-synthesis", "alibaba", jsplugin.RouteTypeSubmit, "", "taskCreated", false, true},
		{"GET", "/api/v1/tasks/:task_id", "alibaba", jsplugin.RouteTypeQuery, "", "taskStatus", false, false},
		{"GET", "/ali/api/v1/tasks/:task_id", "alibaba", jsplugin.RouteTypeQuery, "", "taskStatus", false, true},
		{"POST", "/v1/videos/generations", "xai", jsplugin.RouteTypeSubmit, "", "videoCreated", false, false},
		{"POST", "/v1/videos/edits", "xai", jsplugin.RouteTypeSubmit, "", "videoCreated", false, false},
		{"POST", "/v1/videos/extensions", "xai", jsplugin.RouteTypeSubmit, "", "videoCreated", false, false},
		{"GET", "/v1/videos/:request_id", "xai", jsplugin.RouteTypeQuery, "", "videoStatus", false, false},
		{"GET", "/xai/v1/videos/:request_id", "xai", jsplugin.RouteTypeQuery, "", "videoStatus", true, false},
		{"POST", "/v1/video_generation", "hailuo", jsplugin.RouteTypeSubmit, "", "taskCreated", false, false},
		{"GET", "/v1/query/video_generation", "hailuo", jsplugin.RouteTypeQuery, "", "taskStatus", false, false},
		{"GET", "/hailuo/v1/query/video_generation", "hailuo", jsplugin.RouteTypeQuery, "", "taskStatus", true, false},
		{"GET", "/hailuo/v1/query/video_generation/:task_id", "hailuo", jsplugin.RouteTypeQuery, "", "taskStatus", false, true},
		{"GET", "/v1/files/retrieve", "hailuo", jsplugin.RouteTypeQuery, "", "fileRetrieve", false, false},
		{"GET", "/hailuo/v1/files/retrieve", "hailuo", jsplugin.RouteTypeQuery, "", "fileRetrieve", true, false},
		{"POST", "/v2/video_generation", "hailuo", jsplugin.RouteTypeSubmit, "", "taskCreated", false, false},
		{"GET", "/v2/query/video_generation/:task_id", "hailuo", jsplugin.RouteTypeQuery, "", "h3TaskStatus", false, false},
		{"POST", "/ent/v2/text2video", "vidu", jsplugin.RouteTypeSubmit, "", "taskCreated", false, false},
		{"POST", "/ent/v2/img2video", "vidu", jsplugin.RouteTypeSubmit, "", "taskCreated", false, false},
		{"POST", "/ent/v2/start-end2video", "vidu", jsplugin.RouteTypeSubmit, "", "taskCreated", false, false},
		{"POST", "/ent/v2/reference2video", "vidu", jsplugin.RouteTypeSubmit, "", "taskCreated", false, false},
		{"GET", "/ent/v2/tasks/:task_id/creations", "vidu", jsplugin.RouteTypeQuery, "", "taskStatus", false, false},
		{"POST", "/vidu/ent/v2/text2video", "vidu", jsplugin.RouteTypeSubmit, "", "taskCreated", true, false},
		{"POST", "/v1beta/models/:model", "google", jsplugin.RouteTypeSubmit, "", "operation", false, false},
		{"GET", "/v1beta/models/:model/operations/:task_id", "google", jsplugin.RouteTypeQuery, "", "operation", false, false},
		{"POST", "/google/v1beta/models/:model", "google", jsplugin.RouteTypeSubmit, "", "operation", true, false},
		{"POST", "/v1" + vertexModel, "vertex-ai", jsplugin.RouteTypeDynamic, "", "operation", false, false},
		{"POST", "/v1beta1" + vertexModel, "vertex-ai", jsplugin.RouteTypeDynamic, "", "operation", false, false},
		{"POST", "/vertex-ai/v1beta1" + vertexModel, "vertex-ai", jsplugin.RouteTypeDynamic, "", "operation", true, false},
	}
	for _, expected := range routes {
		t.Run(expected.method+" "+expected.path, func(t *testing.T) {
			binding, found := generation.LookupDeclaredRoute(expected.method, expected.path)
			require.True(t, found)
			require.Equal(t, expected.key, binding.Plugin.Meta.Key)
			require.Equal(t, expected.routeType, binding.Route.Type)
			require.Equal(t, expected.action, binding.Route.Action)
			require.Equal(t, expected.renderer, binding.Route.Render)
			assert.Equal(t, expected.pinned, binding.Pinned)
			assert.Equal(t, expected.ownPrefix, binding.OwnPrefix)
		})
	}
	for _, missing := range []struct{ method, path string }{
		{"POST", "/jimeng/"},
		{"POST", "/sunoapi/suno/fetch"},
		{"POST", "/alibaba/ali/api/v1/services/aigc/video-generation/video-synthesis"},
		{"GET", "/v1/query/video_generation/:task_id"},
	} {
		_, found := generation.LookupDeclaredRoute(missing.method, missing.path)
		assert.False(t, found, missing.method+" "+missing.path)
	}
	// MiniMax's v1 query and file retrieval take their ids from the query
	// string.
	for path, param := range map[string]string{"/v1/query/video_generation": "task_id", "/v1/files/retrieve": "file_id"} {
		binding, found := generation.LookupDeclaredRoute("GET", path)
		require.True(t, found, path)
		assert.True(t, binding.Route.TaskIDInQuery(), path)
		assert.Equal(t, param, binding.Route.TaskIDParam, path)
	}

	// The legacy Wan edit route serves both the wan2.5 image-list body and the
	// wanx2.1-imageedit function API, under the /ali prefix and at the
	// DashScope path.
	for _, path := range []string{"/ali/api/v1/services/aigc/image2image/image-synthesis", "/api/v1/services/aigc/image2image/image-synthesis"} {
		imageEdit, found := generation.LookupDeclaredRoute("POST", path)
		require.True(t, found, path)
		assert.Equal(t, "alibaba", imageEdit.Plugin.Meta.Key)
		assert.ElementsMatch(t, []string{"wan2.5-i2i-preview", "wanx2.1-imageedit"}, imageEdit.Route.Models)
	}

	channelTypes := []struct {
		value int
		key   string
	}{
		{1, "sora"},
		{36, "sunoapi"},
		{45, "doubao"},
		{50, "kling"},
		{51, "jimeng"},
		{54, "doubao"},
		{55, "sora"},
		{48, "xai"},
		{64, "yisu"},
	}
	for _, channelType := range channelTypes {
		plugin, found := generation.GetByChannelType(channelType.value)
		require.True(t, found)
		require.Equal(t, channelType.key, plugin.Meta.Key)
	}
}

func TestBuiltInTaskPluginResponsesAndUsageContracts(t *testing.T) {
	generation := jsplugin.DefaultRegistry.Generation()
	require.NotNil(t, generation)

	entries, err := fs.ReadDir(taskPlugins, "tasks")
	require.NoError(t, err)
	actualKeys := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			actualKeys = append(actualKeys, entry.Name())
		}
	}
	assert.Equal(t, expectedKeys, actualKeys)

	for _, key := range expectedKeys {
		t.Run(key, func(t *testing.T) {
			_, found := generation.Get(key)
			require.True(t, found, "factory plugin was excluded from the active generation")

			source, sourceErr := Source(key)
			require.NoError(t, sourceErr)
			registry := jsplugin.NewRegistry()
			plugin, registerErr := registry.RegisterFactory(source, jsplugin.Options{Key: key})
			require.NoError(t, registerErr)

			var responsesClaim jsplugin.ProtocolClaim
			foundResponses := false
			for _, claim := range plugin.Meta.Protocols {
				if claim.Name == "openai_responses" {
					responsesClaim = claim
					foundResponses = true
					break
				}
			}
			require.True(t, foundResponses, "openai_responses claim must be present")
			assert.Equal(t, []string{"stream", "sync", "background"}, responsesClaim.Supports)
			for _, model := range plugin.Meta.Models {
				binding, claimed := registry.Generation().LookupEndpoint("POST", "/v1/responses", model)
				require.True(t, claimed, model)
				assert.Same(t, plugin, binding.Plugin)
			}
			for _, hook := range []string{"decodeRequest", "renderEvents", "renderFinal"} {
				callable, callableErr := plugin.Engine.HasCallablePath(t.Context(), "protocols", "openai_responses", hook)
				require.NoError(t, callableErr)
				assert.True(t, callable, hook)
			}
			for _, hook := range []string{"extractUsage", "extractUsageOnComplete"} {
				assert.True(t, plugin.Engine.HasExport(hook), hook)
			}
			require.NotEmpty(t, plugin.Meta.UsageSchema)
			for usageKey, schema := range plugin.Meta.UsageSchema {
				assert.NotEmpty(t, schema.Description, usageKey)
			}
		})
	}
}

func TestBuiltInResponsesDecodersEchoChannelMappedAlias(t *testing.T) {
	bodyOverrides := map[string]map[string]any{}
	for _, key := range expectedKeys {
		t.Run(key, func(t *testing.T) {
			source, sourceErr := Source(key)
			require.NoError(t, sourceErr)
			registry := jsplugin.NewRegistry()
			plugin, registerErr := registry.RegisterFactory(source, jsplugin.Options{Key: key})
			require.NoError(t, registerErr)
			require.NotEmpty(t, plugin.Meta.Models)

			alias := "alias-under-test"
			upstreamModel := plugin.Meta.Models[0]
			body := map[string]any{"model": alias, "input": "a cat walking on the beach"}
			if override, ok := bodyOverrides[key]; ok {
				body = override
			}
			value, callErr := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_responses", "decodeRequest"}, map[string]any{
				"model": alias, "upstreamModel": upstreamModel, "stream": false,
				"body": map[string]any{"kind": "json", "value": body},
			})
			require.NoError(t, callErr)
			encoded, marshalErr := common.Marshal(value)
			require.NoError(t, marshalErr)
			var decoded map[string]any
			require.NoError(t, common.Unmarshal(encoded, &decoded))
			assert.Equal(t, "submit", decoded["kind"])
			assert.Equal(t, alias, decoded["model"])
		})
	}
}

func TestBuiltInPluginsAddressNewAPIUpstreamOnNativeRoutes(t *testing.T) {
	generation := jsplugin.DefaultRegistry.Generation()
	require.NotNil(t, generation)

	const base = "https://upstream.example"
	cases := []struct {
		key                string
		driver             map[string]any
		vendorKey          string
		vendorAuthPrefix   string
		vendorSubmit       string
		gatewaySubmit      string
		vendorQuery        string
		gatewayQuery       string
		content            string
		legacyKeyHeuristic bool
	}{
		{
			key:              "doubao",
			driver:           map[string]any{"action": "text_to_video", "model": "doubao-seedance-1-0-pro-250528", "upstreamModel": "doubao-seedance-1-0-pro-250528", "requestBody": map[string]any{"model": "doubao-seedance-1-0-pro-250528", "prompt": "a cat"}},
			vendorKey:        "vendor-key",
			vendorAuthPrefix: "Bearer vendor-key",
			vendorSubmit:     "/api/v3/contents/generations/tasks",
			gatewaySubmit:    "/doubao/api/v3/contents/generations/tasks",
			vendorQuery:      "/api/v3/contents/generations/tasks/tid",
			gatewayQuery:     "/doubao/api/v3/contents/generations/tasks/tid",
		},
		{
			key:              "alibaba",
			driver:           map[string]any{"action": "text_to_video", "model": "wan2.2-t2v-plus", "upstreamModel": "wan2.2-t2v-plus", "requestBody": map[string]any{"model": "wan2.2-t2v-plus", "prompt": "a cat"}},
			vendorKey:        "vendor-key",
			vendorAuthPrefix: "Bearer vendor-key",
			vendorSubmit:     "/api/v1/services/aigc/video-generation/video-synthesis",
			gatewaySubmit:    "/ali/api/v1/services/aigc/video-generation/video-synthesis",
			vendorQuery:      "/api/v1/tasks/tid",
			gatewayQuery:     "/ali/api/v1/tasks/tid",
		},
		{
			key:                "kling",
			driver:             map[string]any{"action": "text_to_video", "model": "kling-v1", "upstreamModel": "kling-v1", "requestBody": map[string]any{"prompt": "a cat"}},
			vendorKey:          "ak|sk",
			vendorAuthPrefix:   "Bearer ey",
			vendorSubmit:       "/v1/videos/text2video",
			gatewaySubmit:      "/kling/v1/videos/text2video",
			vendorQuery:        "/v1/videos/text2video/tid",
			gatewayQuery:       "/kling/v1/videos/text2video/tid",
			legacyKeyHeuristic: true,
		},
		{
			key:                "jimeng",
			driver:             map[string]any{"action": "text_to_video", "model": "jimeng_vgfm_t2v_l20", "upstreamModel": "jimeng_vgfm_t2v_l20", "requestBody": map[string]any{"prompt": "a cat"}},
			vendorKey:          "ak|sk",
			vendorAuthPrefix:   "HMAC-SHA256",
			vendorSubmit:       "/?Action=CVSync2AsyncSubmitTask&Version=2022-08-31",
			gatewaySubmit:      "/jimeng/api/common/v3/submit_task_v2",
			vendorQuery:        "/?Action=CVSync2AsyncGetResult&Version=2022-08-31",
			gatewayQuery:       "/jimeng/api/common/v3/get_result_v2",
			legacyKeyHeuristic: true,
		},
		{
			key:              "sunoapi",
			driver:           map[string]any{"action": "MUSIC", "model": "suno_music", "upstreamModel": "suno_music", "requestBody": map[string]any{"prompt": "a song"}},
			vendorKey:        "vendor-key",
			vendorAuthPrefix: "Bearer vendor-key",
			vendorSubmit:     "/suno/submit/MUSIC",
			gatewaySubmit:    "/suno/submit/MUSIC",
			vendorQuery:      "/suno/fetch",
			gatewayQuery:     "/suno/fetch",
		},
		{
			key:              "sora",
			driver:           map[string]any{"action": "text_to_video", "model": "sora-2", "upstreamModel": "sora-2", "requestBody": map[string]any{"prompt": "a cat"}},
			vendorKey:        "vendor-key",
			vendorAuthPrefix: "Bearer vendor-key",
			vendorSubmit:     "/v1/videos",
			gatewaySubmit:    "/v1/videos",
			vendorQuery:      "/v1/videos/tid",
			gatewayQuery:     "/v1/videos/tid",
			content:          "/v1/videos/tid/content",
		},
		{
			key:              "yisu",
			driver:           map[string]any{"action": "text_to_video", "model": "YiSu-1-1-Flash", "upstreamModel": "YiSu-1-1-Flash", "requestBody": map[string]any{"prompt": "a cat"}},
			vendorKey:        "vendor-key",
			vendorAuthPrefix: "Bearer vendor-key",
			vendorSubmit:     "/v1/videos",
			gatewaySubmit:    "/v1/videos",
			vendorQuery:      "/v1/videos/tid",
			gatewayQuery:     "/v1/videos/tid",
		},
		{
			key:              "xai",
			driver:           map[string]any{"action": "text_to_video", "model": "grok-imagine-video", "upstreamModel": "grok-imagine-video", "requestBody": map[string]any{"model": "grok-imagine-video", "prompt": "a cat"}},
			vendorKey:        "vendor-key",
			vendorAuthPrefix: "Bearer vendor-key",
			vendorSubmit:     "/v1/videos/generations",
			gatewaySubmit:    "/xai/v1/videos/generations",
			vendorQuery:      "/v1/videos/tid",
			gatewayQuery:     "/xai/v1/videos/tid",
		},
		{
			key:              "hailuo",
			driver:           map[string]any{"action": "text_to_video", "model": "MiniMax-Hailuo-2.3", "upstreamModel": "MiniMax-Hailuo-2.3", "requestBody": map[string]any{"model": "MiniMax-Hailuo-2.3", "prompt": "a cat"}},
			vendorKey:        "vendor-key",
			vendorAuthPrefix: "Bearer vendor-key",
			vendorSubmit:     "/v1/video_generation",
			gatewaySubmit:    "/hailuo/v1/video_generation",
			vendorQuery:      "/v1/query/video_generation?task_id=tid",
			gatewayQuery:     "/hailuo/v1/query/video_generation/tid",
		},
		{
			key:              "vidu",
			driver:           map[string]any{"action": "text_to_video", "model": "viduq2", "upstreamModel": "viduq2", "requestBody": map[string]any{"model": "viduq2", "prompt": "a cat"}},
			vendorKey:        "vendor-key",
			vendorAuthPrefix: "Token vendor-key",
			vendorSubmit:     "/ent/v2/text2video",
			gatewaySubmit:    "/vidu/ent/v2/text2video",
			vendorQuery:      "/ent/v2/tasks/tid/creations",
			gatewayQuery:     "/vidu/ent/v2/tasks/tid/creations",
		},
	}
	variants := []struct {
		name      string
		upstream  map[string]any
		gateway   bool
		legacyKey bool
	}{
		{"vendor signal", map[string]any{"kind": "vendor"}, false, false},
		{"no signal from an older host", nil, false, false},
		{"new_api signal", map[string]any{"kind": "new_api"}, true, false},
		{"legacy sk- key without a signal", nil, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			plugin, found := generation.Get(tc.key)
			require.True(t, found)
			require.True(t, plugin.Meta.SupportsUpstream(jsplugin.UpstreamKindNewAPI), "%s must declare new_api to be bindable to a New API channel", tc.key)
			call := func(hook string, args ...any) map[string]any {
				value, err := plugin.Engine.Call(t.Context(), hook, args...)
				require.NoError(t, err, hook)
				encoded, err := common.Marshal(value)
				require.NoError(t, err)
				var descriptor map[string]any
				require.NoError(t, common.Unmarshal(encoded, &descriptor))
				return descriptor
			}
			for _, variant := range variants {
				if variant.legacyKey && !tc.legacyKeyHeuristic {
					continue
				}
				t.Run(variant.name, func(t *testing.T) {
					apiKey := tc.vendorKey
					if variant.legacyKey {
						apiKey = "sk-legacy"
					} else if variant.gateway {
						apiKey = "sk-gateway"
					}
					authHeader := apiKey
					if variant.gateway && !variant.legacyKey {
						authHeader = "Bearer " + apiKey
					}
					ctx := map[string]any{"baseUrl": base, "apiKey": apiKey, "authHeader": authHeader, "publicTaskId": "task_pub", "requestHeaders": map[string]any{}, "files": []any{}}
					for key, value := range tc.driver {
						ctx[key] = value
					}
					if variant.upstream != nil {
						ctx["upstream"] = variant.upstream
					}
					wantSubmit, wantQuery := tc.vendorSubmit, tc.vendorQuery
					if variant.gateway {
						wantSubmit, wantQuery = tc.gatewaySubmit, tc.gatewayQuery
					}

					submit := call("buildSubmitRequest", ctx)
					assert.Equal(t, base+wantSubmit, submit["url"])
					headers, _ := submit["headers"].(map[string]any)
					authorization, _ := headers["Authorization"].(string)
					if variant.gateway {
						assert.Equal(t, "Bearer "+apiKey, authorization, "a gateway receives its own token as a Bearer header")
					} else {
						assert.True(t, strings.HasPrefix(authorization, tc.vendorAuthPrefix), "vendor Authorization %q", authorization)
					}

					queryCtx := map[string]any{"taskId": "tid", "publicTaskId": "task_pub", "action": tc.driver["action"], "model": tc.driver["model"], "upstreamModel": tc.driver["upstreamModel"], "baseUrl": base, "apiKey": apiKey, "authHeader": authHeader, "data": nil, "state": nil}
					if variant.upstream != nil {
						queryCtx["upstream"] = variant.upstream
					}
					var query map[string]any
					if plugin.Meta.FetchMode == "batch" {
						query = call("buildBatchQueryRequest", queryCtx, []any{queryCtx})
					} else {
						query = call("buildQueryRequest", queryCtx)
					}
					assert.Equal(t, base+wantQuery, query["url"])

					if tc.content == "" {
						return
					}
					contentCtx := map[string]any{"baseUrl": base, "apiKey": apiKey, "authHeader": authHeader, "artifactKey": "video", "upstreamTaskId": "tid", "data": map[string]any{}, "clientRequest": map[string]any{"method": "GET", "headers": map[string]any{}}}
					if variant.upstream != nil {
						contentCtx["upstream"] = variant.upstream
					}
					assert.Equal(t, base+tc.content, call("buildContentRequest", contentCtx)["url"])
				})
			}
		})
	}

	// A gateway's native route streams interleaved output as DashScope does.
	t.Run("alibaba asks for an interleaved image stream", func(t *testing.T) {
		plugin, found := generation.Get("alibaba")
		require.True(t, found)
		for _, variant := range []struct {
			name             string
			upstream         map[string]any
			wantResponseType string
			wantSSEHeader    bool
		}{
			{"vendor", map[string]any{"kind": "vendor"}, "sse", true},
			{"new_api", map[string]any{"kind": "new_api"}, "sse", true},
		} {
			t.Run(variant.name, func(t *testing.T) {
				value, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
					"baseUrl": base, "apiKey": "key", "authHeader": "key", "publicTaskId": "task_pub", "upstream": variant.upstream,
					"model": "wan2.6-image", "upstreamModel": "wan2.6-image",
					"requestBody": map[string]any{"model": "wan2.6-image", "prompt": "a cat", "metadata": map[string]any{"upstream_mode": "sync", "parameters": map[string]any{"enable_interleave": true}}},
				})
				require.NoError(t, err)
				encoded, err := common.Marshal(value)
				require.NoError(t, err)
				var descriptor struct {
					URL          string            `json:"url"`
					ResponseType string            `json:"responseType"`
					Headers      map[string]string `json:"headers"`
				}
				require.NoError(t, common.Unmarshal(encoded, &descriptor))
				assert.Equal(t, variant.wantResponseType, descriptor.ResponseType)
				_, hasSSEHeader := descriptor.Headers["X-DashScope-Sse"]
				assert.Equal(t, variant.wantSSEHeader, hasSSEHeader)
			})
		}
	})
}

// TestBuiltInYiSuPluginFollowsVideoAPIContract pins the parts of the vendor's
// /v1/videos contract the plugin owns: status mapping, request validation and
// default omission.
func TestBuiltInYiSuPluginFollowsVideoAPIContract(t *testing.T) {
	generation := jsplugin.DefaultRegistry.Generation()
	require.NotNil(t, generation)
	plugin, found := generation.Get("yisu")
	require.True(t, found)

	call := func(hook string, args ...any) map[string]any {
		value, err := plugin.Engine.Call(t.Context(), hook, args...)
		require.NoError(t, err, hook)
		encoded, err := common.Marshal(value)
		require.NoError(t, err)
		var result map[string]any
		require.NoError(t, common.Unmarshal(encoded, &result))
		return result
	}
	decode := func(model string, body map[string]any) (map[string]any, error) {
		value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"model": model,
			"body":  map[string]any{"kind": "json", "value": body},
		})
		if err != nil {
			return nil, err
		}
		encoded, err := common.Marshal(value)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, common.Unmarshal(encoded, &decoded))
		return decoded, nil
	}

	t.Run("poll statuses", func(t *testing.T) {
		statuses := []struct {
			upstream string
			want     string
		}{
			{"queued", "QUEUED"},
			{"running", "IN_PROGRESS"},
			{"uploading", "IN_PROGRESS"},
			{"succeeded", "SUCCESS"},
			{"failed", "FAILURE"},
			{"mystery", "UNKNOWN"},
		}
		for _, status := range statuses {
			parsed := call("parseTaskResult", map[string]any{}, map[string]any{"status": status.upstream})
			assert.Equal(t, status.want, parsed["status"], "upstream status %q", status.upstream)
		}
		failed := call("parseTaskResult", map[string]any{}, map[string]any{"status": "failed", "error": "2 validation errors"})
		assert.Equal(t, "2 validation errors", failed["reason"])
	})

	t.Run("request validation", func(t *testing.T) {
		decoded, err := decode("YiSu-1-1-Flash", map[string]any{
			"model": "YiSu-1-1-Flash", "prompt": "a cat", "duration": 10, "size": "16:9",
			"metadata": map[string]any{"quality": "1080p", "references": []any{map[string]any{"type": "video", "url": "https://example.com/clip.mp4"}}},
		})
		require.NoError(t, err)
		assert.Equal(t, "image_to_video", decoded["action"])
		body, _ := decoded["requestBody"].(map[string]any)
		assert.Equal(t, float64(10), body["duration"])
		assert.Equal(t, "16:9", body["size"])

		defaults, err := decode("YiSu-1-1-Flash", map[string]any{"model": "YiSu-1-1-Flash", "prompt": "a cat"})
		require.NoError(t, err)
		assert.Equal(t, "text_to_video", defaults["action"])
		defaultBody, _ := defaults["requestBody"].(map[string]any)
		assert.NotContains(t, defaultBody, "duration")
		assert.NotContains(t, defaultBody, "size")
		assert.NotContains(t, defaultBody, "metadata")

		// Both ends of the allowed duration range are accepted.
		for _, duration := range []int{4, 15} {
			boundary, err := decode("YiSu-1-1-Flash", map[string]any{"model": "YiSu-1-1-Flash", "prompt": "a cat", "duration": duration})
			require.NoError(t, err, "duration %d", duration)
			boundaryBody, _ := boundary["requestBody"].(map[string]any)
			assert.Equal(t, float64(duration), boundaryBody["duration"])
		}

		invalid := []struct {
			name string
			body map[string]any
		}{
			{"duration below range", map[string]any{"model": "YiSu-1-1-Flash", "prompt": "a cat", "duration": 3}},
			{"duration above range", map[string]any{"model": "YiSu-1-1-Flash", "prompt": "a cat", "duration": 16}},
			{"fractional duration", map[string]any{"model": "YiSu-1-1-Flash", "prompt": "a cat", "duration": 5.5}},
			{"bad size", map[string]any{"model": "YiSu-1-1-Flash", "prompt": "a cat", "size": "21:9"}},
			{"bad quality", map[string]any{"model": "YiSu-1-1-Flash", "prompt": "a cat", "metadata": map[string]any{"quality": "4k"}}},
			{"non-object metadata", map[string]any{"model": "YiSu-1-1-Flash", "prompt": "a cat", "metadata": []any{}}},
			{"audio only references", map[string]any{"model": "YiSu-1-1-Flash", "prompt": "a cat", "metadata": map[string]any{"references": []any{map[string]any{"type": "audio", "url": "https://example.com/a.mp3"}}}}},
		}
		for _, tc := range invalid {
			t.Run(tc.name, func(t *testing.T) {
				_, err := decode("YiSu-1-1-Flash", tc.body)
				require.Error(t, err)
			})
		}
	})

	t.Run("declared models", func(t *testing.T) {
		for _, model := range plugin.Meta.Models {
			t.Run(model, func(t *testing.T) {
				decoded, err := decode(model, map[string]any{"model": model, "prompt": "a cat"})
				require.NoError(t, err)
				assert.Equal(t, model, decoded["model"])
				requestBody, _ := decoded["requestBody"].(map[string]any)
				assert.Equal(t, model, requestBody["model"], "upstream body must carry the requested model")
			})
		}
	})

	t.Run("render exposes the video link", func(t *testing.T) {
		value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "render"},
			map[string]any{"protocol": "openai_video", "operation": "retrieve"},
			map[string]any{"task_id": "task_test", "status": "SUCCESS", "data": map[string]any{"output_url": "https://cdn.example/v.mp4", "cost": 1}})
		require.NoError(t, err)
		encoded, err := common.Marshal(value)
		require.NoError(t, err)
		var rendered map[string]any
		require.NoError(t, common.Unmarshal(encoded, &rendered))
		assert.Equal(t, "https://cdn.example/v.mp4", rendered["video_url"])
		assert.Equal(t, "https://cdn.example/v.mp4", rendered["url"])
		assert.Equal(t, "https://cdn.example/v.mp4", rendered["output_url"])
	})
}

// TestBuiltInUCloudPluginFollowsModelVerseContract pins the parts of the
// ModelVerse /v1/tasks protocol the plugin owns: status mapping, request
// validation, default omission, usage facts and the video link projection.
func TestBuiltInUCloudPluginFollowsModelVerseContract(t *testing.T) {
	generation := jsplugin.DefaultRegistry.Generation()
	require.NotNil(t, generation)
	plugin, found := generation.Get("ucloud")
	require.True(t, found)

	call := func(hook string, args ...any) map[string]any {
		value, err := plugin.Engine.Call(t.Context(), hook, args...)
		require.NoError(t, err, hook)
		encoded, err := common.Marshal(value)
		require.NoError(t, err)
		var result map[string]any
		require.NoError(t, common.Unmarshal(encoded, &result))
		return result
	}
	decode := func(model string, body map[string]any) (map[string]any, error) {
		value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"model": model,
			"body":  map[string]any{"kind": "json", "value": body},
		})
		if err != nil {
			return nil, err
		}
		encoded, err := common.Marshal(value)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, common.Unmarshal(encoded, &decoded))
		return decoded, nil
	}

	t.Run("poll statuses", func(t *testing.T) {
		statuses := []struct {
			upstream map[string]any
			want     string
		}{
			{map[string]any{"output": map[string]any{"task_status": "Pending"}}, "QUEUED"},
			{map[string]any{"output": map[string]any{"task_status": "Running"}}, "IN_PROGRESS"},
			{map[string]any{"output": map[string]any{"task_status": "Expired"}}, "FAILURE"},
			{map[string]any{"output": map[string]any{"task_status": "mystery"}}, "UNKNOWN"},
		}
		for _, status := range statuses {
			parsed := call("parseTaskResult", map[string]any{}, status.upstream)
			assert.Equal(t, status.want, parsed["status"], "upstream status %v", status.upstream)
		}
		success := call("parseTaskResult", map[string]any{}, map[string]any{
			"output": map[string]any{"task_status": "Success", "urls": []any{"https://cdn.example/v.mp4", ""}},
			"usage":  map[string]any{"completion_tokens": 108900, "total_tokens": 108900, "duration": 5},
		})
		assert.Equal(t, "SUCCESS", success["status"])
		assert.Equal(t, "https://cdn.example/v.mp4", success["url"])
		assert.Equal(t, float64(108900), success["completionTokens"])
		assert.Equal(t, float64(108900), success["totalTokens"])

		failed := call("parseTaskResult", map[string]any{}, map[string]any{
			"output": map[string]any{"task_status": "Failure", "error_message": "InvalidParameter.TaskTypeConstraint"},
		})
		assert.Equal(t, "FAILURE", failed["status"])
		assert.Equal(t, "InvalidParameter.TaskTypeConstraint", failed["reason"])
	})

	t.Run("request validation", func(t *testing.T) {
		decoded, err := decode("doubao-seedance-2-5-260628", map[string]any{
			"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "duration": 10, "size": "1280x720",
			"metadata": map[string]any{"resolution": "1080p", "generate_audio": true, "seed": 42, "watermark": false},
		})
		require.NoError(t, err)
		assert.Equal(t, "text_to_video", decoded["action"])
		body, _ := decoded["requestBody"].(map[string]any)
		parameters, _ := body["parameters"].(map[string]any)
		assert.Equal(t, float64(10), parameters["duration"])
		assert.Equal(t, "16:9", parameters["ratio"])
		assert.Equal(t, "1080p", parameters["resolution"])
		assert.Equal(t, true, parameters["generate_audio"])
		assert.Equal(t, float64(42), parameters["seed"])
		assert.Equal(t, false, parameters["watermark"])

		defaults, err := decode("doubao-seedance-2-5-260628", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat"})
		require.NoError(t, err)
		assert.Equal(t, "text_to_video", defaults["action"])
		defaultBody, _ := defaults["requestBody"].(map[string]any)
		assert.NotContains(t, defaultBody, "parameters")

		// Two images carry first_frame and last_frame roles; references make
		// the task image_to_video.
		referenced, err := decode("doubao-seedance-2-5-260628", map[string]any{
			"model": "doubao-seedance-2-5-260628", "prompt": "a cat",
			"images": []any{"https://example.com/a.png", "https://example.com/b.png"},
		})
		require.NoError(t, err)
		assert.Equal(t, "image_to_video", referenced["action"])
		referencedBody, _ := referenced["requestBody"].(map[string]any)
		input, _ := referencedBody["input"].(map[string]any)
		content, _ := input["content"].([]any)
		require.Len(t, content, 3)
		first, _ := content[1].(map[string]any)
		last, _ := content[2].(map[string]any)
		assert.Equal(t, "first_frame", first["role"])
		assert.Equal(t, "last_frame", last["role"])

		// A Responses-style input array maps onto the video request fields.
		responsesStyle, err := decode("doubao-seedance-2-5-260628", map[string]any{
			"model": "doubao-seedance-2-5-260628",
			"input": []any{
				map[string]any{"type": "input_text", "text": "make it move"},
				map[string]any{"type": "input_image", "image_url": map[string]any{"url": "https://example.com/frame.png"}},
			},
			"duration": 8,
		})
		require.NoError(t, err)
		assert.Equal(t, "image_to_video", responsesStyle["action"])
		responsesBody, _ := responsesStyle["requestBody"].(map[string]any)
		responsesInput, _ := responsesBody["input"].(map[string]any)
		responsesContent, _ := responsesInput["content"].([]any)
		require.Len(t, responsesContent, 2)
		assert.Equal(t, "make it move", responsesContent[0].(map[string]any)["text"])
		assert.Equal(t, "first_frame", responsesContent[1].(map[string]any)["role"])
		responsesParameters, _ := responsesBody["parameters"].(map[string]any)
		assert.Equal(t, float64(8), responsesParameters["duration"])

		// A ModelVerse-shaped body passes through with validated content and
		// parameters; unknown parameter keys never reach the vendor. Video
		// references must carry the vendor's reference_video role.
		vendorStyle, err := decode("doubao-seedance-2-5-260628", map[string]any{
			"model": "doubao-seedance-2-5-260628",
			"input": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": "a cat"},
				map[string]any{"type": "video_url", "video_url": map[string]any{"url": "https://example.com/clip.mp4"}, "role": "reference_video"},
			}},
			"parameters": map[string]any{"resolution": "1080p", "generate_audio": true, "unknown_key": "dropped"},
		})
		require.NoError(t, err)
		vendorBody, _ := vendorStyle["requestBody"].(map[string]any)
		vendorInput, _ := vendorBody["input"].(map[string]any)
		vendorContent, _ := vendorInput["content"].([]any)
		require.Len(t, vendorContent, 2)
		assert.Equal(t, "video_url", vendorContent[1].(map[string]any)["type"])
		assert.Equal(t, "reference_video", vendorContent[1].(map[string]any)["role"])
		vendorParameters, _ := vendorBody["parameters"].(map[string]any)
		assert.Equal(t, "1080p", vendorParameters["resolution"])
		assert.Equal(t, true, vendorParameters["generate_audio"])
		assert.NotContains(t, vendorParameters, "unknown_key")

		// A canvas-style body: ModelVerse-shaped input.content with roles and
		// a parameters object pass through normalized; draft previews force
		// the vendor's 480p rule and a first-frame image owns the ratio.
		canvasStyle, err := decode("doubao-seedance-2-5-260628", map[string]any{
			"model": "doubao-seedance-2-5-260628",
			"input": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": "make it move"},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/frame.png"}, "role": "first_frame"},
				map[string]any{"type": "video_url", "video_url": map[string]any{"url": "https://example.com/clip.mp4"}, "role": "reference_video"},
				map[string]any{"type": "audio_url", "audio_url": map[string]any{"url": "https://example.com/voice.mp3"}, "role": "reference_audio"},
			}},
			"parameters": map[string]any{"duration": 6, "ratio": "1:1", "resolution": "720p", "draft": true},
		})
		require.NoError(t, err)
		assert.Equal(t, "image_to_video", canvasStyle["action"])
		canvasBody, _ := canvasStyle["requestBody"].(map[string]any)
		canvasInput, _ := canvasBody["input"].(map[string]any)
		canvasContent, _ := canvasInput["content"].([]any)
		require.Len(t, canvasContent, 4)
		assert.Equal(t, "make it move", canvasContent[0].(map[string]any)["text"])
		canvasImage, _ := canvasContent[1].(map[string]any)
		assert.Equal(t, "first_frame", canvasImage["role"])
		canvasImageURL, _ := canvasImage["image_url"].(map[string]any)
		assert.Equal(t, "https://example.com/frame.png", canvasImageURL["url"])
		canvasVideo, _ := canvasContent[2].(map[string]any)
		assert.Equal(t, "reference_video", canvasVideo["role"])
		canvasAudio, _ := canvasContent[3].(map[string]any)
		assert.Equal(t, "reference_audio", canvasAudio["role"])
		canvasParameters, _ := canvasBody["parameters"].(map[string]any)
		assert.Equal(t, float64(6), canvasParameters["duration"])
		// The first-frame image owns the output ratio; the vendor rejects an
		// explicit ratio on first-frame generation.
		assert.NotContains(t, canvasParameters, "ratio")
		assert.Equal(t, "480p", canvasParameters["resolution"])
		assert.Equal(t, true, canvasParameters["draft"])

		// A reference video makes the vendor follow the input video's ratio:
		// a fixed ratio becomes adaptive.
		videoReference, err := decode("doubao-seedance-2-5-260628", map[string]any{
			"model": "doubao-seedance-2-5-260628",
			"input": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": "continue the story"},
				map[string]any{"type": "video_url", "video_url": map[string]any{"url": "https://example.com/clip.mp4"}, "role": "reference_video"},
			}},
			"parameters": map[string]any{"duration": 6, "ratio": "1:1", "resolution": "720p"},
		})
		require.NoError(t, err)
		videoBody, _ := videoReference["requestBody"].(map[string]any)
		videoParameters, _ := videoBody["parameters"].(map[string]any)
		assert.Equal(t, "adaptive", videoParameters["ratio"])

		// A reference-image request keeps an explicit ratio.
		referenceOnly, err := decode("doubao-seedance-2-5-260628", map[string]any{
			"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "ratio": "16:9",
			"input": map[string]any{"content": []any{
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/ref.png"}, "role": "reference_image"},
			}},
		})
		require.NoError(t, err)
		referenceBody, _ := referenceOnly["requestBody"].(map[string]any)
		referenceParameters, _ := referenceBody["parameters"].(map[string]any)
		assert.Equal(t, "16:9", referenceParameters["ratio"])

		// draft: false keeps the client's resolution and omits the parameter
		// (the vendor default is false).
		normal, err := decode("doubao-seedance-2-5-260628", map[string]any{
			"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "draft": false, "resolution": "720p",
		})
		require.NoError(t, err)
		normalBody, _ := normal["requestBody"].(map[string]any)
		normalParameters, _ := normalBody["parameters"].(map[string]any)
		assert.Equal(t, "720p", normalParameters["resolution"])
		assert.NotContains(t, normalParameters, "draft")

		invalid := []struct {
			name string
			body map[string]any
		}{
			{"duration below range", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "duration": 3}},
			{"duration above range", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "duration": 31}},
			{"fractional duration", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "duration": 5.5}},
			{"bad size", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "size": "640x480"}},
			{"bad metadata ratio", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "size": "1280x720", "metadata": map[string]any{"ratio": "5:4"}}},
			{"bad resolution", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "metadata": map[string]any{"resolution": "2k"}}},
			{"negative seed", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "metadata": map[string]any{"seed": -1}}},
			{"non-boolean generate_audio", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "metadata": map[string]any{"generate_audio": "yes"}}},
			{"draft must be boolean", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "draft": "yes"}},
			{"bad string duration", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "duration": "abc"}},
			{"callback_url rejected", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "metadata": map[string]any{"callback_url": "https://example.com/hook"}}},
			{"draft task content rejected", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "metadata": map[string]any{"input": map[string]any{"content": []any{map[string]any{"type": "draft_task", "draft_task": map[string]any{"id": "t1"}}}}}}},
			{"video reference without role", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "input": map[string]any{"content": []any{map[string]any{"type": "video_url", "video_url": map[string]any{"url": "https://example.com/clip.mp4"}}}}}},
			{"video reference with wrong role", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "input": map[string]any{"content": []any{map[string]any{"type": "video_url", "video_url": map[string]any{"url": "https://example.com/clip.mp4"}, "role": "first_frame"}}}}},
			{"audio reference without role", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "input": map[string]any{"content": []any{map[string]any{"type": "audio_url", "audio_url": map[string]any{"url": "https://example.com/voice.mp3"}}}}}},
			{"three images", map[string]any{"model": "doubao-seedance-2-5-260628", "prompt": "a cat", "images": []any{"https://example.com/a.png", "https://example.com/b.png", "https://example.com/c.png"}}},
			{"no content", map[string]any{"model": "doubao-seedance-2-5-260628"}},
		}
		for _, tc := range invalid {
			t.Run(tc.name, func(t *testing.T) {
				_, err := decode("doubao-seedance-2-5-260628", tc.body)
				require.Error(t, err)
			})
		}
	})

	t.Run("declared models", func(t *testing.T) {
		for _, model := range plugin.Meta.Models {
			t.Run(model, func(t *testing.T) {
				decoded, err := decode(model, map[string]any{"model": model, "prompt": "a cat"})
				require.NoError(t, err)
				assert.Equal(t, model, decoded["model"])
				requestBody, _ := decoded["requestBody"].(map[string]any)
				assert.Equal(t, model, requestBody["model"], "upstream body must carry the requested model")
			})
		}
	})

	t.Run("multipart decode", func(t *testing.T) {
		value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"model": "doubao-seedance-2-5-260628",
			"body": map[string]any{
				"kind": "multipart",
				"fields": map[string]any{
					"prompt":   []any{"a cat"},
					"duration": []any{"10"},
					"metadata": []any{`{"resolution":"1080p"}`},
				},
				"files": []any{map[string]any{"field": "input_reference", "ref": "request_file:input_reference", "filename": "a.png", "mimeType": "image/png", "size": 10}},
			},
		})
		require.NoError(t, err)
		encoded, err := common.Marshal(value)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, common.Unmarshal(encoded, &decoded))
		assert.Equal(t, "image_to_video", decoded["action"])
		requestBody, _ := decoded["requestBody"].(map[string]any)
		input, _ := requestBody["input"].(map[string]any)
		content, _ := input["content"].([]any)
		require.Len(t, content, 2)
		image, _ := content[1].(map[string]any)
		imageURL, _ := image["image_url"].(map[string]any)
		assert.Equal(t, map[string]any{"__fileRef": "request_file:input_reference", "encoding": "dataUrl"}, imageURL["url"])
		parameters, _ := requestBody["parameters"].(map[string]any)
		assert.Equal(t, float64(10), parameters["duration"])
		assert.Equal(t, "1080p", parameters["resolution"])
	})

	t.Run("usage facts", func(t *testing.T) {
		facts := call("extractUsage", map[string]any{
			"usagePurpose": "facts",
			"requestBody":  map[string]any{"model": "doubao-seedance-2-5-260628", "parameters": map[string]any{"duration": 10, "resolution": "720p", "generate_audio": true}},
		})
		assert.Equal(t, float64(10), facts["seconds"])
		assert.Equal(t, float64(216000), facts["tokens"])
		assert.Equal(t, "720p", facts["resolution"])
		assert.Equal(t, true, facts["generate_audio"])

		// Missing duration reserves the vendor default of 5 seconds.
		defaults := call("extractUsage", map[string]any{
			"usagePurpose": "facts",
			"requestBody":  map[string]any{"model": "doubao-seedance-2-5-260628"},
		})
		assert.Equal(t, float64(5), defaults["seconds"])
		assert.Equal(t, "720p", defaults["resolution"])

		// Legacy per-call pricing takes seconds alone; the token estimate
		// must not multiply on top of it.
		ratios := call("extractUsage", map[string]any{
			"usagePurpose": "billing_ratios",
			"requestBody":  map[string]any{"model": "doubao-seedance-2-5-260628", "parameters": map[string]any{"duration": 10, "resolution": "720p"}},
		})
		assert.Equal(t, map[string]any{"seconds": float64(10)}, ratios)

		settled := call("extractUsageOnComplete", map[string]any{}, map[string]any{}, map[string]any{
			"output": map[string]any{"task_status": "Success"},
			"usage":  map[string]any{"duration": 10, "completion_tokens": 216000, "total_tokens": 216000},
		})
		assert.Equal(t, float64(10), settled["seconds"])
		assert.Equal(t, float64(216000), settled["tokens"])

		assert.Empty(t, call("extractUsageOnComplete", map[string]any{}, map[string]any{}, map[string]any{
			"output": map[string]any{"task_status": "Failure", "error_message": "boom"},
		}))
	})

	t.Run("render exposes the video link", func(t *testing.T) {
		value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "render"},
			map[string]any{"protocol": "openai_video", "operation": "retrieve"},
			map[string]any{"task_id": "task_test", "status": "SUCCESS", "data": map[string]any{
				"output": map[string]any{"task_id": "task_up_public", "task_status": "Success", "urls": []any{"https://cdn.example/v.mp4"}},
				"usage":  map[string]any{"duration": 5},
			}})
		require.NoError(t, err)
		encoded, err := common.Marshal(value)
		require.NoError(t, err)
		var rendered map[string]any
		require.NoError(t, common.Unmarshal(encoded, &rendered))
		assert.Equal(t, "https://cdn.example/v.mp4", rendered["video_url"])
		assert.Equal(t, "https://cdn.example/v.mp4", rendered["url"])
		output, _ := rendered["output"].(map[string]any)
		assert.Equal(t, "https://cdn.example/v.mp4", output["urls"].([]any)[0])
	})
}
