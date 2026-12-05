package maas

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	// AssetStorageBackendLocal identifies the private local filesystem storage backend.
	AssetStorageBackendLocal = "local"

	// DefaultMaxAssetBytes is the default maximum asset object size (25 MiB).
	DefaultMaxAssetBytes int64 = 25 * 1024 * 1024

	// Signed asset token scopes.
	AssetTokenScopeUpload           = "upload"
	AssetTokenScopeDownloadUser     = "download_user"
	AssetTokenScopeDownloadSupplier = "download_supplier"

	// Default signed token TTLs per scope.
	DefaultAssetUploadTokenTTL           = 10 * time.Minute
	DefaultAssetUserDownloadTokenTTL     = 5 * time.Minute
	DefaultAssetSupplierDownloadTokenTTL = 15 * time.Minute

	maxExternalAssetRedirects = 3
	externalAssetFetchTimeout = 30 * time.Second

	assetSigningSecretDomain = "maas:asset-token:v1:"
)

var (
	validAssetTokenScopes = []string{
		AssetTokenScopeUpload,
		AssetTokenScopeDownloadUser,
		AssetTokenScopeDownloadSupplier,
	}

	allowedAssetMimeTypes = map[string]struct{}{
		"image/png":                {},
		"image/jpeg":               {},
		"image/webp":               {},
		"image/gif":                {},
		"audio/mpeg":               {},
		"audio/wav":                {},
		"audio/ogg":                {},
		"audio/webm":               {},
		"audio/mp4":                {},
		"video/mp4":                {},
		"video/webm":               {},
		"application/octet-stream": {},
	}

	ephemeralAssetSecretOnce sync.Once
	ephemeralAssetSecret     []byte

	blockedExternalIPPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("64:ff9b::/96"),
	}
)

func normalizeMimeType(raw string) string {
	v := strings.TrimSpace(raw)
	if before, _, ok := strings.Cut(v, ";"); ok {
		v = strings.TrimSpace(before)
	}
	return strings.ToLower(v)
}

func isAllowedAssetMimeType(mimeType string) bool {
	_, ok := allowedAssetMimeTypes[mimeType]
	return ok
}

// AssetStorage defines the private object storage contract for MaaS media assets.
type AssetStorage interface {
	BackendName() string
	Put(ctx context.Context, key string, r io.Reader, maxBytes int64) (size int64, sha256Hex string, err error)
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

// LocalPrivateAssetStorage persists private media assets on the local filesystem
// with strict path traversal protection and bounded streaming writes.
type LocalPrivateAssetStorage struct {
	baseDir string
}

// NewLocalPrivateAssetStorage creates a LocalPrivateAssetStorage rooted at baseDir.
// If baseDir is empty, it falls back to MAAS_ASSET_STORAGE_DIR or os.TempDir()/new-api-maas-assets.
func NewLocalPrivateAssetStorage(baseDir string) (*LocalPrivateAssetStorage, error) {
	dir := strings.TrimSpace(baseDir)
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv("MAAS_ASSET_STORAGE_DIR"))
	}
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "new-api-maas-assets")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve asset storage directory: %w", err)
	}
	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return nil, fmt.Errorf("create asset storage directory: %w", err)
	}
	return &LocalPrivateAssetStorage{baseDir: absDir}, nil
}

// DefaultAssetStorage returns the default private LocalPrivateAssetStorage instance.
func DefaultAssetStorage() AssetStorage {
	dir := strings.TrimSpace(os.Getenv("MAAS_ASSET_STORAGE_DIR"))
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "new-api-maas-assets")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = filepath.Join(os.TempDir(), "new-api-maas-assets")
	}
	return &LocalPrivateAssetStorage{baseDir: absDir}
}

// BackendName returns the storage backend identifier.
func (s *LocalPrivateAssetStorage) BackendName() string {
	return AssetStorageBackendLocal
}

// resolvePath validates key and returns an absolute path strictly contained within s.baseDir.
func (s *LocalPrivateAssetStorage) resolvePath(key string) (string, error) {
	if s == nil || strings.TrimSpace(s.baseDir) == "" {
		return "", ErrMaaSUnavailable
	}
	if key == "" || strings.ContainsRune(key, '\x00') || strings.ContainsRune(key, '\\') {
		return "", fmt.Errorf("%w: invalid asset storage key", ErrInvalidInput)
	}
	if strings.HasPrefix(key, "/") {
		return "", fmt.Errorf("%w: invalid asset storage key", ErrInvalidInput)
	}
	for segment := range strings.SplitSeq(key, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("%w: invalid asset storage key", ErrInvalidInput)
		}
		for i := range len(segment) {
			if segment[i] < 0x20 || segment[i] == 0x7f {
				return "", fmt.Errorf("%w: invalid asset storage key", ErrInvalidInput)
			}
		}
	}
	cleanSlash := path.Clean(key)
	if cleanSlash == "." || cleanSlash == ".." || strings.HasPrefix(cleanSlash, "../") || strings.HasPrefix(cleanSlash, "/") {
		return "", fmt.Errorf("%w: invalid asset storage key", ErrInvalidInput)
	}

	absBase, err := filepath.Abs(s.baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve asset base dir: %w", err)
	}
	fullPath := filepath.Join(absBase, filepath.FromSlash(cleanSlash))
	rel, err := filepath.Rel(absBase, fullPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: asset storage key escapes base directory", ErrInvalidInput)
	}
	return fullPath, nil
}

// Put streams r to key with a strict upper bound of maxBytes, returning the written byte count and SHA-256 hex digest.
func (s *LocalPrivateAssetStorage) Put(ctx context.Context, key string, r io.Reader, maxBytes int64) (int64, string, error) {
	if ctx != nil && ctx.Err() != nil {
		return 0, "", ctx.Err()
	}
	if r == nil {
		return 0, "", fmt.Errorf("%w: asset body is required", ErrInvalidInput)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxAssetBytes
	}
	fullPath, err := s.resolvePath(key)
	if err != nil {
		return 0, "", err
	}
	parentDir := filepath.Dir(fullPath)
	if err := os.MkdirAll(parentDir, 0o700); err != nil {
		return 0, "", fmt.Errorf("create asset parent directory: %w", err)
	}

	tmpFile, err := os.CreateTemp(parentDir, ".asset-upload-*")
	if err != nil {
		return 0, "", fmt.Errorf("create temporary asset file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	limited := io.LimitReader(r, maxBytes+1)
	written, copyErr := io.Copy(io.MultiWriter(tmpFile, hasher), limited)
	closeErr := tmpFile.Close()
	if copyErr != nil {
		return 0, "", fmt.Errorf("write asset content: %w", copyErr)
	}
	if closeErr != nil {
		return 0, "", fmt.Errorf("close temporary asset file: %w", closeErr)
	}
	if ctx != nil && ctx.Err() != nil {
		return 0, "", ctx.Err()
	}
	if written > maxBytes {
		return 0, "", fmt.Errorf("%w: asset exceeds maximum allowed size of %d bytes", ErrInvalidInput, maxBytes)
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return 0, "", fmt.Errorf("chmod asset file: %w", err)
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		return 0, "", fmt.Errorf("commit asset file: %w", err)
	}
	cleanupTmp = false
	return written, hex.EncodeToString(hasher.Sum(nil)), nil
}

// Open opens a stored asset for reading.
func (s *LocalPrivateAssetStorage) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	fullPath, err := s.resolvePath(key)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("stat asset file: %w", err)
	}
	if info.IsDir() {
		return nil, ErrNotFound
	}
	f, err := os.Open(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("open asset file: %w", err)
	}
	return f, nil
}

// Delete removes a stored asset idempotently (missing files do not return an error).
func (s *LocalPrivateAssetStorage) Delete(ctx context.Context, key string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	fullPath, err := s.resolvePath(key)
	if err != nil {
		return err
	}
	if err := os.Remove(fullPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete asset file: %w", err)
	}
	return nil
}

// Rename atomically moves a stored object from srcKey to dstKey within baseDir.
func (s *LocalPrivateAssetStorage) Rename(ctx context.Context, srcKey, dstKey string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	srcPath, err := s.resolvePath(srcKey)
	if err != nil {
		return err
	}
	dstPath, err := s.resolvePath(dstKey)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return fmt.Errorf("create asset parent directory: %w", err)
	}
	if err := os.Rename(srcPath, dstPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return fmt.Errorf("rename asset file: %w", err)
	}
	return nil
}

// AssetTokenClaims holds the verified payload of a signed short-TTL asset token.
type AssetTokenClaims struct {
	AssetPublicID string `json:"aid"`
	Scope         string `json:"scp"`
	ExpiresAt     int64  `json:"exp"`
	IssuedAt      int64  `json:"iat"`
}

func resolveAssetSigningSecret(override []byte) []byte {
	var raw []byte
	switch {
	case len(override) > 0:
		raw = override
	case strings.TrimSpace(os.Getenv("MAAS_ASSET_SIGNING_SECRET")) != "":
		raw = []byte(strings.TrimSpace(os.Getenv("MAAS_ASSET_SIGNING_SECRET")))
	case strings.TrimSpace(os.Getenv("SESSION_SECRET")) != "":
		raw = []byte(strings.TrimSpace(os.Getenv("SESSION_SECRET")))
	default:
		ephemeralAssetSecretOnce.Do(func() {
			buf := make([]byte, 32)
			if _, err := rand.Read(buf); err != nil {
				panic("failed to generate ephemeral maas asset signing secret: " + err.Error())
			}
			ephemeralAssetSecret = buf
		})
		raw = ephemeralAssetSecret
	}
	h := sha256.New()
	_, _ = h.Write([]byte(assetSigningSecretDomain))
	_, _ = h.Write(raw)
	return h.Sum(nil)
}

// DefaultAssetTokenTTL returns the default TTL for a given asset token scope.
func DefaultAssetTokenTTL(scope string) (time.Duration, error) {
	switch scope {
	case AssetTokenScopeUpload:
		return DefaultAssetUploadTokenTTL, nil
	case AssetTokenScopeDownloadUser:
		return DefaultAssetUserDownloadTokenTTL, nil
	case AssetTokenScopeDownloadSupplier:
		return DefaultAssetSupplierDownloadTokenTTL, nil
	default:
		return 0, fmt.Errorf("%w: unsupported asset token scope %q", ErrInvalidInput, scope)
	}
}

// SignAssetToken generates an HMAC-SHA256 signed short-TTL token scoped to assetPublicID and scope.
// If secret is empty, the configured MAAS_ASSET_SIGNING_SECRET (or ephemeral fallback) is used.
func SignAssetToken(assetPublicID, scope string, issuedAt, expiresAt int64, secret []byte) (string, error) {
	if strings.TrimSpace(assetPublicID) == "" {
		return "", fmt.Errorf("%w: asset_public_id is required", ErrInvalidInput)
	}
	if !slices.Contains(validAssetTokenScopes, scope) {
		return "", fmt.Errorf("%w: invalid asset token scope", ErrInvalidInput)
	}
	if expiresAt <= issuedAt {
		return "", fmt.Errorf("%w: token expiry must be after issued_at", ErrInvalidInput)
	}
	payload, err := common.Marshal(AssetTokenClaims{
		AssetPublicID: assetPublicID,
		Scope:         scope,
		ExpiresAt:     expiresAt,
		IssuedAt:      issuedAt,
	})
	if err != nil {
		return "", fmt.Errorf("marshal asset token claims: %w", err)
	}
	encodedPayload := base64.RawURLEncoding.EncodeToString(payload)
	key := resolveAssetSigningSecret(secret)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(encodedPayload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encodedPayload + "." + sig, nil
}

// VerifyAssetToken verifies an HMAC-SHA256 asset token against expectedAssetPublicID, expectedScope, and now (Unix seconds).
// If expectedScope is empty, any valid scope in validAssetTokenScopes is accepted and returned in claims.Scope.
func VerifyAssetToken(token, expectedAssetPublicID, expectedScope string, now int64, secret []byte) (*AssetTokenClaims, error) {
	encodedPayload, encodedSig, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok || encodedPayload == "" || encodedSig == "" || strings.ContainsRune(encodedSig, '.') {
		return nil, fmt.Errorf("%w: malformed asset token", ErrUnauthorized)
	}
	sig, err := base64.RawURLEncoding.DecodeString(encodedSig)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid asset token signature encoding", ErrUnauthorized)
	}
	key := resolveAssetSigningSecret(secret)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(encodedPayload))
	expectedSig := mac.Sum(nil)
	if !hmac.Equal(sig, expectedSig) {
		return nil, fmt.Errorf("%w: invalid asset token signature", ErrUnauthorized)
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid asset token payload", ErrUnauthorized)
	}
	var claims AssetTokenClaims
	if err := common.Unmarshal(rawPayload, &claims); err != nil {
		return nil, fmt.Errorf("%w: corrupt asset token payload", ErrUnauthorized)
	}
	if claims.AssetPublicID == "" || claims.AssetPublicID != expectedAssetPublicID {
		return nil, fmt.Errorf("%w: asset token subject mismatch", ErrUnauthorized)
	}
	if !slices.Contains(validAssetTokenScopes, claims.Scope) {
		return nil, fmt.Errorf("%w: invalid asset token scope", ErrUnauthorized)
	}
	if expectedScope != "" && claims.Scope != expectedScope {
		return nil, fmt.Errorf("%w: asset token scope mismatch", ErrUnauthorized)
	}
	if now >= claims.ExpiresAt {
		return nil, fmt.Errorf("%w: asset token expired", ErrUnauthorized)
	}
	return &claims, nil
}

// TransferExternalURLResult holds metadata from a bounded external URL transfer.
type TransferExternalURLResult struct {
	SizeBytes int64
	SHA256    string
	MimeType  string
}

func isExternalAssetFetchEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("MAAS_ALLOW_EXTERNAL_ASSET_FETCH")), "true")
}

func validateExternalAssetURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("%w: invalid external asset URL", ErrInvalidInput)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: external asset URL must use http or https", ErrInvalidInput)
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: external asset URL missing host", ErrInvalidInput)
	}
	return u, nil
}

func isBlockedExternalIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return true
	}
	for _, prefix := range blockedExternalIPPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// TransferExternalURL downloads an external http/https asset into storage under storageKey.
// Disabled by default unless MAAS_ALLOW_EXTERNAL_ASSET_FETCH=true.
// Enforces http/https, blocks loopback/private/link-local IPs (including on redirects),
// allows at most 3 redirects, and bounds the stream to maxBytes (default 25 MiB).
func TransferExternalURL(ctx context.Context, storage AssetStorage, storageKey, rawURL string, maxBytes int64) (*TransferExternalURLResult, error) {
	if !isExternalAssetFetchEnabled() {
		return nil, fmt.Errorf("%w: external asset fetch is disabled", ErrForbidden)
	}
	if storage == nil {
		return nil, ErrMaaSUnavailable
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxAssetBytes
	}
	if maxBytes > DefaultMaxAssetBytes {
		maxBytes = DefaultMaxAssetBytes
	}
	parsedURL, err := validateExternalAssetURL(rawURL)
	if err != nil {
		return nil, err
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(dialCtx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid target address", ErrInvalidInput)
			}
			ips, err := net.DefaultResolver.LookupIPAddr(dialCtx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve external asset host: %w", err)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("%w: external asset host resolved to no addresses", ErrInvalidInput)
			}
			for _, ipAddr := range ips {
				if isBlockedExternalIP(ipAddr.IP) {
					return nil, fmt.Errorf("%w: external asset host resolves to blocked IP", ErrForbidden)
				}
			}
			// Dial the first validated IP directly to prevent DNS rebinding.
			return dialer.DialContext(dialCtx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   externalAssetFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxExternalAssetRedirects {
				return fmt.Errorf("%w: external asset URL exceeded max redirects (%d)", ErrInvalidInput, maxExternalAssetRedirects)
			}
			if _, err := validateExternalAssetURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build external asset request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, fmt.Errorf("%w: external asset fetch returned status %d", ErrMaaSUnavailable, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: external asset fetch returned status %d", ErrInvalidInput, resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, fmt.Errorf("%w: external asset exceeds maximum allowed size of %d bytes", ErrInvalidInput, maxBytes)
	}

	mimeType := normalizeMimeType(resp.Header.Get("Content-Type"))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	if !isAllowedAssetMimeType(mimeType) {
		return nil, fmt.Errorf("%w: unsupported external asset mime_type %q", ErrInvalidInput, mimeType)
	}

	size, digest, err := storage.Put(ctx, storageKey, resp.Body, maxBytes)
	if err != nil {
		return nil, err
	}
	return &TransferExternalURLResult{
		SizeBytes: size,
		SHA256:    digest,
		MimeType:  mimeType,
	}, nil
}
