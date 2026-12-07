package siwc

import (
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthorizationPKCE(t *testing.T) {
	a, err := NewAuthorization("https://auth.openai.com/authorize", "http://localhost:8080/callback", "host-id", "My Agent")
	require.NoError(t, err)
	u, err := url.Parse(a.URL)
	require.NoError(t, err)
	q := u.Query()
	hash := sha256.Sum256([]byte(a.Verifier))
	assert.Equal(t, base64.RawURLEncoding.EncodeToString(hash[:]), q.Get("code_challenge"))
	assert.Equal(t, a.State, q.Get("state"))
	assert.Equal(t, a.Nonce, q.Get("nonce"))
	assert.NotEqual(t, a.State, a.Nonce)
}
func TestNormalizeResponses(t *testing.T) {
	b, stream, err := NormalizeResponses([]byte(`{"input":"hello","store":true,"stream":false,"temperature":0}`))
	require.NoError(t, err)
	assert.False(t, stream)
	var result map[string]any
	require.NoError(t, common.Unmarshal(b, &result))
	assert.Equal(t, true, result["stream"])
	assert.Equal(t, false, result["store"])
	assert.NotContains(t, result, "temperature")
	assert.Equal(t, "hello", result["input"].([]any)[0].(map[string]any)["content"])
	_, _, err = NormalizeResponses([]byte(`{"previous_response_id":"old"}`))
	require.Error(t, err)
}
