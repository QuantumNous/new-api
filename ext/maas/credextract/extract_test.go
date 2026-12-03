package credextract

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testValidProjectKeyA = ProjectKeyPrefix + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testValidProjectKeyB = ProjectKeyPrefix + "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

func TestIsProjectKey(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{
			name: "valid 64 lowercase hex",
			raw:  testValidProjectKeyA,
			want: true,
		},
		{
			name: "prefix only",
			raw:  ProjectKeyPrefix,
			want: false,
		},
		{
			name: "truncated 63 hex",
			raw:  ProjectKeyPrefix + strings.Repeat("a", 63),
			want: false,
		},
		{
			name: "too long 65 hex",
			raw:  ProjectKeyPrefix + strings.Repeat("a", 65),
			want: false,
		},
		{
			name: "uppercase hex rejected",
			raw:  ProjectKeyPrefix + strings.Repeat("A", 64),
			want: false,
		},
		{
			name: "non-hex character rejected",
			raw:  ProjectKeyPrefix + strings.Repeat("a", 63) + "g",
			want: false,
		},
		{
			name: "legacy channel pin suffix rejected",
			raw:  testValidProjectKeyA + "-42",
			want: false,
		},
		{
			name: "legacy sk token",
			raw:  "sk-legacytoken1234567890",
			want: false,
		},
		{
			name: "empty string",
			raw:  "",
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, IsProjectKey(tc.raw))
		})
	}
}

func TestExtract(t *testing.T) {
	tests := []struct {
		name         string
		entry        EntryPoint
		buildReq     func() *http.Request
		wantKind     CredentialKind
		wantKey      string
		wantCarriers []string
		wantErr      error
	}{
		// --- TokenAuth ---
		{
			name:  "token_auth bearer valid project key",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				req.Header.Set("Authorization", "Bearer "+testValidProjectKeyA)
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"authorization"},
		},
		{
			name:  "token_auth same-origin session hint cookie exempted",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.Header.Set("Authorization", "Bearer "+testValidProjectKeyA)
				req.AddCookie(&http.Cookie{Name: SessionHintCookieName, Value: "1"})
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"authorization"},
		},
		{
			name:  "token_auth cookie only returns none",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.AddCookie(&http.Cookie{Name: SessionHintCookieName, Value: "1"})
				return req
			},
			wantKind: KindNone,
		},
		{
			name:  "token_auth identical project key across dual headers allowed",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.Header.Set("Authorization", "Bearer "+testValidProjectKeyA)
				req.Header.Set("x-api-key", testValidProjectKeyA)
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"authorization", "x-api-key"},
		},
		{
			name:  "token_auth distinct project keys across carriers rejected",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.Header.Set("Authorization", "Bearer "+testValidProjectKeyA)
				req.Header.Set("x-api-key", testValidProjectKeyB)
				return req
			},
			wantErr: ErrConflictingCredentials,
		},
		{
			name:  "token_auth mixed project key and legacy token rejected",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.Header.Set("Authorization", "Bearer sk-legacy-token-123")
				req.Header.Set("x-api-key", testValidProjectKeyA)
				return req
			},
			wantErr: ErrConflictingCredentials,
		},
		{
			name:  "token_auth truncated project key rejected as malformed",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				req.Header.Set("Authorization", "Bearer sk-maas_deadbeef")
				return req
			},
			wantErr: ErrMalformedProjectKey,
		},
		{
			name:  "token_auth websocket subprotocol project key",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
				req.Header.Set("Sec-WebSocket-Protocol", "realtime, openai-insecure-api-key."+testValidProjectKeyA+", openai-beta.realtime-v1")
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"sec-websocket-protocol"},
		},
		{
			name:  "token_auth websocket subprotocol conflicts with legacy bearer",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
				req.Header.Set("Authorization", "Bearer sk-legacy-123")
				req.Header.Set("Sec-WebSocket-Protocol", "responses, openai-insecure-api-key."+testValidProjectKeyA)
				return req
			},
			wantErr: ErrConflictingCredentials,
		},
		{
			name:  "token_auth pure legacy dual headers pass through unchanged",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models?key=sk-legacy-query", nil)
				req.Header.Set("Authorization", "Bearer sk-legacy-auth")
				req.Header.Set("x-goog-api-key", "sk-legacy-goog")
				return req
			},
			wantKind:     KindLegacy,
			wantCarriers: []string{"authorization", "x-goog-api-key", "query:key"},
		},
		{
			name:  "token_auth mj-api-secret project key detected",
			entry: EntryTokenAuth,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/mj/submit/imagine", nil)
				req.Header.Set("mj-api-secret", "Bearer "+testValidProjectKeyA)
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"mj-api-secret"},
		},

		// --- TokenAuthReadOnly ---
		{
			name:  "token_auth_read_only bearer project key with session hint cookie",
			entry: EntryTokenAuthReadOnly,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/api/usage/token", nil)
				req.Header.Set("Authorization", "bearer "+testValidProjectKeyA)
				req.AddCookie(&http.Cookie{Name: SessionHintCookieName, Value: "1"})
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"authorization"},
		},
		{
			name:  "token_auth_read_only raw project key without bearer prefix",
			entry: EntryTokenAuthReadOnly,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/api/log/token", nil)
				req.Header.Set("Authorization", testValidProjectKeyA)
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"authorization"},
		},
		{
			name:  "token_auth_read_only conflicting authorization header values",
			entry: EntryTokenAuthReadOnly,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/api/usage/token", nil)
				req.Header.Add("Authorization", "Bearer "+testValidProjectKeyA)
				req.Header.Add("Authorization", "Bearer sk-legacy-readonly")
				return req
			},
			wantErr: ErrConflictingCredentials,
		},
		{
			name:  "token_auth_read_only pure legacy token passes through",
			entry: EntryTokenAuthReadOnly,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/api/usage/token", nil)
				req.Header.Set("Authorization", "Bearer sk-legacy-readonly-123")
				return req
			},
			wantKind:     KindLegacy,
			wantCarriers: []string{"authorization"},
		},

		// --- NativeRouteCredential ---
		{
			name:  "native_route vidu token scheme project key",
			entry: EntryNativeRoute,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/ent/v2/text2video", nil)
				req.Header.Set("Authorization", "Token "+testValidProjectKeyA)
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"authorization"},
		},
		{
			name:  "native_route google header and query identical project key allowed",
			entry: EntryNativeRoute,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/v1beta/models/veo:predictLongRunning?key="+testValidProjectKeyA, nil)
				req.Header.Set("x-goog-api-key", testValidProjectKeyA)
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"x-goog-api-key", "query:key"},
		},
		{
			name:  "native_route conflict before x-goog-api-key stripping",
			entry: EntryNativeRoute,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/v1beta/models/veo:predictLongRunning", nil)
				req.Header.Set("Authorization", "Bearer sk-legacy-auth")
				req.Header.Set("x-goog-api-key", testValidProjectKeyA)
				return req
			},
			wantErr: ErrConflictingCredentials,
		},
		{
			name:  "native_route conflict before query key stripping",
			entry: EntryNativeRoute,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/v1beta/models/veo:predictLongRunning?key="+testValidProjectKeyA, nil)
				req.Header.Set("Authorization", "Token sk-legacy-vidu")
				return req
			},
			wantErr: ErrConflictingCredentials,
		},
		{
			name:  "native_route multiple distinct query keys conflict",
			entry: EntryNativeRoute,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/v1beta/models/veo:predictLongRunning?key="+testValidProjectKeyA+"&key="+testValidProjectKeyB, nil)
				return req
			},
			wantErr: ErrConflictingCredentials,
		},
		{
			name:  "native_route pure legacy vidu token passes through",
			entry: EntryNativeRoute,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/ent/v2/text2video", nil)
				req.Header.Set("Authorization", "Token sk-legacy-vidu")
				return req
			},
			wantKind:     KindLegacy,
			wantCarriers: []string{"authorization"},
		},

		// --- TokenOrTaskArtifactAccessAuth ---
		{
			name:  "task_artifact_access bearer project key with session hint cookie",
			entry: EntryTaskArtifactAccess,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/tasks/task-1/artifacts/video/content", nil)
				req.Header.Set("Authorization", "Bearer "+testValidProjectKeyA)
				req.AddCookie(&http.Cookie{Name: SessionHintCookieName, Value: "1"})
				return req
			},
			wantKind:     KindProjectKey,
			wantKey:      testValidProjectKeyA,
			wantCarriers: []string{"authorization"},
		},
		{
			name:  "task_artifact_access capability query alone passes as legacy",
			entry: EntryTaskArtifactAccess,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/tasks/task-1/artifacts/video/content?access=signed-cap-token", nil)
				return req
			},
			wantKind:     KindLegacy,
			wantCarriers: []string{"query:access"},
		},
		{
			name:  "task_artifact_access capability query conflicts with project key",
			entry: EntryTaskArtifactAccess,
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/tasks/task-1/artifacts/video/content?access=signed-cap-token", nil)
				req.Header.Set("Authorization", "Bearer "+testValidProjectKeyA)
				return req
			},
			wantErr: ErrConflictingCredentials,
		},

		// --- Edge cases ---
		{
			name:     "nil request returns none",
			entry:    EntryTokenAuth,
			buildReq: func() *http.Request { return nil },
			wantKind: KindNone,
		},
		{
			name:     "unsupported entry point fails closed",
			entry:    EntryPoint("unknown"),
			buildReq: func() *http.Request { return httptest.NewRequest(http.MethodGet, "/v1/models", nil) },
			wantErr:  ErrUnsupportedEntryPoint,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Extract(tc.buildReq(), tc.entry)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.Empty(t, res.ProjectKey)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantKind, res.Kind)
			assert.Equal(t, tc.wantKey, res.ProjectKey)
			assert.Equal(t, tc.wantCarriers, res.Carriers)
		})
	}
}

func TestDetectModelsListProtocolAndEmptyResponse(t *testing.T) {
	const (
		wantAnthropicJSON = `{"data":[],"first_id":"","last_id":"","has_more":false}`
		wantGeminiJSON    = `{"models":[],"nextPageToken":null}`
		wantOpenAIJSON    = `{"success":true,"data":[],"object":"list"}`
	)

	tests := []struct {
		name      string
		buildReq  func() *http.Request
		wantProto ModelsProtocol
		wantJSON  string
	}{
		{
			name: "v1beta/models alias always selects gemini",
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1beta/models", nil)
				req.Header.Set("Authorization", "Bearer "+testValidProjectKeyA)
				return req
			},
			wantProto: ProtocolGemini,
			wantJSON:  wantGeminiJSON,
		},
		{
			name: "v1beta/models with trailing slash selects gemini",
			buildReq: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/v1beta/models/", nil)
			},
			wantProto: ProtocolGemini,
			wantJSON:  wantGeminiJSON,
		},
		{
			name: "v1beta/openai/models alias always selects openai",
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1beta/openai/models", nil)
				req.Header.Set("x-goog-api-key", testValidProjectKeyA)
				return req
			},
			wantProto: ProtocolOpenAI,
			wantJSON:  wantOpenAIJSON,
		},
		{
			name: "v1/models with x-api-key and anthropic-version selects anthropic",
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.Header.Set("x-api-key", testValidProjectKeyA)
				req.Header.Set("anthropic-version", "2023-06-01")
				return req
			},
			wantProto: ProtocolAnthropic,
			wantJSON:  wantAnthropicJSON,
		},
		{
			name: "v1/models anthropic branch takes precedence over gemini header",
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models?key="+testValidProjectKeyA, nil)
				req.Header.Set("x-api-key", testValidProjectKeyA)
				req.Header.Set("anthropic-version", "2023-06-01")
				req.Header.Set("x-goog-api-key", testValidProjectKeyA)
				return req
			},
			wantProto: ProtocolAnthropic,
			wantJSON:  wantAnthropicJSON,
		},
		{
			name: "v1/models with x-api-key without anthropic-version falls back to openai",
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.Header.Set("x-api-key", testValidProjectKeyA)
				return req
			},
			wantProto: ProtocolOpenAI,
			wantJSON:  wantOpenAIJSON,
		},
		{
			name: "v1/models with x-goog-api-key selects gemini",
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.Header.Set("x-goog-api-key", testValidProjectKeyA)
				return req
			},
			wantProto: ProtocolGemini,
			wantJSON:  wantGeminiJSON,
		},
		{
			name: "v1/models with query key selects gemini",
			buildReq: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/v1/models?key="+testValidProjectKeyA, nil)
			},
			wantProto: ProtocolGemini,
			wantJSON:  wantGeminiJSON,
		},
		{
			name: "v1/models default bearer selects openai",
			buildReq: func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.Header.Set("Authorization", "Bearer "+testValidProjectKeyA)
				return req
			},
			wantProto: ProtocolOpenAI,
			wantJSON:  wantOpenAIJSON,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			proto := DetectModelsListProtocol(tc.buildReq())
			assert.Equal(t, tc.wantProto, proto)

			payload := EmptyModelsListResponse(proto)
			encoded, err := common.Marshal(payload)
			require.NoError(t, err)
			assert.Equal(t, tc.wantJSON, string(encoded))
		})
	}
}
