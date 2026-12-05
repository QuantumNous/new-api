package httpapi

import (
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// RegisterMaaSControlRoutes mounts all MaaS control-plane routes (T01–T17, K01–K05, M01–M03, A01–A07)
// under apiRouter's /maas/v1 prefix (resulting in /api/maas/v1/...).
func RegisterMaaSControlRoutes(apiRouter *gin.RouterGroup, db *gorm.DB, readyFn func() bool) {
	tenantH := newTenantHandler(maas.NewTenantService(db))
	keyH := newKeyHandler(db, maas.NewKeyService(db))
	policyH := newPolicyHandler(db, maas.NewPolicyService(db))
	adminH := newAdminHandler(maas.NewCatalogService(db))
	billingH := newBillingHandler(db)

	v1 := apiRouter.Group("/maas/v1")
	v1.Use(
		PrivateNoStoreMiddleware(),
		RequireMaaSReady(readyFn),
		RejectProjectKeyBearer(),
		EnsureDashboardUserAuth(),
		RequireDashboardSessionOnly(),
	)
	{
		// T01–T11: Organizations & Members & Org Projects
		orgs := v1.Group("/organizations")
		{
			orgs.GET("", tenantH.listOrganizations)
			orgs.POST("", tenantH.createOrganization)
			orgs.GET("/:org", tenantH.getOrganization)
			orgs.PATCH("/:org", tenantH.updateOrganization)
			orgs.GET("/:org/members", tenantH.listOrganizationMembers)
			orgs.POST("/:org/members", tenantH.addOrganizationMember)
			orgs.PATCH("/:org/members/:user", tenantH.updateOrganizationMember)
			orgs.DELETE("/:org/members/:user", tenantH.removeOrganizationMember)
			orgs.POST("/:org/transfer-ownership", tenantH.transferOwnership)
			orgs.GET("/:org/projects", tenantH.listProjects)
			orgs.POST("/:org/projects", tenantH.createProject)

			// P2: Organization Billing & Project Operations
			orgs.GET("/:org/billing/account", billingH.getOrgBillingAccount)
			orgs.PATCH("/:org/billing/account", billingH.updateOrgBillingAccount)
			orgs.GET("/:org/billing/ledger", billingH.listOrgBillingLedger)
			orgs.GET("/:org/billing/operations", billingH.listOrgBillingOperations)
			orgs.GET("/:org/projects/:project/operations", billingH.listProjectOperations)
		}

		// T12–T17, K01–K05, M01–M03: Projects, Members, Keys & Model Policies
		projects := v1.Group("/projects")
		{
			projects.GET("/:project", tenantH.getProject)
			projects.PATCH("/:project", tenantH.updateProject)
			projects.GET("/:project/members", tenantH.listProjectMembers)
			projects.POST("/:project/members", tenantH.addProjectMember)
			projects.PATCH("/:project/members/:user", tenantH.updateProjectMember)
			projects.DELETE("/:project/members/:user", tenantH.removeProjectMember)

			// K01–K05
			projects.GET("/:project/keys", keyH.listProjectKeys)
			projects.POST("/:project/keys", keyH.createProjectKey)
			projects.GET("/:project/keys/:key", keyH.getProjectKey)
			projects.PATCH("/:project/keys/:key", keyH.updateProjectKey)
			projects.DELETE("/:project/keys/:key", keyH.revokeProjectKey)

			// M01–M03
			projects.GET("/:project/model-policies", policyH.listProjectModelPolicies)
			projects.PUT("/:project/model-policies/:model", policyH.upsertProjectModelPolicy)
			projects.GET("/:project/model-access/:model", policyH.getProjectModelAccess)
		}

		// A01–A07: Platform Admin Catalog & Capability Governance
		admin := v1.Group("/admin")
		{
			canRead := RequirePlatformPermission(authz.MaaSCatalogRead)
			canWrite := RequirePlatformPermission(authz.MaaSCatalogWrite)
			canPublish := RequirePlatformPermission(authz.MaaSCatalogPublish)

			// A01: Model Products
			admin.GET("/model-products", canRead, adminH.listProducts)
			admin.POST("/model-products", canWrite, adminH.createProduct)
			admin.PATCH("/model-products/:id", canWrite, adminH.updateProduct)

			// A02: Catalog Models
			admin.GET("/catalog-models", canRead, adminH.listCatalogModels)
			admin.POST("/catalog-models", canWrite, adminH.createCatalogModel)
			admin.GET("/catalog-models/:id", canRead, adminH.getCatalogModel)
			admin.PATCH("/catalog-models/:id", canWrite, adminH.updateCatalogModel)

			// A03: Model Revisions
			admin.GET("/catalog-models/:id/revisions", canRead, adminH.listRevisions)
			admin.POST("/catalog-models/:id/revisions", canWrite, adminH.createRevision)
			admin.GET("/model-revisions/:revision", canRead, adminH.getRevision)
			admin.PATCH("/model-revisions/:revision", canWrite, adminH.updateRevision)

			// A04: Endpoint Bindings
			admin.GET("/model-revisions/:revision/bindings", canRead, adminH.listBindings)
			admin.POST("/model-revisions/:revision/bindings", canWrite, adminH.createBinding)
			admin.PATCH("/endpoint-bindings/:binding", canWrite, adminH.updateBinding)

			// A05: Capability Verifications (Manual Attestation)
			admin.GET("/endpoint-bindings/:binding/verifications", canRead, adminH.listVerifications)
			admin.POST("/endpoint-bindings/:binding/verifications", canWrite, adminH.createManualAttestation)

			// A06: Revision Readiness
			admin.GET("/model-revisions/:revision/readiness", canRead, adminH.getRevisionReadiness)

			// A07: Publish Revision (Step-Up MFA + Publish Gate)
			admin.POST("/model-revisions/:revision/publish", canPublish, adminH.publishRevision)

			// P2: Admin Pricing, Watchdogs & Recovery
			canBillingRead := RequirePlatformPermission(authz.MaaSBillingRead)
			canBillingWrite := RequirePlatformPermission(authz.MaaSBillingWrite)
			canBillingPublish := RequirePlatformPermission(authz.MaaSBillingPublish)

			admin.POST("/organizations/:org/billing/deposits", canBillingWrite, billingH.createOrgDeposit)
			admin.GET("/price-revisions", canBillingRead, billingH.listPriceRevisions)
			admin.POST("/price-revisions", canBillingWrite, billingH.createPriceRevision)
			admin.POST("/price-revisions/:price_rev/publish", canBillingPublish, billingH.publishPriceRevision)
			admin.POST("/price-revisions/anti-inversion-check", canBillingRead, billingH.checkAntiInversion)
			admin.GET("/billing/margin-summary", canBillingRead, billingH.getMarginSummary)
			admin.POST("/billing/reconcile", canBillingWrite, billingH.reconcileBilling)
			admin.GET("/billing/stuck-payments", canBillingRead, billingH.listStuckPayments)
			admin.POST("/outbox/:event_id/replay", canBillingWrite, billingH.replayOutboxEvent)
		}
	}
}

// RegisterMaaSPublicRoutes mounts the MaaS public/dual-view catalog, estimate, operation, and QoS routes
// under /maas/v1 and installs prefix-scoped JSON 404 handling for unmatched MaaS paths.
func RegisterMaaSPublicRoutes(router *gin.Engine, db *gorm.DB, readyFn func() bool) {
	router.Use(MaaSPrefixNotFoundMiddleware())

	catalogH := newCatalogHandler(maas.NewCatalogService(db))
	billingH := newBillingHandler(db)

	v1 := router.Group("/maas/v1")
	v1.Use(RequireMaaSReady(readyFn))
	{
		v1.POST("/estimates", middleware.GlobalAPIRateLimit(), ResolveCatalogPrincipal(db), billingH.estimateOperation)
		v1.GET("/operations/:operation", middleware.GlobalAPIRateLimit(), ResolveCatalogPrincipal(db), billingH.getOperation)

		catalog := v1.Group("/catalog")
		catalog.Use(middleware.GlobalAPIRateLimit(), ResolveCatalogPrincipal(db))
		{
			catalog.GET("/products", catalogH.listProducts)
			catalog.GET("/models", catalogH.listModels)
			catalog.GET("/models/:id", catalogH.getModel)
			catalog.GET("/models/:id/capabilities", catalogH.getModelCapabilities)
			catalog.GET("/models/:id/qos", billingH.getModelQoS)
		}
	}
}
