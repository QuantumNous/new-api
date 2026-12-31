package service

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/sync/singleflight"
)

const (
	oidcProviderCacheTTL   = 15 * time.Minute
	oidcProviderCacheLimit = 128
	maxOIDCResponseBytes   = 1 << 20
	maxOIDCClaimsSize      = 64 << 10
	oidcHTTPTimeout        = 15 * time.Second
)

// Asymmetric signing algorithms accepted for OIDC ID token verification
// (OWASP ASVS V9.1.2: explicit allowlist excluding "none" and symmetric HS*).
var oidcAllowedSigningAlgs = []string{
	oidc.RS256, oidc.RS384, oidc.RS512,
	oidc.ES256, oidc.ES384, oidc.ES512,
	oidc.PS256, oidc.PS384, oidc.PS512,
	oidc.EdDSA,
}

// oidcHTTPClientForProxy is replaced only in tests that verify against an
// httptest.NewTLSServer with a test-only root CA.
var oidcHTTPClientForProxy = GetVerifiedTLSHTTPClientWithProxy

type cachedOIDCProvider struct {
	jwksURI   string
	keySet    *oidc.RemoteKeySet
	expiresAt time.Time
}

var oidcProviders = struct {
	mutex   sync.Mutex
	entries map[string]cachedOIDCProvider
	group   singleflight.Group
}{entries: map[string]cachedOIDCProvider{}}

// PluginOIDCVerifier returns the utils.verifyOIDCIdToken implementation for a
// plugin's login and refresh hooks. Both the issuer and its discovered
// jwks_uri must use HTTPS on the channel base URL host or meta.allowedHosts,
// and all discovery and JWKS requests strictly verify TLS without following
// redirects.
func PluginOIDCVerifier(plugin *jsplugin.LoadedPlugin, baseURL, proxy string) jsplugin.OIDCVerifier {
	return func(ctx context.Context, req jsplugin.OIDCVerifyRequest) ([]byte, error) {
		if err := validateOIDCEndpoint(req.Issuer, baseURL, plugin.Meta.AllowedHosts); err != nil {
			return nil, errors.New("OIDC issuer host is not allowed")
		}
		entry, err := resolveOIDCProvider(ctx, req.Issuer, proxy)
		if err != nil {
			return nil, err
		}
		if err := validateOIDCEndpoint(entry.jwksURI, baseURL, plugin.Meta.AllowedHosts); err != nil {
			return nil, errors.New("OIDC JWKS host is not allowed")
		}
		verifier := oidc.NewVerifier(req.Issuer, entry.keySet, &oidc.Config{
			ClientID:             req.ClientID,
			SupportedSigningAlgs: oidcAllowedSigningAlgs,
		})
		idToken, err := verifier.Verify(ctx, req.IDToken)
		if err != nil {
			return nil, errors.New("invalid OIDC ID token")
		}
		if strings.TrimSpace(idToken.Subject) == "" {
			return nil, errors.New("OIDC ID token is missing subject")
		}
		var claims map[string]any
		if err := idToken.Claims(&claims); err != nil || claims == nil {
			return nil, errors.New("invalid OIDC ID token claims")
		}
		// OIDC Core §3.1.3.7 #4/#5: validate authorized party (azp).
		if azpRaw, hasAZP := claims["azp"]; hasAZP {
			azp, ok := azpRaw.(string)
			if !ok || subtle.ConstantTimeCompare([]byte(azp), []byte(req.ClientID)) != 1 {
				return nil, errors.New("OIDC ID token authorized party does not match clientId")
			}
		} else if len(idToken.Audience) > 1 {
			return nil, errors.New("OIDC ID token with multiple audiences is missing azp")
		}
		if req.Nonce != "" && subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(req.Nonce)) != 1 {
			return nil, errors.New("OIDC ID token nonce mismatch")
		}
		if req.AccessToken != "" && idToken.AccessTokenHash != "" {
			if err := idToken.VerifyAccessToken(req.AccessToken); err != nil {
				return nil, errors.New("OIDC ID token access token hash mismatch")
			}
		}
		encoded, err := common.Marshal(claims)
		if err != nil || len(encoded) > maxOIDCClaimsSize {
			return nil, errors.New("OIDC ID token claims are invalid or too large")
		}
		return encoded, nil
	}
}

func validateOIDCEndpoint(rawURL, baseURL string, allowedHosts []string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return errors.New("OIDC endpoint must be an absolute https URL")
	}
	return jsplugin.ValidateRequestURL(rawURL, baseURL, allowedHosts)
}

func resolveOIDCProvider(ctx context.Context, issuer, proxy string) (cachedOIDCProvider, error) {
	proxyKey, err := NormalizeProxyURL(strings.TrimSpace(proxy))
	if err != nil {
		return cachedOIDCProvider{}, errors.New("invalid channel proxy configuration")
	}
	cacheKey := issuer + "\x00" + proxyKey
	now := time.Now()
	oidcProviders.mutex.Lock()
	cached, ok := oidcProviders.entries[cacheKey]
	oidcProviders.mutex.Unlock()
	if ok && now.Before(cached.expiresAt) {
		return cached, nil
	}

	// Only the issuer URL itself is fetched here (already validated by the
	// caller against its allowedHosts). jwks_uri eligibility is enforced per
	// caller after discovery so concurrent channels with different allowlists
	// never poison each other's singleflight result.
	// Match go-oidc's discovery URL construction (single TrimSuffix).
	discoveryURL := strings.TrimSuffix(issuer, "/") + "/.well-known/openid-configuration"
	flight := oidcProviders.group.DoChan(cacheKey, func() (any, error) {
		baseClient, err := oidcHTTPClientForProxy(proxy)
		if err != nil {
			return nil, errors.New("could not create verified TLS client for OIDC discovery")
		}
		discoveryClient := newOIDCHTTPClient(baseClient, func(target string) error {
			if target != discoveryURL {
				return errors.New("unexpected OIDC discovery target")
			}
			return nil
		})
		discoverCtx, cancel := context.WithTimeout(context.Background(), oidcHTTPTimeout)
		defer cancel()
		provider, err := oidc.NewProvider(oidc.ClientContext(discoverCtx, discoveryClient), issuer)
		if err != nil {
			return nil, errors.New("could not discover OIDC provider")
		}
		var metadata struct {
			JWKSURI string `json:"jwks_uri"`
		}
		if err := provider.Claims(&metadata); err != nil || strings.TrimSpace(metadata.JWKSURI) == "" {
			return nil, errors.New("OIDC provider metadata is missing jwks_uri")
		}
		jwksURI := strings.TrimSpace(metadata.JWKSURI)
		parsedJWKS, err := url.Parse(jwksURI)
		if err != nil || parsedJWKS.Scheme != "https" || parsedJWKS.Host == "" || parsedJWKS.User != nil || parsedJWKS.Fragment != "" {
			return nil, errors.New("OIDC JWKS host is not allowed")
		}
		jwksClient := newOIDCHTTPClient(baseClient, func(target string) error {
			if target != jwksURI {
				return errors.New("unexpected OIDC JWKS target")
			}
			return nil
		})
		entry := cachedOIDCProvider{
			jwksURI:   jwksURI,
			keySet:    oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), jwksClient), jwksURI),
			expiresAt: time.Now().Add(oidcProviderCacheTTL),
		}
		oidcProviders.mutex.Lock()
		if len(oidcProviders.entries) >= oidcProviderCacheLimit {
			clear(oidcProviders.entries)
		}
		oidcProviders.entries[cacheKey] = entry
		oidcProviders.mutex.Unlock()
		return entry, nil
	})

	select {
	case result := <-flight:
		if result.Err != nil {
			return cachedOIDCProvider{}, result.Err
		}
		return result.Val.(cachedOIDCProvider), nil
	case <-ctx.Done():
		return cachedOIDCProvider{}, ctx.Err()
	}
}

func newOIDCHTTPClient(base *http.Client, allow func(string) error) *http.Client {
	transport := base.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &http.Client{
		Timeout: oidcHTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &oidcSafeRoundTripper{base: transport, allow: allow},
	}
}

type oidcSafeRoundTripper struct {
	base  http.RoundTripper
	allow func(string) error
}

func (rt *oidcSafeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || req.URL.Scheme != "https" || req.URL.Host == "" || req.URL.User != nil || req.URL.Fragment != "" {
		return nil, errors.New("OIDC request requires an https URL")
	}
	if rt.allow != nil {
		if err := rt.allow(req.URL.String()); err != nil {
			return nil, err
		}
	}
	resp, err := rt.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.Body != nil {
		resp.Body = &oidcBoundedReadCloser{reader: resp.Body, remaining: maxOIDCResponseBytes}
	}
	return resp, nil
}

type oidcBoundedReadCloser struct {
	reader    io.ReadCloser
	remaining int64
}

func (b *oidcBoundedReadCloser) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		var extra [1]byte
		n, err := b.reader.Read(extra[:])
		if n > 0 {
			return 0, fmt.Errorf("OIDC response exceeds %d bytes", maxOIDCResponseBytes)
		}
		if err == nil {
			return 0, io.EOF
		}
		return 0, err
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.reader.Read(p)
	b.remaining -= int64(n)
	return n, err
}

func (b *oidcBoundedReadCloser) Close() error {
	return b.reader.Close()
}
