package router

import (
	"net/http"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func SetOAuth2Router(router *gin.Engine) {
	group := router.Group("")
	group.Use(middleware.OAuth2SecurityHeaders())
	group.GET("/.well-known/oauth-authorization-server", controller.OAuth2ServerMetadata)
	group.GET("/.well-known/openid-configuration", func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	})
	group.POST("/oauth2/token", middleware.CriticalRateLimit(), middleware.AnonymousRequestBodyLimit(), controller.OAuth2ServerToken)
}
