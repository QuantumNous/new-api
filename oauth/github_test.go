package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func withGitHubTokenServer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	targetURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	origTransport := http.DefaultTransport
	origClientID := common.GitHubClientId
	origClientSecret := common.GitHubClientSecret
	t.Cleanup(func() {
		http.DefaultTransport = origTransport
		common.GitHubClientId = origClientID
		common.GitHubClientSecret = origClientSecret
	})

	common.GitHubClientId = "test-client-id"
	common.GitHubClientSecret = "test-client-secret"

	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, http.MethodPost, req.Method)
		assert.Equal(t, "https://github.com/login/oauth/access_token", req.URL.String())

		cloned := req.Clone(req.Context())
		cloned.URL.Scheme = targetURL.Scheme
		cloned.URL.Host = targetURL.Host
		cloned.Host = targetURL.Host
		return server.Client().Transport.RoundTrip(cloned)
	})
}

func TestGitHubProvider_ExchangeToken_Non200HTML(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		wantRaw    string
	}{
		{
			name:       "429 HTML error page",
			statusCode: http.StatusTooManyRequests,
			body:       "<html><body><h1>Too Many Requests</h1></body></html>",
			wantRaw:    "status 429",
		},
		{
			name:       "502 long HTML error page",
			statusCode: http.StatusBadGateway,
			body:       "<html><body>" + strings.Repeat("Bad Gateway ", 80) + "</body></html>",
			wantRaw:    "status 502",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			withGitHubTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			})

			p := &GitHubProvider{}
			token, err := p.ExchangeToken(context.Background(), "valid-code", nil)
			assert.Nil(t, token)
			require.Error(t, err)

			var oauthErr *OAuthError
			require.True(t, errors.As(err, &oauthErr), "expected *OAuthError, got %T: %v", err, err)
			assert.Equal(t, "Failed to get token from GitHub, please check settings", oauthErr.Message.Error())
			assert.Equal(t, tc.wantRaw, oauthErr.RawError)
		})
	}
}

func TestGitHubProvider_ExchangeToken_200NonJSONHTML(t *testing.T) {
	withGitHubTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><body>Unexpected HTML response</body></html>"))
	})

	p := &GitHubProvider{}
	token, err := p.ExchangeToken(context.Background(), "valid-code", nil)
	assert.Nil(t, token)
	require.Error(t, err)

	var oauthErr *OAuthError
	require.True(t, errors.As(err, &oauthErr), "expected *OAuthError, got %T: %v", err, err)
	assert.Equal(t, "Failed to get token from GitHub, please check settings", oauthErr.Message.Error())
	assert.Contains(t, oauthErr.RawError, "invalid character '<'")
}

func TestGitHubProvider_ExchangeToken_EmptyAccessTokenJSON(t *testing.T) {
	withGitHubTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"error":"bad_verification_code","error_description":"The code passed is incorrect or expired."}`))
	})

	p := &GitHubProvider{}
	token, err := p.ExchangeToken(context.Background(), "expired-code", nil)
	assert.Nil(t, token)
	require.Error(t, err)

	var oauthErr *OAuthError
	require.True(t, errors.As(err, &oauthErr), "expected *OAuthError, got %T: %v", err, err)
	assert.Equal(t, "Failed to get token from GitHub, please check settings", oauthErr.Message.Error())
}

func TestGitHubProvider_ExchangeToken_Success(t *testing.T) {
	withGitHubTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Equal(t, "application/json", r.Header.Get("Accept"))

		var payload map[string]string
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		assert.Equal(t, "test-client-id", payload["client_id"])
		assert.Equal(t, "test-client-secret", payload["client_secret"])
		assert.Equal(t, "good-code", payload["code"])

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"access_token":"gho_test_token","token_type":"bearer","scope":"read:user,user:email"}`))
	})

	p := &GitHubProvider{}
	token, err := p.ExchangeToken(context.Background(), "good-code", nil)
	require.NoError(t, err)
	require.NotNil(t, token)
	assert.Equal(t, "gho_test_token", token.AccessToken)
	assert.Equal(t, "bearer", token.TokenType)
	assert.Equal(t, "read:user,user:email", token.Scope)
}

func TestGitHubProvider_ExchangeToken_EmptyCode(t *testing.T) {
	p := &GitHubProvider{}
	token, err := p.ExchangeToken(context.Background(), "", nil)
	assert.Nil(t, token)
	require.Error(t, err)

	var oauthErr *OAuthError
	require.True(t, errors.As(err, &oauthErr), "expected *OAuthError, got %T: %v", err, err)
	assert.Equal(t, "Invalid authorization code", oauthErr.Message.Error())
}
