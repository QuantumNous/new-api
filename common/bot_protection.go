package common

import (
	"net"
	"net/url"
	"strings"
)

// Store the endpoint and its credential as a single, write-only option.
// An endpoint change must never forward a previously stored secret.
type CapConfig struct {
	Endpoint string `json:"endpoint"`
	Secret   string `json:"secret"`
}

func ParseCapConfig(raw string) (CapConfig, bool) {
	var cfg CapConfig
	if UnmarshalJsonStr(raw, &cfg) != nil {
		return CapConfig{}, false
	}
	cfg.Secret = strings.TrimSpace(cfg.Secret)
	u, err := url.Parse(strings.TrimSpace(cfg.Endpoint))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || cfg.Secret == "" ||
		strings.ContainsAny(u.Path, "\\?#") || strings.Contains(u.Path, "//") {
		return CapConfig{}, false
	}
	trimmedPath := strings.Trim(u.Path, "/")
	if trimmedPath == "" {
		return CapConfig{}, false
	}
	for segment := range strings.SplitSeq(trimmedPath, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return CapConfig{}, false
		}
	}
	if strings.EqualFold(trimmedPath, "siteverify") || strings.HasSuffix(strings.ToLower(trimmedPath), "/siteverify") {
		return CapConfig{}, false
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && (!ip.IsGlobalUnicast() || isPrivateIP(ip)) {
		return CapConfig{}, false
	}
	cfg.Endpoint = strings.TrimRight(u.String(), "/") + "/"
	return cfg, true
}

// BotProtectionLocked requires OptionMapRWMutex for reading.
func BotProtectionLocked() (string, CapConfig) {
	provider := OptionMap["BotProtectionProvider"]
	if provider == "" {
		provider = "turnstile"
	}
	cfg, _ := ParseCapConfig(OptionMap["CapConfigSecret"])
	return provider, cfg
}
