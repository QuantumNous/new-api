package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
)

func IsOAuth2AuthorizePath(path string) bool {
	return strings.EqualFold(strings.TrimRight(path, "/"), "/oauth2/authorize")
}

func DisableCache() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store, no-cache, must-revalidate, private, max-age=0")
		c.Header("Pragma", "no-cache")
		c.Header("Expires", "0")
		c.Next()
	}
}

func SetOAuth2SecurityHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Content-Security-Policy", "frame-ancestors 'none'")
	c.Header("X-Content-Type-Options", "nosniff")
}

func OAuth2SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		SetOAuth2SecurityHeaders(c)
		c.Next()
	}
}
