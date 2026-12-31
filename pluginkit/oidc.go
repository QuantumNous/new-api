package pluginkit

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/MoeForge/moejs"
)

// OIDCVerifyRequest is the input to a host-supplied OIDC ID token verifier.
type OIDCVerifyRequest struct {
	IDToken     string
	Issuer      string
	ClientID    string
	Nonce       string
	AccessToken string
}

// OIDCVerifier verifies an OIDC ID token against the issuer's discovery
// document and JWKS and returns the verified claims as a JSON object.
type OIDCVerifier func(ctx context.Context, request OIDCVerifyRequest) ([]byte, error)

type oidcVerifierContextKey struct{}

// WithOIDCVerifier makes utils.verifyOIDCIdToken available to login and
// refresh hooks called with ctx.
func WithOIDCVerifier(ctx context.Context, verifier OIDCVerifier) context.Context {
	return context.WithValue(ctx, oidcVerifierContextKey{}, verifier)
}

const (
	maxOIDCTokenBytes       = 64 << 10
	maxOIDCIssuerBytes      = 2 << 10
	maxOIDCClientIDBytes    = 512
	maxOIDCNonceBytes       = 1 << 10
	maxOIDCAccessTokenBytes = 64 << 10
	maxOIDCClaimsBytes      = 64 << 10
)

var oidcVerifyHooks = map[string]bool{"login": true, "refresh": true}

func (c *runtimeCall) verifyOIDCIdToken(r *moejs.Realm, tokenArg, optionsArg moejs.Value) (moejs.Value, error) {
	if !oidcVerifyHooks[c.hook] {
		return moejs.Undefined(), fmt.Errorf("utils.verifyOIDCIdToken is not available in %s", c.hook)
	}
	if c.oidcVerifier == nil {
		return moejs.Undefined(), fmt.Errorf("utils.verifyOIDCIdToken is not available on this host")
	}
	request, host, err := parseOIDCVerifyArgs(r, tokenArg, optionsArg)
	if err != nil {
		return moejs.Undefined(), err
	}
	if c.fetches >= maxFetchesPerCall {
		return moejs.Undefined(), fmt.Errorf("utils.verifyOIDCIdToken exceeds the %d network calls per hook call", maxFetchesPerCall)
	}
	remaining := maxFetchTimePerCall - c.fetchTime
	if remaining <= 0 {
		return moejs.Undefined(), fmt.Errorf("utils.verifyOIDCIdToken ran out of the %s network time per hook call", maxFetchTimePerCall)
	}
	c.fetches++
	timeout, timeoutCause := fetchTimeout, fmt.Errorf("utils.verifyOIDCIdToken for %s timed out after %s", host, fetchTimeout)
	if remaining < fetchTimeout {
		timeout, timeoutCause = remaining, fmt.Errorf("utils.verifyOIDCIdToken for %s ran past the %s network time per hook call", host, maxFetchTimePerCall)
	}

	var claimsJSON []byte
	if interrupted := c.offSlot(r, "utils.verifyOIDCIdToken", func() {
		verifyCtx, cancel := context.WithTimeoutCause(c.ctx, timeout, timeoutCause)
		started := time.Now()
		claimsJSON, err = c.oidcVerifier(verifyCtx, request)
		c.fetchTime += time.Since(started)
		if err != nil && verifyCtx.Err() != nil {
			err = context.Cause(verifyCtx)
		}
		cancel()
	}); interrupted != nil {
		return moejs.Undefined(), interrupted
	}
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return moejs.Undefined(), fmt.Errorf("utils.verifyOIDCIdToken: %v", err)
	}
	if len(claimsJSON) == 0 || len(claimsJSON) > maxOIDCClaimsBytes {
		return moejs.Undefined(), fmt.Errorf("utils.verifyOIDCIdToken returned invalid claims")
	}
	claims, err := c.runtime.ParseJSONString(string(claimsJSON))
	if err != nil {
		return moejs.Undefined(), fmt.Errorf("utils.verifyOIDCIdToken returned invalid claims")
	}
	return claims, nil
}

func parseOIDCVerifyArgs(r *moejs.Realm, tokenArg, optionsArg moejs.Value) (OIDCVerifyRequest, string, error) {
	if !tokenArg.IsString() {
		return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken idToken must be a string")
	}
	idToken := strings.TrimSpace(tokenArg.AsString().GoString())
	if idToken == "" || len(idToken) > maxOIDCTokenBytes {
		return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken idToken must be a non-empty string of at most %d bytes", maxOIDCTokenBytes)
	}
	if !optionsArg.IsObject() {
		return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken options must be an object")
	}
	exported, err := r.ToGoStrict(optionsArg)
	if err != nil {
		return OIDCVerifyRequest{}, "", err
	}
	members, ok := exported.(map[string]any)
	if !ok {
		return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken options must be an object")
	}
	req := OIDCVerifyRequest{IDToken: idToken}
	for name, value := range members {
		switch name {
		case "issuer":
			text, isString := value.(string)
			if !isString {
				return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken issuer must be a string")
			}
			req.Issuer = text
		case "clientId":
			text, isString := value.(string)
			if !isString {
				return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken clientId must be a string")
			}
			req.ClientID = text
		case "nonce":
			if value == nil {
				continue
			}
			text, isString := value.(string)
			if !isString {
				return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken nonce must be a string")
			}
			req.Nonce = text
		case "accessToken":
			if value == nil {
				continue
			}
			text, isString := value.(string)
			if !isString {
				return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken accessToken must be a string")
			}
			req.AccessToken = text
		default:
			return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken options has unsupported member %q", name)
		}
	}
	if req.Issuer == "" || len(req.Issuer) > maxOIDCIssuerBytes || strings.IndexFunc(req.Issuer, func(ch rune) bool { return unicode.IsSpace(ch) || unicode.IsControl(ch) }) >= 0 {
		return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken issuer must be an absolute https URL")
	}
	parsedIssuer, err := url.Parse(req.Issuer)
	if err != nil || parsedIssuer.Scheme != "https" || parsedIssuer.Host == "" || parsedIssuer.User != nil || parsedIssuer.RawQuery != "" || parsedIssuer.Fragment != "" {
		return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken issuer must be an absolute https URL without credentials, query or fragment")
	}
	if strings.TrimSpace(req.ClientID) == "" || len(req.ClientID) > maxOIDCClientIDBytes || strings.IndexFunc(req.ClientID, unicode.IsControl) >= 0 {
		return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken clientId must be a non-empty string")
	}
	if len(req.Nonce) > maxOIDCNonceBytes {
		return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken nonce exceeds %d bytes", maxOIDCNonceBytes)
	}
	if len(req.AccessToken) > maxOIDCAccessTokenBytes {
		return OIDCVerifyRequest{}, "", r.TypeError("utils.verifyOIDCIdToken accessToken exceeds %d bytes", maxOIDCAccessTokenBytes)
	}
	return req, parsedIssuer.Host, nil
}
