package credextract

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

const (
	// ProjectKeyPrefix identifies MaaS project API keys.
	ProjectKeyPrefix = "sk-maas_"

	// ProjectKeySecretHexLen is the lowercase hex length of the 32-byte random secret.
	ProjectKeySecretHexLen = 64

	// ProjectKeyTotalLen is the exact byte length of a valid MaaS project key.
	ProjectKeyTotalLen = len(ProjectKeyPrefix) + ProjectKeySecretHexLen

	// SessionHintCookieName is the same-origin browser session hint cookie that
	// is explicitly exempted and never treated as a conflicting credential.
	SessionHintCookieName = "new_api_has_session"

	// TaskArtifactAccessQueryParam is the query parameter carrying a route-bound
	// task artifact capability in TokenOrTaskArtifactAccessAuth.
	TaskArtifactAccessQueryParam = "access"

	wsInsecureAPIKeyPrefix = "openai-insecure-api-key."
)

// EntryPoint identifies one of the four host authentication entry points where
// MaaS project keys are extracted before legacy credential rewriting or stripping.
type EntryPoint string

const (
	EntryTokenAuth          EntryPoint = "token_auth"
	EntryTokenAuthReadOnly  EntryPoint = "token_auth_read_only"
	EntryNativeRoute        EntryPoint = "native_route"
	EntryTaskArtifactAccess EntryPoint = "task_artifact_access"
)

// CredentialKind classifies the unified pre-extraction outcome.
type CredentialKind string

const (
	KindNone       CredentialKind = "none"
	KindLegacy     CredentialKind = "legacy"
	KindProjectKey CredentialKind = "project_key"
)

// ExtractOptions provides host-side route and middleware context that cannot be
// inferred from the raw *http.Request alone.
type ExtractOptions struct {
	// ArtifactAccessPresent indicates that the request carried a non-empty
	// task artifact ?access= capability before a host middleware (such as
	// redactTaskArtifactAccessQuery) stripped it from RawQuery.
	ArtifactAccessPresent bool

	// PluginKeys lists the built-in plugin keys registered on a native route
	// (matching middleware.NativeRouteCredential). When empty on EntryNativeRoute,
	// both "vidu" and "google" native carriers are enabled by default.
	PluginKeys []string
}

// Result holds the unified credential extraction outcome for a request.
type Result struct {
	Kind       CredentialKind
	ProjectKey string
	Carriers   []string
}

var (
	// ErrConflictingCredentials indicates that a request mixes a MaaS project key
	// with a legacy/capability credential or provides distinct project keys across carriers.
	ErrConflictingCredentials = errors.New("conflicting credentials in request")

	// ErrMalformedProjectKey indicates that a credential carries the sk-maas_
	// prefix but fails the exact 32-byte lowercase hex format check.
	ErrMalformedProjectKey = errors.New("malformed maas project key")

	// ErrUnsupportedEntryPoint indicates an unknown EntryPoint value.
	ErrUnsupportedEntryPoint = errors.New("unsupported credential extraction entry point")
)

// HasProjectKeyPrefix reports whether raw starts with the MaaS project key prefix.
func HasProjectKeyPrefix(raw string) bool {
	return strings.HasPrefix(raw, ProjectKeyPrefix)
}

// IsProjectKey reports whether raw is a syntactically valid MaaS project key
// ("sk-maas_" followed by 64 lowercase hexadecimal characters).
func IsProjectKey(raw string) bool {
	secret, ok := strings.CutPrefix(raw, ProjectKeyPrefix)
	if !ok || len(secret) != ProjectKeySecretHexLen {
		return false
	}
	for i := range len(secret) {
		b := secret[i]
		isDigit := b >= '0' && b <= '9'
		isLowerHex := b >= 'a' && b <= 'f'
		if !isDigit && !isLowerHex {
			return false
		}
	}
	return true
}

type credentialCandidate struct {
	carrier     string
	value       string
	forceLegacy bool
}

// Extract inspects all credential carriers applicable to entry before any host
// prefix trimming, hyphen splitting, or query/header stripping occurs.
//
// Same-origin browser cookies (including new_api_has_session=1) are explicitly
// exempted and never treated as conflicting credentials. Multiple carriers
// carrying the exact same sk-maas_ key are accepted as one project key.
func Extract(req *http.Request, entry EntryPoint) (Result, error) {
	return ExtractWithOptions(req, entry, ExtractOptions{})
}

// ExtractWithOptions behaves like Extract while incorporating host middleware
// metadata such as pre-redacted task artifact access capabilities and native
// route plugin scopes.
func ExtractWithOptions(req *http.Request, entry EntryPoint, opts ExtractOptions) (Result, error) {
	switch entry {
	case EntryTokenAuth, EntryTokenAuthReadOnly, EntryNativeRoute, EntryTaskArtifactAccess:
	default:
		return Result{}, ErrUnsupportedEntryPoint
	}
	if req == nil {
		return Result{Kind: KindNone}, nil
	}

	candidates := collectCandidates(req, entry, opts)

	var (
		projectKey string
		hasProject bool
		hasLegacy  bool
		carriers   []string
	)
	for _, cand := range candidates {
		carriers = append(carriers, cand.carrier)
		if !cand.forceLegacy && HasProjectKeyPrefix(cand.value) {
			if hasProject && projectKey != cand.value {
				return Result{}, ErrConflictingCredentials
			}
			projectKey = cand.value
			hasProject = true
			continue
		}
		hasLegacy = true
	}

	if !hasProject {
		if hasLegacy {
			return Result{Kind: KindLegacy, Carriers: carriers}, nil
		}
		return Result{Kind: KindNone}, nil
	}
	if hasLegacy {
		return Result{}, ErrConflictingCredentials
	}
	if !IsProjectKey(projectKey) {
		return Result{}, ErrMalformedProjectKey
	}
	return Result{
		Kind:       KindProjectKey,
		ProjectKey: projectKey,
		Carriers:   carriers,
	}, nil
}

func isAnthropicTokenAuthPath(path string) bool {
	return strings.Contains(path, "/v1/messages") || strings.Contains(path, "/v1/models")
}

func isGeminiTokenAuthPath(path string) bool {
	return path == "/v1/models" ||
		strings.HasPrefix(path, "/v1/models/") ||
		path == "/v1beta/models" ||
		strings.HasPrefix(path, "/v1beta/models/") ||
		path == "/v1beta/openai/models" ||
		strings.HasPrefix(path, "/v1beta/openai/models/")
}

func collectCandidates(req *http.Request, entry EntryPoint, opts ExtractOptions) []credentialCandidate {
	var candidates []credentialCandidate

	var path string
	if req.URL != nil {
		path = req.URL.Path
	}

	// Collect mj-api-secret upfront for all TokenAuth-backed entry points so that
	// the Midjourney placeholder Authorization ("midjourney-proxy") is exempted
	// only when mj-api-secret is actually present, matching middleware/auth.go:565.
	var mjCandidates []credentialCandidate
	if entry != EntryTokenAuthReadOnly {
		for _, raw := range req.Header.Values("mj-api-secret") {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			val := strings.TrimLeft(raw, " \t")
			if idx := strings.IndexAny(val, " \t"); idx >= 0 && strings.EqualFold(val[:idx], "Bearer") {
				val = strings.TrimSpace(val[idx+1:])
			} else {
				val = strings.TrimSpace(val)
			}
			if val != "" {
				mjCandidates = append(mjCandidates, credentialCandidate{
					carrier: "mj-api-secret",
					value:   val,
				})
			}
		}
	}
	hasMJSecret := len(mjCandidates) > 0

	// Authorization header applies to all four entry points.
	// EntryNativeRoute also accepts Vidu's "Authorization: Token <key>" form when
	// "vidu" is in PluginKeys (or when PluginKeys is omitted).
	allowTokenScheme := entry == EntryNativeRoute && (len(opts.PluginKeys) == 0 || slices.Contains(opts.PluginKeys, "vidu"))
	for _, raw := range req.Header.Values("Authorization") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		trimmedLeft := strings.TrimLeft(raw, " \t")
		if idx := strings.IndexAny(trimmedLeft, " \t"); idx >= 0 {
			scheme := trimmedLeft[:idx]
			token := strings.TrimSpace(trimmedLeft[idx+1:])
			if strings.EqualFold(scheme, "Bearer") || (allowTokenScheme && strings.EqualFold(scheme, "Token")) {
				if token == "" || (hasMJSecret && token == "midjourney-proxy") {
					continue
				}
				candidates = append(candidates, credentialCandidate{
					carrier: "authorization",
					value:   token,
				})
				continue
			}
			candidates = append(candidates, credentialCandidate{
				carrier:     "authorization",
				value:       strings.TrimSpace(trimmedLeft),
				forceLegacy: true,
			})
			continue
		}

		trimmed := strings.TrimSpace(trimmedLeft)
		if hasMJSecret && trimmed == "midjourney-proxy" {
			continue
		}
		candidates = append(candidates, credentialCandidate{
			carrier: "authorization",
			value:   trimmed,
		})
	}

	if entry == EntryTokenAuthReadOnly {
		return candidates
	}

	// TokenAuth, NativeRouteCredential (paired with TokenAuth), and
	// TokenOrTaskArtifactAccessAuth (falling through to TokenAuth) accept
	// multi-protocol API key carriers scoped to the host route rules.
	if isAnthropicTokenAuthPath(path) {
		for _, raw := range req.Header.Values("x-api-key") {
			if val := strings.TrimSpace(raw); val != "" {
				candidates = append(candidates, credentialCandidate{
					carrier: "x-api-key",
					value:   val,
				})
			}
		}
	}

	allowGoogleCarrier := isGeminiTokenAuthPath(path) ||
		(entry == EntryNativeRoute && (len(opts.PluginKeys) == 0 || slices.Contains(opts.PluginKeys, "google")))

	if allowGoogleCarrier {
		for _, raw := range req.Header.Values("x-goog-api-key") {
			if val := strings.TrimSpace(raw); val != "" {
				candidates = append(candidates, credentialCandidate{
					carrier: "x-goog-api-key",
					value:   val,
				})
			}
		}
	}

	for _, raw := range req.Header.Values("Sec-WebSocket-Protocol") {
		for part := range strings.SplitSeq(raw, ",") {
			part = strings.TrimSpace(part)
			if key, ok := strings.CutPrefix(part, wsInsecureAPIKeyPrefix); ok {
				if key = strings.TrimSpace(key); key != "" {
					candidates = append(candidates, credentialCandidate{
						carrier: "sec-websocket-protocol",
						value:   key,
					})
				}
			}
		}
	}

	candidates = append(candidates, mjCandidates...)

	hasAccessQuery := false
	if req.URL != nil && req.URL.RawQuery != "" {
		for part := range strings.SplitSeq(req.URL.RawQuery, "&") {
			rawName, rawValue, _ := strings.Cut(part, "=")
			name, err := url.QueryUnescape(rawName)
			if err != nil {
				continue
			}
			switch {
			case allowGoogleCarrier && name == "key":
				val, unescapeErr := url.QueryUnescape(rawValue)
				if unescapeErr != nil {
					if rawValue != "" {
						candidates = append(candidates, credentialCandidate{
							carrier:     "query:key",
							value:       rawValue,
							forceLegacy: true,
						})
					}
					continue
				}
				if val = strings.TrimSpace(val); val != "" {
					candidates = append(candidates, credentialCandidate{
						carrier: "query:key",
						value:   val,
					})
				}
			case entry == EntryTaskArtifactAccess && name == TaskArtifactAccessQueryParam:
				val, unescapeErr := url.QueryUnescape(rawValue)
				if unescapeErr != nil {
					if rawValue != "" {
						hasAccessQuery = true
						candidates = append(candidates, credentialCandidate{
							carrier:     "query:access",
							value:       rawValue,
							forceLegacy: true,
						})
					}
					continue
				}
				if val = strings.TrimSpace(val); val != "" {
					hasAccessQuery = true
					candidates = append(candidates, credentialCandidate{
						carrier:     "query:access",
						value:       val,
						forceLegacy: true,
					})
				}
			}
		}
	}

	if entry == EntryTaskArtifactAccess && opts.ArtifactAccessPresent && !hasAccessQuery {
		candidates = append(candidates, credentialCandidate{
			carrier:     "query:access",
			value:       "redacted",
			forceLegacy: true,
		})
	}

	return candidates
}
