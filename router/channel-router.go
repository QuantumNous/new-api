package router

import (
	"net/http"
	"path"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

type permissionRoute struct {
	method     string
	path       string
	permission authz.Permission
	handler    gin.HandlerFunc
}

// handlePermissionRoute registers a Casbin-guarded route and declares the same
// permission as the access token scope that route requires.
func handlePermissionRoute(group *gin.RouterGroup, method, relativePath string, permission authz.Permission, handlers ...gin.HandlerFunc) {
	middleware.DeclareAccessTokenPermissionRoute(method, joinPaths(group.BasePath(), relativePath), permission)
	group.Handle(method, relativePath, append([]gin.HandlerFunc{middleware.RequirePermission(permission)}, handlers...)...)
}

// joinPaths matches gin's route path joining, which keeps a trailing slash
// from the relative path, so declared keys equal c.FullPath().
func joinPaths(absolutePath, relativePath string) string {
	if relativePath == "" {
		return absolutePath
	}
	finalPath := path.Join(absolutePath, relativePath)
	if relativePath[len(relativePath)-1] == '/' && finalPath[len(finalPath)-1] != '/' {
		return finalPath + "/"
	}
	return finalPath
}

func registerChannelRoutes(apiRouter *gin.RouterGroup) {
	channelRoute := apiRouter.Group("/channel")
	vendorRoutes := map[string]bool{}
	for _, route := range channelPermissionRoutes {
		if _, ok := vendorChannelHandlers[route.method+" "+route.path]; ok {
			vendorRoutes[route.method+" "+joinPaths(channelRoute.BasePath(), route.path)] = true
		}
	}
	channelRoute.Use(middleware.AdminOrVendorAuth(vendorRoutes))

	channelRoute.POST("/:id/key",
		middleware.RootAuth(),
		middleware.CriticalRateLimit(),
		middleware.DisableCache(),
		middleware.SecureVerificationRequired(),
		controller.GetChannelKey,
	)

	for _, route := range channelPermissionRoutes {
		vendorHandler, ok := vendorChannelHandlers[route.method+" "+route.path]
		if !ok {
			handlePermissionRoute(channelRoute, route.method, route.path, route.permission, route.handler)
			continue
		}
		middleware.DeclareAccessTokenPermissionRoute(route.method, joinPaths(channelRoute.BasePath(), route.path), route.permission)
		adminHandler := route.handler
		channelRoute.Handle(route.method, route.path, middleware.RequirePermissionOrVendor(route.permission), func(c *gin.Context) {
			if middleware.IsVendorRequest(c) {
				vendorHandler(c)
				return
			}
			adminHandler(c)
		})
	}
}

// vendorChannelHandlers lists, by "METHOD path" of channelPermissionRoutes,
// the only channel routes a vendor may call and the handler that serves the
// vendor there. Admins keep the route's own handler. Every other channel route
// answers a vendor with 403.
var vendorChannelHandlers = map[string]gin.HandlerFunc{
	"GET /":              controller.VendorListChannels,
	"GET /search":        controller.VendorSearchChannels,
	"GET /:id":           controller.VendorGetChannel,
	"POST /":             controller.VendorAddChannel,
	"PUT /":              controller.VendorUpdateChannel,
	"DELETE /:id":        controller.VendorDeleteChannel,
	"POST /batch":        controller.VendorDeleteChannelBatch,
	"POST /status/batch": controller.VendorBatchUpdateChannelStatus,
	"POST /:id/status":   controller.VendorUpdateChannelStatus,
	"POST /tag/disabled": controller.VendorDisableTagChannels,
	"POST /tag/enabled":  controller.VendorEnableTagChannels,
	"PUT /tag":           controller.VendorEditTagChannels,
}

// registerSupplierRoutes serves a vendor its supplier summary, the models a
// key may declare, quota groups, pool request logs and pool usage, and admins the supplier pool: suppliers,
// their vendor accounts, pool_model_map, every supplier's quota groups, keys,
// pool request logs and pool usage.
func registerSupplierRoutes(apiRouter *gin.RouterGroup) {
	supplierRoute := apiRouter.Group("/supplier")
	supplierRoute.Use(middleware.UserAuth(), middleware.DisableCache())
	handlePermissionRoute(supplierRoute, http.MethodGet, "/summary", authz.VendorChannelManage, middleware.RequireVendorSupplier(), controller.GetSupplierSummary)
	handlePermissionRoute(supplierRoute, http.MethodGet, "/models", authz.VendorChannelManage, middleware.RequireVendorSupplier(), controller.VendorListPoolModels)
	handlePermissionRoute(supplierRoute, http.MethodGet, "/logs", authz.VendorChannelManage, middleware.RequireVendorSupplier(), controller.VendorListPoolRequestLogs)
	handlePermissionRoute(supplierRoute, http.MethodGet, "/logs/stat", authz.VendorChannelManage, middleware.RequireVendorSupplier(), controller.VendorStatPoolRequestLogs)
	handlePermissionRoute(supplierRoute, http.MethodGet, "/usage", authz.VendorChannelManage, middleware.RequireVendorSupplier(), controller.VendorListPoolUsage)
	handlePermissionRoute(supplierRoute, http.MethodGet, "/usage/export", authz.VendorChannelManage, middleware.RequireVendorSupplier(), controller.VendorExportPoolUsage)
	for _, route := range []struct {
		method, path string
		handler      gin.HandlerFunc
	}{
		{http.MethodGet, "/quota_groups", controller.VendorListQuotaGroups},
		{http.MethodPost, "/quota_groups", controller.VendorCreateQuotaGroup},
		{http.MethodGet, "/quota_groups/:id", controller.VendorGetQuotaGroup},
		{http.MethodPut, "/quota_groups/:id", controller.VendorUpdateQuotaGroup},
		{http.MethodDelete, "/quota_groups/:id", controller.VendorDeleteQuotaGroup},
		{http.MethodPost, "/quota_groups/:id/keys", controller.VendorAssignQuotaGroupKeys},
	} {
		handlePermissionRoute(supplierRoute, route.method, route.path, authz.VendorChannelManage, middleware.RequireVendorSupplier(), route.handler)
	}

	poolRoute := apiRouter.Group("/pool")
	poolRoute.Use(middleware.AdminAuth(), middleware.DisableCache())
	handlePermissionRoute(poolRoute, http.MethodGet, "/suppliers", authz.ChannelRead, controller.ListPoolSuppliers)
	handlePermissionRoute(poolRoute, http.MethodGet, "/keys", authz.ChannelRead, controller.AdminListPoolKeys)
	handlePermissionRoute(poolRoute, http.MethodGet, "/logs", authz.ChannelRead, controller.AdminListPoolRequestLogs)
	handlePermissionRoute(poolRoute, http.MethodGet, "/logs/stat", authz.ChannelRead, controller.AdminStatPoolRequestLogs)
	handlePermissionRoute(poolRoute, http.MethodGet, "/usage", authz.ChannelRead, controller.AdminListPoolUsage)
	handlePermissionRoute(poolRoute, http.MethodGet, "/usage/export", authz.ChannelRead, controller.AdminExportPoolUsage)
	handlePermissionRoute(poolRoute, http.MethodPost, "/suppliers", authz.ChannelSensitiveWrite, controller.CreatePoolSupplier)
	handlePermissionRoute(poolRoute, http.MethodPut, "/suppliers/:id", authz.ChannelSensitiveWrite, controller.UpdatePoolSupplier)
	handlePermissionRoute(poolRoute, http.MethodPost, "/supplier_users", authz.ChannelSensitiveWrite, middleware.RootAuth(), controller.BindPoolSupplierUser)
	handlePermissionRoute(poolRoute, http.MethodGet, "/model_map", authz.ChannelRead, controller.ListPoolModelMaps)
	handlePermissionRoute(poolRoute, http.MethodPost, "/model_map", authz.ChannelSensitiveWrite, controller.CreatePoolModelMap)
	handlePermissionRoute(poolRoute, http.MethodPut, "/model_map/:id", authz.ChannelSensitiveWrite, controller.UpdatePoolModelMap)
	handlePermissionRoute(poolRoute, http.MethodDelete, "/model_map/:id", authz.ChannelSensitiveWrite, controller.DeletePoolModelMap)
	handlePermissionRoute(poolRoute, http.MethodGet, "/quota_groups", authz.ChannelRead, controller.AdminListQuotaGroups)
	handlePermissionRoute(poolRoute, http.MethodPost, "/quota_groups", authz.ChannelSensitiveWrite, controller.AdminCreateQuotaGroup)
	handlePermissionRoute(poolRoute, http.MethodGet, "/quota_groups/:id", authz.ChannelRead, controller.AdminGetQuotaGroup)
	handlePermissionRoute(poolRoute, http.MethodPut, "/quota_groups/:id", authz.ChannelSensitiveWrite, controller.AdminUpdateQuotaGroup)
	handlePermissionRoute(poolRoute, http.MethodDelete, "/quota_groups/:id", authz.ChannelSensitiveWrite, controller.AdminDeleteQuotaGroup)
	handlePermissionRoute(poolRoute, http.MethodPost, "/quota_groups/:id/keys", authz.ChannelSensitiveWrite, controller.AdminAssignQuotaGroupKeys)
}

var channelPermissionRoutes = []permissionRoute{
	{method: http.MethodGet, path: "/priority/order", permission: authz.ChannelRead, handler: controller.GetChannelPriorityOrder},
	{method: http.MethodPost, path: "/priority/reorder", permission: authz.ChannelWrite, handler: controller.ReorderChannelPriority},
	{method: http.MethodGet, path: "/", permission: authz.ChannelRead, handler: controller.GetAllChannels},
	{method: http.MethodGet, path: "/search", permission: authz.ChannelRead, handler: controller.SearchChannels},
	{method: http.MethodGet, path: "/models", permission: authz.ChannelRead, handler: controller.ChannelListModels},
	{method: http.MethodGet, path: "/default_base_urls", permission: authz.ChannelRead, handler: controller.GetChannelDefaultBaseURLs},
	{method: http.MethodGet, path: "/models_enabled", permission: authz.ChannelRead, handler: controller.EnabledListModels},
	{method: http.MethodGet, path: "/ops", permission: authz.ChannelRead, handler: controller.GetChannelOps},
	{method: http.MethodGet, path: "/:id", permission: authz.ChannelRead, handler: controller.GetChannel},
	{method: http.MethodGet, path: "/test", permission: authz.ChannelOperate, handler: controller.TestAllChannels},
	{method: http.MethodGet, path: "/test/:id", permission: authz.ChannelOperate, handler: controller.TestChannel},
	{method: http.MethodGet, path: "/update_balance", permission: authz.ChannelOperate, handler: controller.UpdateAllChannelsBalance},
	{method: http.MethodGet, path: "/update_balance/:id", permission: authz.ChannelOperate, handler: controller.UpdateChannelBalance},
	{method: http.MethodGet, path: "/update_balance/task/:task_id", permission: authz.ChannelOperate, handler: controller.GetChannelBalanceTask},
	{method: http.MethodPost, path: "/", permission: authz.ChannelSensitiveWrite, handler: controller.AdminAddChannel},
	{method: http.MethodPut, path: "/", permission: authz.ChannelWrite, handler: controller.AdminUpdateChannel},
	{method: http.MethodPost, path: "/status/batch", permission: authz.ChannelOperate, handler: controller.BatchUpdateChannelStatus},
	{method: http.MethodPost, path: "/:id/status", permission: authz.ChannelOperate, handler: controller.UpdateChannelStatus},
	{method: http.MethodDelete, path: "/disabled", permission: authz.ChannelSensitiveWrite, handler: controller.DeleteDisabledChannel},
	{method: http.MethodPost, path: "/tag/disabled", permission: authz.ChannelOperate, handler: controller.DisableTagChannels},
	{method: http.MethodPost, path: "/tag/enabled", permission: authz.ChannelOperate, handler: controller.EnableTagChannels},
	{method: http.MethodPut, path: "/tag", permission: authz.ChannelWrite, handler: controller.EditTagChannels},
	{method: http.MethodDelete, path: "/:id", permission: authz.ChannelSensitiveWrite, handler: controller.AdminDeleteChannel},
	{method: http.MethodPost, path: "/batch", permission: authz.ChannelSensitiveWrite, handler: controller.AdminDeleteChannelBatch},
	{method: http.MethodPost, path: "/fix", permission: authz.ChannelOperate, handler: controller.FixChannelsAbilities},
	{method: http.MethodGet, path: "/fetch_models/:id", permission: authz.ChannelOperate, handler: controller.FetchUpstreamModels},
	{method: http.MethodGet, path: "/:id/vllm/status", permission: authz.ChannelRead, handler: controller.GetVLLMChannelStatus},
	{method: http.MethodGet, path: "/:id/sglang/status", permission: authz.ChannelRead, handler: controller.GetSGLangChannelStatus},
	{method: http.MethodPost, path: "/fetch_models", permission: authz.ChannelSensitiveWrite, handler: controller.FetchModels},
	{method: http.MethodPost, path: "/:id/codex/refresh", permission: authz.ChannelSensitiveWrite, handler: controller.RefreshCodexChannelCredential},
	{method: http.MethodPost, path: "/:id/plugin_login", permission: authz.ChannelSensitiveWrite, handler: controller.StartPluginLogin},
	{method: http.MethodPost, path: "/:id/plugin_login/continue", permission: authz.ChannelSensitiveWrite, handler: controller.ContinuePluginLogin},
	{method: http.MethodPost, path: "/plugin_login/callback", permission: authz.ChannelSensitiveWrite, handler: controller.CompletePluginLoginCallback},
	{method: http.MethodGet, path: "/:id/plugin_credentials", permission: authz.ChannelRead, handler: controller.GetPluginCredentials},
	{method: http.MethodGet, path: "/:id/codex/usage", permission: authz.ChannelRead, handler: controller.GetCodexChannelUsage},
	{method: http.MethodGet, path: "/:id/codex/usage/reset-credits", permission: authz.ChannelRead, handler: controller.GetCodexChannelRateLimitResetCredits},
	{method: http.MethodPost, path: "/:id/codex/usage/reset", permission: authz.ChannelOperate, handler: controller.ResetCodexChannelUsage},
	{method: http.MethodPost, path: "/ollama/pull", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaPullModel},
	{method: http.MethodPost, path: "/ollama/pull/stream", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaPullModelStream},
	{method: http.MethodDelete, path: "/ollama/delete", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaDeleteModel},
	{method: http.MethodGet, path: "/ollama/version/:id", permission: authz.ChannelSensitiveWrite, handler: controller.OllamaVersion},
	{method: http.MethodPost, path: "/batch/tag", permission: authz.ChannelWrite, handler: controller.BatchSetChannelTag},
	{method: http.MethodGet, path: "/tag/models", permission: authz.ChannelRead, handler: controller.GetTagModels},
	{method: http.MethodPost, path: "/copy/:id", permission: authz.ChannelSensitiveWrite, handler: controller.CopyChannel},
	{method: http.MethodPost, path: "/multi_key/manage", permission: authz.ChannelOperate, handler: controller.ManageMultiKeys},
	{method: http.MethodPost, path: "/upstream_updates/apply", permission: authz.ChannelWrite, handler: controller.ApplyChannelUpstreamModelUpdates},
	{method: http.MethodPost, path: "/upstream_updates/apply_all", permission: authz.ChannelWrite, handler: controller.ApplyAllChannelUpstreamModelUpdates},
	{method: http.MethodPost, path: "/upstream_updates/detect", permission: authz.ChannelOperate, handler: controller.DetectChannelUpstreamModelUpdates},
	{method: http.MethodPost, path: "/upstream_updates/detect_all", permission: authz.ChannelOperate, handler: controller.DetectAllChannelUpstreamModelUpdates},
}
