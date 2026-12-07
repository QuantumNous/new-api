package siwc

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRefreshUsesIssuedClientAndRotatesTokens(t *testing.T) {
	for _, tt := range []struct {
		name         string
		status       int
		body         string
		wantTerminal bool
	}{
		{"rotation", 200, `{"access_token":"next","refresh_token":"rotated","expires_in":3600}`, false},
		{"revoked", 400, `{"error":"invalid_grant"}`, true},
		{"temporary", 503, `{"error":"invalid_grant"}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.NoError(t, r.ParseForm())
				assert.Equal(t, "refresh_token", r.Form.Get("grant_type"))
				assert.Equal(t, "old-refresh", r.Form.Get("refresh_token"))
				assert.Equal(t, "issued-client", r.Form.Get("client_id"))
				assert.Equal(t, Resource, r.Form.Get("resource"))
				assert.Empty(t, r.Form.Get("scope"))
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			c := Credentials{ClientID: "issued-client", AccessToken: "old", RefreshToken: "old-refresh", Scope: directScope}
			err := c.Refresh(context.Background(), server.Client(), server.URL)
			if tt.status == 200 {
				require.NoError(t, err)
				assert.Equal(t, "next", c.AccessToken)
				assert.Equal(t, "rotated", c.RefreshToken)
				assert.Equal(t, directScope, c.Scope)
				assert.Greater(t, c.ExpiresAt, time.Now().Unix())
			} else {
				require.Error(t, err)
				assert.Equal(t, "old-refresh", c.RefreshToken)
				if tt.wantTerminal {
					assert.ErrorIs(t, err, ErrSignInRequired)
				} else {
					assert.NotErrorIs(t, err, ErrSignInRequired)
				}
			}
		})
	}
}

func TestExchangeVerifiesIdentityAndGrantedPlanScope(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	const clientID = "issued-client"
	const redirect = "http://127.0.0.1:1455/auth/callback"
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var response any
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			response = map[string]any{"issuer": server.URL, "jwks_uri": server.URL + "/jwks",
				"authorization_endpoint": server.URL + "/authorize", "token_endpoint": server.URL + "/token",
				"id_token_signing_alg_values_supported": []string{"RS256"}}
		case "/jwks":
			response = map[string]any{"keys": []map[string]string{{
				"kty": "RSA", "kid": "test-key", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(privateKey.PublicKey.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privateKey.PublicKey.E)).Bytes()),
			}}}
		case "/token":
			assert.NoError(t, r.ParseForm())
			assert.Equal(t, clientID, r.Form.Get("client_id"))
			assert.Equal(t, redirect, r.Form.Get("redirect_uri"))
			assert.Equal(t, "test-verifier", r.Form.Get("code_verifier"))
			assert.Equal(t, Resource, r.Form.Get("resource"))
			claims := jwt.MapClaims{"iss": server.URL, "aud": clientID, "sub": "test-account", "nonce": "test-nonce", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix()}
			signed := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			signed.Header["kid"] = "test-key"
			raw, err := signed.SignedString(privateKey)
			if !assert.NoError(t, err) {
				w.WriteHeader(500)
				return
			}
			scope := directScope
			if r.Form.Get("code") == "without-consent" {
				scope = "openid"
			}
			response = tokenResponse{AccessToken: "access", RefreshToken: "refresh", IDToken: raw, Scope: scope, ExpiresIn: 3600}
		default:
			w.WriteHeader(404)
			return
		}
		raw, err := common.Marshal(response)
		if !assert.NoError(t, err) {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write(raw)
	}))
	defer server.Close()
	ctx := oidc.ClientContext(context.Background(), server.Client())
	provider, err := oidc.NewProvider(ctx, server.URL)
	require.NoError(t, err)
	auth := &Authorization{Nonce: "test-nonce", Verifier: "test-verifier"}
	creds, err := Exchange(ctx, provider, server.Client(), server.URL+"/token", redirect, "valid", clientID, auth)
	require.NoError(t, err)
	assert.Equal(t, "test-account", creds.Subject)
	assert.True(t, creds.Authorized())
	_, err = Exchange(ctx, provider, server.Client(), server.URL+"/token", redirect, "without-consent", clientID, auth)
	require.ErrorContains(t, err, "was not granted")
	auth.Nonce = "wrong"
	_, err = Exchange(ctx, provider, server.Client(), server.URL+"/token", redirect, "valid", clientID, auth)
	require.ErrorContains(t, err, "invalid SIWC identity claims")
}
