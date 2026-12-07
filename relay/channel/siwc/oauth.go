package siwc

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/coreos/go-oidc/v3/oidc"
)

const directScope = "chatgpt.tokens.use.direct"

type Credentials struct {
	HostID            string `json:"host_id"`
	ClientID          string `json:"client_id"`
	AccessToken       string `json:"access_token"`
	RefreshToken      string `json:"refresh_token"`
	IDToken           string `json:"id_token"`
	Scope             string `json:"scope"`
	Subject           string `json:"subject"`
	ExpiresAt         int64  `json:"expires_at"`
	EarliestRefreshAt int64  `json:"earliest_refresh_at,omitempty"`
}

type tokenResponse struct {
	AccessToken       string `json:"access_token"`
	RefreshToken      string `json:"refresh_token"`
	IDToken           string `json:"id_token"`
	Scope             string `json:"scope"`
	ExpiresIn         int64  `json:"expires_in"`
	EarliestRefreshAt int64  `json:"earliest_refresh_at"`
}

// Exchange completes a single authorization after a caller has consumed and
// validated the one-time login state. The issued client ID comes from the
// authorization callback and must be bound to this login, not a global client.
func Exchange(ctx context.Context, provider *oidc.Provider, client *http.Client, tokenEndpoint, redirectURI, code, clientID string, auth *Authorization) (*Credentials, error) {
	if auth == nil || auth.Verifier == "" || auth.Nonce == "" || code == "" || clientID == "" || clientID == DynamicClient {
		return nil, errors.New("incomplete SIWC authorization")
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI}, "client_id": {clientID}, "code_verifier": {auth.Verifier}, "resource": {resource}}
	token, err := requestToken(ctx, client, tokenEndpoint, form)
	if err != nil {
		return nil, err
	}
	if token.AccessToken == "" || token.RefreshToken == "" || token.IDToken == "" || token.ExpiresIn <= 0 {
		return nil, errors.New("incomplete SIWC token response")
	}
	scope := token.Scope
	if !hasScope(scope, directScope) {
		return nil, errors.New("SIWC plan usage was not granted")
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: clientID}).Verify(ctx, token.IDToken)
	if err != nil {
		return nil, fmt.Errorf("invalid SIWC identity token: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(auth.Nonce)) != 1 || idToken.Subject == "" {
		return nil, errors.New("invalid SIWC identity claims")
	}
	if idToken.AccessTokenHash != "" && idToken.VerifyAccessToken(token.AccessToken) != nil {
		return nil, errors.New("SIWC identity token does not match the access token")
	}
	return &Credentials{EarliestRefreshAt: token.EarliestRefreshAt, ClientID: clientID, AccessToken: token.AccessToken, RefreshToken: token.RefreshToken, IDToken: token.IDToken, Scope: scope, Subject: idToken.Subject, ExpiresAt: time.Now().Unix() + token.ExpiresIn}, nil
}

func hasScope(scopes, required string) bool {
	for _, s := range strings.Fields(scopes) {
		if s == required {
			return true
		}
	}
	return false
}

func requestToken(ctx context.Context, client *http.Client, endpoint string, values url.Values) (*tokenResponse, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("invalid token endpoint")
	}
	if client == nil {
		return nil, errors.New("missing HTTP client")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var failure struct {
			Code string `json:"error"`
		}
		_ = common.DecodeJson(io.LimitReader(resp.Body, 1<<16), &failure)
		switch failure.Code {
		case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused":
			if values.Get("grant_type") == "refresh_token" && resp.StatusCode >= 400 && resp.StatusCode < 500 {
				return nil, ErrSignInRequired
			}
		}
		return nil, fmt.Errorf("SIWC token endpoint returned HTTP %d", resp.StatusCode)
	}
	var result tokenResponse
	if err = common.DecodeJson(io.LimitReader(resp.Body, 1<<20), &result); err != nil {
		return nil, errors.New("invalid SIWC token response")
	}
	return &result, nil
}

var ErrSignInRequired = errors.New("SIWC authorization required; sign in to ChatGPT on the channel")

func (c Credentials) Authorized() bool {
	return c.ClientID != "" && c.ClientID != DynamicClient && c.AccessToken != "" && c.RefreshToken != "" && hasScope(c.Scope, directScope)
}

func (c *Credentials) Refresh(ctx context.Context, client *http.Client, endpoint string) error {
	if !c.Authorized() {
		return ErrSignInRequired
	}
	result, err := requestToken(ctx, client, endpoint, url.Values{
		"grant_type": {"refresh_token"}, "client_id": {c.ClientID},
		"refresh_token": {c.RefreshToken}, "resource": {resource},
	})
	if err != nil {
		return err
	}
	// Save a rotated refresh token even if the rest of the response is unusable.
	if result.RefreshToken != "" {
		c.RefreshToken = result.RefreshToken
	}
	c.AccessToken = result.AccessToken
	c.ExpiresAt = time.Now().Unix() + result.ExpiresIn
	c.EarliestRefreshAt = result.EarliestRefreshAt
	if result.Scope != "" {
		c.Scope = result.Scope
	}
	if !c.Authorized() || result.ExpiresIn <= 0 {
		c.ExpiresAt = 0
		return ErrSignInRequired
	}
	return nil
}
