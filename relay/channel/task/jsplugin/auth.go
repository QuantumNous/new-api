package jsplugin

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	vertexcore "github.com/QuantumNous/new-api/relay/channel/vertex"
)

type cachedAuth struct {
	header, projectID string
	expiresAt         time.Time
}

// The build and usage hooks of one estimate must see the same token, even
// if another request replaces the cache entry while the estimate runs.
type estimateAuth struct {
	key, proxy string
	entry      cachedAuth
}

func (entry cachedAuth) hookFields() map[string]any {
	return map[string]any{"authHeader": entry.header, "projectId": entry.projectID}
}

var pluginAuthCache sync.Map
var acquireAccessToken = vertexcore.AcquireAccessToken

func staticTaskAuth(meta pluginruntime.AuthMeta) bool {
	typeName := strings.TrimSpace(meta.Type)
	return typeName == "" || typeName == "none" || typeName == "api_key"
}

func lookupAuth(apiKey, proxy string) (cachedAuth, bool) {
	value, _ := pluginAuthCache.Load(apiKey + "\x00" + proxy)
	entry, ok := value.(cachedAuth)
	return entry, ok && time.Now().Before(entry.expiresAt)
}

func resolveAuth(meta pluginruntime.AuthMeta, apiKey, proxy string) (map[string]any, error) {
	if staticTaskAuth(meta) {
		return map[string]any{"authHeader": apiKey}, nil
	}
	if entry, ok := lookupAuth(apiKey, proxy); ok {
		return entry.hookFields(), nil
	}
	var credentials vertexcore.Credentials
	if err := common.Unmarshal([]byte(apiKey), &credentials); err != nil {
		return nil, fmt.Errorf("decode oauth2_jwt credentials: %w", err)
	}
	token, err := acquireAccessToken(credentials, proxy)
	if err != nil {
		return nil, err
	}
	entry := cachedAuth{header: "Bearer " + token, projectID: credentials.ProjectID, expiresAt: time.Now().Add(25 * time.Minute)}
	pluginAuthCache.Store(apiKey+"\x00"+proxy, entry)
	return entry.hookFields(), nil
}
