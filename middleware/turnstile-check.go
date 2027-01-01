package middleware

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

var turnstileClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func TurnstileCheck() gin.HandlerFunc {
	return func(c *gin.Context) {
		common.OptionMapRWMutex.RLock()
		provider, cfg := common.BotProtectionLocked()
		enabled, secret := common.TurnstileCheckEnabled, common.TurnstileSecretKey
		common.OptionMapRWMutex.RUnlock()
		if !enabled {
			c.Next()
			return
		}
		token := strings.TrimSpace(c.Query("turnstile"))
		if provider == "cap" {
			if !verifyCap(c, cfg, token) {
				common.ApiErrorT(c, "Cap verification failed. Please try again.")
				c.Abort()
				return
			}
			c.Next()
			return
		}
		if token == "" {
			common.ApiErrorT(c, "Turnstile token is empty")
			c.Abort()
			return
		}
		if provider != "turnstile" || !verifyTurnstile(c, secret, token) {
			common.ApiErrorT(c, "Turnstile verification failed, please refresh and try again!")
			c.Abort()
			return
		}
		c.Next()
	}
}

func verifyTurnstile(c *gin.Context, secret, token string) bool {
	if strings.TrimSpace(secret) == "" || len(token) > 2048 {
		return false
	}
	form := url.Values{
		"secret":   {secret},
		"response": {token},
		"remoteip": {c.ClientIP()},
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost,
		"https://challenges.cloudflare.com/turnstile/v0/siteverify", strings.NewReader(form.Encode()))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return verifyBotResponse(turnstileClient, req)
}

func capDialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return errors.New("invalid Cap destination")
	}
	fetchSetting := system_setting.GetFetchSetting()
	if fetchSetting != nil && (!fetchSetting.EnableSSRFProtection || fetchSetting.AllowPrivateIp) {
		return nil
	}
	if !ip.IsGlobalUnicast() || !(&common.SSRFProtection{}).IsIPAccessAllowed(ip) {
		return errors.New("invalid Cap destination")
	}
	return nil
}

// Check the actual dial address to prevent DNS rebinding and do not follow
// redirects so the site secret is never forwarded to another host.
var capClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: turnstileClient.CheckRedirect,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
			Control:   capDialControl,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
}

func verifyCap(c *gin.Context, cfg common.CapConfig, token string) bool {
	if cfg.Endpoint == "" || cfg.Secret == "" || token == "" || len(token) > 4096 {
		return false
	}
	body, err := common.Marshal(map[string]string{"secret": cfg.Secret, "response": token})
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, cfg.Endpoint+"siteverify", bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	return verifyBotResponse(capClient, req)
}

func verifyBotResponse(client *http.Client, req *http.Request) bool {
	resp, err := client.Do(req)
	if err != nil {
		common.SysError(common.LogText("Bot verification request failed: %s", err.Error()))
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		common.SysError(common.LogText("Bot verification returned HTTP %d", resp.StatusCode))
		return false
	}
	var result struct {
		Success bool `json:"success"`
	}
	return common.DecodeJsonBody(io.LimitReader(resp.Body, 64<<10), &result) == nil && result.Success
}
