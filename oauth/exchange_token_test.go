package oauth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// A token endpoint that answers with an HTML error page (rate limiting, an outage)
// is an OAuth failure the web console can show, not an internal error.
func TestExchangeTokenReportsNonJSONTokenResponseAsOAuthError(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Content-Type": {"text/html; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader("<html><body>Too many requests</body></html>")),
			Request:    r,
		}, nil
	})

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/api/oauth/linuxdo", nil)

	for _, provider := range []Provider{&GitHubProvider{}, &DiscordProvider{}, &LinuxDOProvider{}} {
		_, err := provider.ExchangeToken(context.Background(), "code", c)

		var oauthErr *OAuthError
		require.True(t, errors.As(err, &oauthErr), "%s returned %T: %v", provider.GetName(), err, err)
		assert.Equal(t, msgTokenFailed, oauthErr.Message.Key, provider.GetName())
	}
}
