package system_setting

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const DefaultOAuth2ServerClientsJSON = `[{"client_id":"opencode","name":"OpenCode","public":true,"redirect_uris":["http://127.0.0.1/callback","http://localhost/callback","http://[::1]/callback"],"loopback_any_port":true,"scopes":["openid","profile","email"]}]`

type OAuth2ServerClient struct {
	ClientID        string   `json:"client_id"`
	Name            string   `json:"name"`
	Public          bool     `json:"public"`
	RedirectURIs    []string `json:"redirect_uris"`
	LoopbackAnyPort bool     `json:"loopback_any_port"`
	Scopes          []string `json:"scopes"`
}

type OAuth2ServerSettings struct {
	Issuer                 string `json:"issuer"`
	DefaultTokenExpireDays int    `json:"default_token_expire_days"`
	AllowNeverExpire       bool   `json:"allow_never_expire"`
	Clients                string `json:"clients"`
}

var defaultOAuth2ServerSettings = OAuth2ServerSettings{
	Issuer:                 "",
	DefaultTokenExpireDays: 30,
	AllowNeverExpire:       true,
	Clients:                DefaultOAuth2ServerClientsJSON,
}

func init() {
	config.GlobalConfig.Register("oauth2_server", &defaultOAuth2ServerSettings)
}

// Saved values are written under OptionMapRWMutex by the option update path.
func GetOAuth2ServerSettings() OAuth2ServerSettings {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return defaultOAuth2ServerSettings
}

func GetServerAddress() string {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return ServerAddress
}

func ResolveOAuth2Issuer(raw string) (string, error) {
	issuer := strings.TrimRight(strings.TrimSpace(raw), "/")
	if issuer == "" {
		issuer = strings.TrimRight(strings.TrimSpace(GetServerAddress()), "/")
	}
	if issuer == "" {
		return "", common.NewMessage("OAuth2 issuer URL is required")
	}
	if strings.ContainsAny(issuer, "?#") {
		return "", common.NewMessage("OAuth2 issuer URL is invalid")
	}
	parsed, err := url.Parse(issuer)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", common.NewMessage("OAuth2 issuer URL is invalid")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", common.NewMessage("OAuth2 issuer URL must not contain a path")
	}
	port := parsed.Port()
	if port != "" {
		if !validOAuth2Port(port) {
			return "", common.NewMessage("OAuth2 issuer URL is invalid")
		}
	} else if strings.HasSuffix(parsed.Host, ":") {
		return "", common.NewMessage("OAuth2 issuer URL is invalid")
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if strings.Contains(host, "*") {
		return "", common.NewMessage("OAuth2 issuer URL is invalid")
	}
	if scheme == "http" {
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return "", common.NewMessage("OAuth2 issuer URL must use HTTPS unless it points to localhost")
		}
	} else if scheme != "https" {
		return "", common.NewMessage("OAuth2 issuer URL must use HTTPS unless it points to localhost")
	}
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	var authority string
	switch {
	case port != "":
		authority = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		authority = "[" + host + "]"
	default:
		authority = host
	}
	return scheme + "://" + authority, nil
}

func ValidateOAuth2ClientsJSON(raw string) ([]OAuth2ServerClient, error) {
	var clients []OAuth2ServerClient
	if err := common.UnmarshalJsonStr(raw, &clients); err != nil || strings.TrimSpace(raw) == "null" {
		return nil, common.NewMessage("OAuth2 clients must be a valid JSON array")
	}
	if clients == nil {
		clients = []OAuth2ServerClient{}
	}
	seen := make(map[string]struct{}, len(clients))
	for i := range clients {
		client := &clients[i]
		if !validOAuth2ClientID(client.ClientID) {
			return nil, common.NewMessage("OAuth2 client ID must be 1 to 64 ASCII letters, digits, hyphens, underscores, or dots")
		}
		if _, exists := seen[client.ClientID]; exists {
			return nil, common.NewMessage("OAuth2 client IDs must be unique")
		}
		seen[client.ClientID] = struct{}{}
		client.Name = strings.TrimSpace(client.Name)
		if nameLen := utf8.RuneCountInString(client.Name); nameLen < 1 || nameLen > 64 {
			return nil, common.NewMessage("OAuth2 client name must be 1 to 64 characters")
		}
		if !client.Public {
			return nil, common.NewMessage("Only public OAuth2 clients are supported")
		}
		if len(client.RedirectURIs) == 0 {
			return nil, common.NewMessage("OAuth2 client must include at least one redirect URI")
		}
		for uriIndex, rawURI := range client.RedirectURIs {
			if strings.Contains(rawURI, "*") {
				return nil, common.NewMessage("OAuth2 redirect URI must not contain wildcards")
			}
			parsed, err := url.Parse(rawURI)
			if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" || parsed.Fragment != "" {
				return nil, common.NewMessage("OAuth2 redirect URI is invalid")
			}
			if port := parsed.Port(); port != "" {
				if !validOAuth2Port(port) {
					return nil, common.NewMessage("OAuth2 redirect URI port is invalid")
				}
			} else if strings.HasSuffix(parsed.Host, ":") {
				return nil, common.NewMessage("OAuth2 redirect URI is invalid")
			}
			scheme := strings.ToLower(parsed.Scheme)
			host := strings.ToLower(parsed.Hostname())
			loopbackHost := host == "127.0.0.1" || host == "localhost" || host == "::1"
			if client.LoopbackAnyPort {
				if scheme != "http" || !loopbackHost {
					return nil, common.NewMessage("Loopback OAuth2 redirect URIs must use http on localhost, 127.0.0.1, or [::1]")
				}
			} else if scheme != "https" && !(scheme == "http" && loopbackHost) {
				return nil, common.NewMessage("OAuth2 redirect URIs must use HTTPS, or HTTP for loopback addresses")
			}
			client.RedirectURIs[uriIndex] = rawURI
		}
		if len(client.Scopes) == 0 {
			return nil, common.NewMessage("OAuth2 client must include at least one scope")
		}
		for scopeIndex, rawScope := range client.Scopes {
			scope := strings.TrimSpace(rawScope)
			if scope == "" || strings.IndexFunc(scope, unicode.IsSpace) >= 0 {
				return nil, common.NewMessage("OAuth2 client scopes must be non-empty strings without whitespace")
			}
			client.Scopes[scopeIndex] = scope
		}
	}
	return clients, nil
}

func validOAuth2ClientID(clientID string) bool {
	if len(clientID) < 1 || len(clientID) > 64 {
		return false
	}
	for i := range len(clientID) {
		c := clientID[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func validOAuth2Port(port string) bool {
	if port == "" {
		return false
	}
	for i := range len(port) {
		if port[i] < '0' || port[i] > '9' {
			return false
		}
	}
	value, err := strconv.Atoi(port)
	return err == nil && value >= 1 && value <= 65535
}
