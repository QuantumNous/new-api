// Package siwc implements the Sign in with ChatGPT plan-usage protocol.
package siwc

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"

	"github.com/QuantumNous/new-api/common"
)

const (
	resource      = "https://api.openai.com/v1"
	Resource      = resource
	Issuer        = "https://auth.openai.com"
	AuthorizeURL  = Issuer + "/api/accounts/authorize"
	TokenURL      = Issuer + "/api/accounts/oauth/token"
	DynamicClient = "dynamic_agent_client"
)

// Authorization generates independent PKCE, state and nonce values for one login.
// The caller must persist and validate the state, nonce and verifier until callback.
type Authorization struct{ URL, State, Nonce, Verifier string }

func NewAuthorization(endpoint, redirectURI, hostID, agentName string) (*Authorization, error) {
	return NewAuthorizationForClient(endpoint, redirectURI, hostID, agentName, DynamicClient)
}

func NewAuthorizationForClient(endpoint, redirectURI, hostID, agentName, clientID string) (*Authorization, error) {
	if hostID == "" || agentName == "" {
		return nil, errors.New("SIWC host ID and agent name are required")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("invalid authorization endpoint")
	}
	values := make([]string, 3)
	for i := range values {
		b := make([]byte, 32)
		if _, err = rand.Read(b); err != nil {
			return nil, err
		}
		values[i] = base64.RawURLEncoding.EncodeToString(b)
	}
	challenge := sha256.Sum256([]byte(values[2]))
	q := u.Query()
	q.Set("client_id", clientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct")
	q.Set("resource", resource)
	q.Set("ext_agent_host_id", hostID)
	if clientID == DynamicClient {
		q.Set("agent_name_hint", agentName)
	}
	q.Set("state", values[0])
	q.Set("nonce", values[1])
	q.Set("code_challenge_method", "S256")
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:]))
	u.RawQuery = q.Encode()
	return &Authorization{URL: u.String(), State: values[0], Nonce: values[1], Verifier: values[2]}, nil
}

// NormalizeResponses prepares a stateless SIWC Responses request. The caller
// must aggregate the upstream event stream if the downstream requested JSON.
func NormalizeResponses(raw []byte) ([]byte, bool, error) {
	var body map[string]any
	if err := common.Unmarshal(raw, &body); err != nil || body == nil {
		return nil, false, errors.New("request must be a JSON object")
	}
	stream := false
	if v, ok := body["stream"]; ok && v != nil {
		var valid bool
		stream, valid = v.(bool)
		if !valid {
			return nil, false, errors.New("stream must be a boolean")
		}
	}
	for _, key := range []string{"previous_response_id", "conversation", "background"} {
		if v, ok := body[key]; ok && v != nil {
			inactive := false
			if b, ok := v.(bool); ok && !b {
				inactive = true
			}
			if s, ok := v.(string); ok && s == "" {
				inactive = true
			}
			if !inactive {
				return nil, false, fmt.Errorf("SIWC does not support %s", key)
			}
		}
	}
	if v, ok := body["input"].(string); ok {
		body["input"] = []any{map[string]any{"role": "user", "content": v}}
	} else if items, ok := body["input"].([]any); ok {
		for _, v := range items {
			if item, ok := v.(map[string]any); ok {
				kind, _ := item["type"].(string)
				role, _ := item["role"].(string)
				if (kind == "" || kind == "message") && role == "system" {
					item["role"] = "developer"
				}
			}
		}
	}
	for _, key := range []string{"temperature", "top_p", "metadata", "user", "safety_identifier", "truncation", "prompt_cache_retention", "max_tool_calls", "max_output_tokens", "moderation", "multi_agent", "prompt", "top_logprobs", "conversation", "background", "previous_response_id"} {
		delete(body, key)
	}
	body["store"] = false
	body["stream"] = true
	out, err := common.Marshal(body)
	return out, stream, err
}
