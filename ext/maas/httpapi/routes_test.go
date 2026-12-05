package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type testEnv struct {
	db     *gorm.DB
	engine *gin.Engine
	ready  *atomic.Bool
}

type testEnvelope struct {
	Success   bool            `json:"success"`
	Message   string          `json:"message"`
	Code      string          `json:"code"`
	RequestID string          `json:"request_id"`
	Data      json.RawMessage `json:"data"`
}

func setupHTTPAPITest(t *testing.T, opts ...ControlRouteOptions) *testEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	prevDB := model.DB
	prevLogDB := model.LOG_DB
	prevType := common.MainDatabaseType()
	prevRedis := common.RedisEnabled
	prevSecret := common.SessionSecret
	prevPwdLogin := common.PasswordLoginEnabled

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.UserAccessToken{},
		&model.AuthFlow{},
		&model.TwoFA{},
		&model.PasskeyCredential{},
		&model.AuditLog{},
		&model.Option{},
	))
	require.NoError(t, maas.MigrateMaaS(db))

	model.DB = db
	model.LOG_DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.SessionSecret = "maas-httpapi-test-secret"
	common.PasswordLoginEnabled = true
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))

	t.Cleanup(func() {
		model.DB = prevDB
		model.LOG_DB = prevLogDB
		common.SetMainDatabaseType(prevType)
		common.RedisEnabled = prevRedis
		common.SessionSecret = prevSecret
		common.PasswordLoginEnabled = prevPwdLogin
	})

	ready := &atomic.Bool{}
	ready.Store(true)

	engine := gin.New()
	engine.Use(middleware.RequestId())
	apiGroup := engine.Group("/api")
	RegisterMaaSControlRoutes(apiGroup, db, ready.Load, opts...)
	RegisterMaaSPublicRoutes(engine, db, ready.Load)
	// Simulate host SPA fallback mounted after MaaS routes.
	engine.NoRoute(func(c *gin.Context) {
		c.String(http.StatusOK, "<html>spa</html>")
	})

	return &testEnv{
		db:     db,
		engine: engine,
		ready:  ready,
	}
}

func (e *testEnv) createUserAndSession(t *testing.T, username string, role int) (*model.User, string, service.AuthIdentity) {
	t.Helper()
	user := &model.User{
		Username:    username,
		Password:    "hashed-password-placeholder",
		Role:        role,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		AffCode:     "aff-" + username,
	}
	require.NoError(t, e.db.Create(user).Error)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "maas-test")
	require.NoError(t, err)
	identity, internal, err := service.ParseDashboardAccessToken(bundle.AccessToken)
	require.NoError(t, err)
	require.True(t, internal)
	return user, bundle.AccessToken, identity
}

func (e *testEnv) createScopedPAT(t *testing.T, userID int, name string, scopes []string) string {
	t.Helper()
	suffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	raw := model.AccessTokenPrefix + suffix
	token := model.UserAccessToken{
		Name:      name,
		TokenHash: model.AccessTokenFingerprint(raw),
		TokenHint: model.AccessTokenHint(raw),
	}
	require.NoError(t, token.SetScopes(scopes))
	require.NoError(t, model.CreateUserAccessToken(userID, &token, service.AccessTokenMaxPerUser))
	return raw
}

func issueProof(t *testing.T, identity service.AuthIdentity, scope string, ctxPayload any) string {
	t.Helper()
	rawCtx, err := common.Marshal(ctxPayload)
	require.NoError(t, err)
	binding, err := service.BindVerificationOperation(service.VerificationOperation{
		Scope:   scope,
		Context: rawCtx,
	})
	require.NoError(t, err)
	proof, err := service.CompleteSecurityVerification(identity, binding, service.VerificationMethodPassword)
	require.NoError(t, err)
	return proof.ProofToken
}

func (e *testEnv) doJSON(t *testing.T, method, path, bearer string, headers map[string]string, body any) (*httptest.ResponseRecorder, testEnvelope) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		raw, err := common.Marshal(body)
		require.NoError(t, err)
		buf.Write(raw)
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	var env testEnvelope
	if len(rec.Body.Bytes()) > 0 {
		_ = common.Unmarshal(rec.Body.Bytes(), &env)
	}
	return rec, env
}

func TestMaaSControlPlaneAndCatalogEndToEnd(t *testing.T) {
	env := setupHTTPAPITest(t)

	rootUser, rootToken, rootIdentity := env.createUserAndSession(t, "root-admin", common.RoleRootUser)
	ownerUser, ownerToken, ownerIdentity := env.createUserAndSession(t, "tenant-owner", common.RoleCommonUser)
	memberUser, memberToken, _ := env.createUserAndSession(t, "tenant-member", common.RoleCommonUser)
	outsiderUser, outsiderToken, _ := env.createUserAndSession(t, "tenant-outsider", common.RoleCommonUser)
	_ = rootUser
	_ = outsiderUser

	// 1. Admin A01–A07 (permission check + full catalog authoring lifecycle)
	rec, envResp := env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/model-products", ownerToken, nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)
	assert.Contains(t, rec.Header().Get("Cache-Control"), "no-store")

	// A01: Create, List, Update product
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-products", rootToken, nil, map[string]any{
		"product_key":   "acme-chat",
		"name":          "Acme Chat",
		"developer_key": "acme",
		"description":   "Flagship chat family",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	require.True(t, envResp.Success)
	var product maas.ModelProduct
	require.NoError(t, common.Unmarshal(envResp.Data, &product))
	require.NotEmpty(t, product.PublicID)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/model-products?developer=acme", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var prodList maas.ProductListResult
	require.NoError(t, common.Unmarshal(envResp.Data, &prodList))
	assert.Equal(t, int64(1), prodList.Total)

	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/admin/model-products/"+product.PublicID, rootToken, nil, map[string]any{
		"name":             "Acme Chat v2",
		"expected_version": product.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(envResp.Data, &product))
	assert.Equal(t, "Acme Chat v2", product.Name)
	assert.Equal(t, int64(2), product.Version)

	// A02: Create, List, Get, Update catalog model (public + private)
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/catalog-models", rootToken, nil, map[string]any{
		"product_id":      product.ID,
		"public_model_id": "acme/chat-pro",
		"visibility":      maas.VisibilityPublic,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var pubModel maas.CatalogModel
	require.NoError(t, common.Unmarshal(envResp.Data, &pubModel))

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/catalog-models/"+pubModel.PublicID, rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var gotModel maas.CatalogModel
	require.NoError(t, common.Unmarshal(envResp.Data, &gotModel))
	assert.Equal(t, pubModel.PublicID, gotModel.PublicID)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/catalog-models?product_id="+product.PublicID, rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var modelList maas.CatalogModelListResult
	require.NoError(t, common.Unmarshal(envResp.Data, &modelList))
	assert.Equal(t, int64(1), modelList.Total)

	// A03: Create draft revision, List, Get, Validate
	validSchema := `{"modalities":["text"],"operations":[{"operation":"chat","scenario":"text_generation","input_modalities":["text"],"output_modalities":["text"]}]}`
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/catalog-models/"+pubModel.PublicID+"/revisions", rootToken, nil, map[string]any{
		"revision":          "r1",
		"capability_schema": validSchema,
		"schema_version":    1,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var rev maas.ModelRevision
	require.NoError(t, common.Unmarshal(envResp.Data, &rev))
	assert.Equal(t, maas.RevisionLifecycleDraft, rev.Lifecycle)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/catalog-models/"+pubModel.PublicID+"/revisions", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var revPage PageResponse[maas.ModelRevision]
	require.NoError(t, common.Unmarshal(envResp.Data, &revPage))
	assert.Equal(t, int64(1), revPage.Total)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/model-revisions/"+rev.PublicID, rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/admin/model-revisions/"+rev.PublicID, rootToken, nil, map[string]any{
		"validate":         true,
		"expected_version": rev.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(envResp.Data, &rev))
	assert.Equal(t, maas.RevisionLifecycleValidated, rev.Lifecycle)

	// Point catalog model preview_revision_id to validated revision (A02 PATCH)
	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/admin/catalog-models/"+pubModel.PublicID, rootToken, nil, map[string]any{
		"preview_revision_id": rev.ID,
		"expected_version":    pubModel.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(envResp.Data, &pubModel))
	assert.Equal(t, rev.ID, pubModel.PreviewRevisionID)

	// A04: Create, List, Update endpoint binding
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/bindings", rootToken, nil, map[string]any{
		"channel_id":     10,
		"upstream_model": "gpt-4o",
		"protocol":       "openai",
		"operation_scenarios": []map[string]string{
			{"operation": "chat", "scenario": "text_generation"},
		},
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var binding maas.EndpointBinding
	require.NoError(t, common.Unmarshal(envResp.Data, &binding))

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/bindings", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/admin/endpoint-bindings/"+binding.PublicID, rootToken, nil, map[string]any{
		"status":           maas.BindingStatusActive,
		"expected_version": binding.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(envResp.Data, &binding))

	// A05: Append manual attestation + List verifications
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/endpoint-bindings/"+binding.PublicID+"/verifications", rootToken, nil, map[string]any{
		"operation":     "chat",
		"scenario":      "text_generation",
		"evidence_kind": maas.EvidenceKindManualAttestation,
		"result":        maas.VerificationResultPassed,
		"evidence_ref":  "ticket-123",
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/endpoint-bindings/"+binding.PublicID+"/verifications", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// A06: Revision readiness
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/readiness", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var readiness maas.RevisionReadinessResult
	require.NoError(t, common.Unmarshal(envResp.Data, &readiness))
	assert.False(t, readiness.Callable)
	assert.Contains(t, readiness.NotReadyReasons, maas.ReasonPricingNotReady)

	// A07: Publish revision requires Step-Up proof, then returns 409 pricing_not_ready in P1
	publishProof := issueProof(t, rootIdentity, service.VerificationScopeMaaSCatalogPublish, service.MaaSCatalogPublishContext{
		RevisionID: rev.PublicID,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", rootToken, map[string]string{
		"X-Security-Proof": publishProof,
	}, map[string]any{
		"expected_version": rev.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "pricing_not_ready", envResp.Code)

	// 2. Tenant T01–T17
	// T02: Create organization
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations", ownerToken, nil, map[string]any{
		"name": "Alpha Org",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var org orgSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &org))
	assert.Equal(t, maas.OrgRoleOwner, org.Role)

	// T01: List organizations
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations", ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var orgPage PageResponse[orgSummary]
	require.NoError(t, common.Unmarshal(envResp.Data, &orgPage))
	assert.Equal(t, int64(1), orgPage.Total)

	// T03: Get organization + cross-tenant 404
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID, ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var orgDetail maas.OrganizationDetail
	require.NoError(t, common.Unmarshal(envResp.Data, &orgDetail))
	assert.Equal(t, org.PublicID, orgDetail.Organization.PublicID)

	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID, outsiderToken, nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// T04: Update organization
	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/organizations/"+org.PublicID, ownerToken, nil, map[string]any{
		"name":             "Alpha Org Renamed",
		"expected_version": org.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(envResp.Data, &org))
	assert.Equal(t, int64(2), org.Version)

	// T06: Add org member, T05: List org members, T07: Update org member
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": memberUser.Id,
		"role":    maas.OrgRoleMember,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var orgMember maas.OrganizationMember
	require.NoError(t, common.Unmarshal(envResp.Data, &orgMember))

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/members", ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPatch, fmt.Sprintf("/api/maas/v1/organizations/%s/members/%d", org.PublicID, memberUser.Id), ownerToken, nil, map[string]any{
		"role":             maas.OrgRoleAdmin,
		"expected_version": orgMember.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)

	// T11: Create project, T10: List projects, T12: Get project, T13: Update project
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/projects", ownerToken, nil, map[string]any{
		"name": "Prod Project",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var proj projectSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &proj))

	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/projects", ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/projects/"+proj.PublicID, ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var projDetail maas.ProjectDetail
	require.NoError(t, common.Unmarshal(envResp.Data, &projDetail))
	assert.Equal(t, proj.PublicID, projDetail.Project.PublicID)

	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/projects/"+proj.PublicID, ownerToken, nil, map[string]any{
		"name":             "Prod Project v2",
		"expected_version": proj.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)

	// T15, T14, T16, T17: Project members
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": memberUser.Id,
		"role":    maas.ProjectRoleDeveloper,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var projMember maas.ProjectMember
	require.NoError(t, common.Unmarshal(envResp.Data, &projMember))

	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/projects/"+proj.PublicID+"/members", ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPatch, fmt.Sprintf("/api/maas/v1/projects/%s/members/%d", proj.PublicID, memberUser.Id), ownerToken, nil, map[string]any{
		"role":             maas.ProjectRoleViewer,
		"expected_version": projMember.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)

	rec, _ = env.doJSON(t, http.MethodDelete, fmt.Sprintf("/api/maas/v1/projects/%s/members/%d", proj.PublicID, memberUser.Id), ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// 3. Policy M01–M03
	// M02: Upsert project model policy
	rec, envResp = env.doJSON(t, http.MethodPut, fmt.Sprintf("/api/maas/v1/projects/%s/model-policies/%s", proj.PublicID, pubModel.PublicID), ownerToken, nil, map[string]any{
		"operation_scenarios": []map[string]string{
			{"operation": "chat", "scenario": "text_generation"},
		},
		"limits":           map[string]any{"rpm": 60},
		"status":           maas.PolicyStatusActive,
		"expected_version": 0,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var polView maas.ProjectModelPolicyView
	require.NoError(t, common.Unmarshal(envResp.Data, &polView))
	assert.Equal(t, pubModel.PublicID, polView.ModelID)

	// M01: List project model policies
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/projects/"+proj.PublicID+"/model-policies", ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var polPage PageResponse[maas.ProjectModelPolicyView]
	require.NoError(t, common.Unmarshal(envResp.Data, &polPage))
	assert.Equal(t, int64(1), polPage.Total)

	// M03: Get project model access
	rec, envResp = env.doJSON(t, http.MethodGet, fmt.Sprintf("/api/maas/v1/projects/%s/model-access/%s", proj.PublicID, pubModel.PublicID), ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var accessView maas.ProjectModelAccessView
	require.NoError(t, common.Unmarshal(envResp.Data, &accessView))
	assert.True(t, accessView.ProjectAllowed)
	assert.False(t, accessView.Callable)

	// 4. Keys K01–K05
	// K02 without security proof -> 403
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, nil, map[string]any{
		"name": "backend-key",
		"scopes": []map[string]any{
			{
				"model_id":            pubModel.PublicID,
				"operation_scenarios": []map[string]string{{"operation": "chat", "scenario": "text_generation"}},
			},
		},
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// K02 with valid security proof -> 201 + Cache-Control: no-store
	keyProof := issueProof(t, ownerIdentity, service.VerificationScopeMaaSKeyCreate, service.MaaSKeyCreateContext{
		ProjectID: proj.PublicID,
		Name:      "backend-key",
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
		"X-Security-Proof": keyProof,
	}, map[string]any{
		"name": "backend-key",
		"scopes": []map[string]any{
			{
				"model_id":            pubModel.PublicID,
				"operation_scenarios": []map[string]string{{"operation": "chat", "scenario": "text_generation"}},
			},
		},
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Header().Get("Cache-Control"), "no-store")
	var createdKey maas.CreateProjectKeyResult
	require.NoError(t, common.Unmarshal(envResp.Data, &createdKey))
	require.NotEmpty(t, createdKey.RawKey)

	// K01: List project keys, K03: Get project key, K04: Update project key
	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, _ = env.doJSON(t, http.MethodGet, fmt.Sprintf("/api/maas/v1/projects/%s/keys/%s", proj.PublicID, createdKey.Key.PublicID), ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPatch, fmt.Sprintf("/api/maas/v1/projects/%s/keys/%s", proj.PublicID, createdKey.Key.PublicID), ownerToken, nil, map[string]any{
		"name":             "backend-key-v2",
		"expected_version": createdKey.Key.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var updatedKey maas.ProjectKeyView
	require.NoError(t, common.Unmarshal(envResp.Data, &updatedKey))
	assert.Equal(t, int64(2), updatedKey.Version)

	// 5. Public Catalog C01–C04 (anonymous, session project view, project key view)
	// Anonymous C01–C04
	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/products", "", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/models?developer=acme", "", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/models/"+pubModel.PublicID, "", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/models/"+pubModel.PublicID+"/capabilities", "", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// Session project view C03/C04 (Cache-Control: private, no-store)
	rec, envResp = env.doJSON(t, http.MethodGet, fmt.Sprintf("/maas/v1/catalog/models/%s/capabilities?organization_id=%s&project_id=%s", pubModel.PublicID, org.PublicID, proj.PublicID), ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
	var capView maas.ModelCapabilitiesView
	require.NoError(t, common.Unmarshal(envResp.Data, &capView))
	assert.True(t, capView.ProjectAllowed)

	// Project key view C04
	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/models/"+pubModel.PublicID+"/capabilities", createdKey.RawKey, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))

	// Project key rejected on control-plane routes (401)
	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations", createdKey.RawKey, nil, nil)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// K05: Revoke project key without MFA barrier -> 200, then key fails catalog auth with 401
	rec, _ = env.doJSON(t, http.MethodDelete, fmt.Sprintf("/api/maas/v1/projects/%s/keys/%s", proj.PublicID, createdKey.Key.PublicID), ownerToken, nil, map[string]any{
		"expected_version": updatedKey.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/models/"+pubModel.PublicID+"/capabilities", createdKey.RawKey, nil, nil)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, "key_revoked", envResp.Code)

	// 6. T09 Ownership transfer with security proof + T08 Remove member
	transferProof := issueProof(t, ownerIdentity, service.VerificationScopeMaaSOrgTransferOwnership, service.MaaSOrgTransferOwnershipContext{
		OrganizationID: org.PublicID,
		TargetUserID:   memberUser.Id,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/transfer-ownership", ownerToken, map[string]string{
		"X-Security-Proof": transferProof,
	}, map[string]any{
		"target_user_id":   memberUser.Id,
		"expected_version": org.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(envResp.Data, &org))
	assert.Equal(t, memberUser.Id, org.OwnerUserID)

	// T08: New owner removes former owner
	rec, _ = env.doJSON(t, http.MethodDelete, fmt.Sprintf("/api/maas/v1/organizations/%s/members/%d", org.PublicID, ownerUser.Id), memberToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// 7. PAT rejection (403 on control-plane, 401 on public catalog)
	pat := env.createScopedPAT(t, ownerUser.Id, "test-pat", []string{"profile:read"})
	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations", pat, nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/products", pat, nil, nil)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 8. Prefix-scoped unknown paths return JSON 404 (not SPA HTML)
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/nonexistent", ownerToken, nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/nonexistent", "", nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	// 9. Unready gate returns JSON 503 maas_unavailable on both control and public routes
	env.ready.Store(false)
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations", ownerToken, nil, nil)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "maas_unavailable", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/products", "", nil, nil)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "maas_unavailable", envResp.Code)
}

func TestControlPlaneAuthMiddlewareChain(t *testing.T) {
	env := setupHTTPAPITest(t)
	user, sessionToken, identity := env.createUserAndSession(t, "auth-chain-user", common.RoleAdminUser)
	pat := env.createScopedPAT(t, user.Id, "auth-chain-pat", []string{"profile:read"})

	var handlerCalls atomic.Int32
	var seenUserID atomic.Int64
	var seenRole atomic.Int64

	newProbeEngine := func(preMiddleware ...gin.HandlerFunc) *gin.Engine {
		r := gin.New()
		r.Use(middleware.RequestId())
		for _, mw := range preMiddleware {
			r.Use(mw)
		}
		v1 := r.Group("/api/maas/v1")
		v1.Use(
			PrivateNoStoreMiddleware(),
			RequireMaaSReady(env.ready.Load),
			RejectProjectKeyBearer(),
			EnsureDashboardUserAuth(),
			RequireDashboardSessionOnly(),
		)
		v1.GET("/probe", func(c *gin.Context) {
			handlerCalls.Add(1)
			uid := c.GetInt(contextKeyActorUserID)
			role := c.GetInt(contextKeyActorRole)
			seenUserID.Store(int64(uid))
			seenRole.Store(int64(role))
			writeSuccess(c, http.StatusOK, map[string]int{
				"actor_user_id": uid,
				"actor_role":    role,
			})
		})
		return r
	}

	probeRequest := func(r *gin.Engine, bearer string) (*httptest.ResponseRecorder, testEnvelope) {
		req := httptest.NewRequest(http.MethodGet, "/api/maas/v1/probe", nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		var resp testEnvelope
		if len(rec.Body.Bytes()) > 0 {
			_ = common.Unmarshal(rec.Body.Bytes(), &resp)
		}
		return rec, resp
	}

	// 1. PAT is blocked with 403 before the handler ever runs.
	handlerCalls.Store(0)
	rec, _ := probeRequest(newProbeEngine(), pat)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, int32(0), handlerCalls.Load())

	// 2. Even when upstream auth sets use_access_token=true and advances, RequireDashboardSessionOnly
	//    rejects with 403 before the handler executes.
	handlerCalls.Store(0)
	preInjectPAT := func(c *gin.Context) {
		c.Set("auth_identity", identity)
		c.Set("role", user.Role)
		c.Set("use_access_token", true)
		c.Next()
	}
	rec, resp := probeRequest(newProbeEngine(preInjectPAT), "")
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", resp.Code)
	assert.Equal(t, int32(0), handlerCalls.Load())

	// 3. Project key is rejected with 401 before UserAuth or handler runs.
	handlerCalls.Store(0)
	rec, resp = probeRequest(newProbeEngine(), maas.ProjectKeyPrefix+"dummy")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, "unauthorized", resp.Code)
	assert.Equal(t, int32(0), handlerCalls.Load())

	// 4. Valid dashboard session invokes the handler exactly once (no double c.Next())
	//    with actorUserID and actorRole populated during handler execution.
	handlerCalls.Store(0)
	seenUserID.Store(0)
	seenRole.Store(0)
	rec, resp = probeRequest(newProbeEngine(), sessionToken)
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, resp.Success)
	assert.Equal(t, int32(1), handlerCalls.Load())
	assert.Equal(t, int64(user.Id), seenUserID.Load())
	assert.Equal(t, int64(user.Role), seenRole.Load())
}

func TestWriteErrorRedactsServerErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name         string
		err          error
		wantStatus   int
		wantCode     string
		wantMessage  string
		forbidSubstr string
	}{
		{
			name:         "503 redacts wrapped SQL error",
			err:          fmt.Errorf("%w: pq: relation maas_organizations does not exist", maas.ErrMaaSUnavailable),
			wantStatus:   http.StatusServiceUnavailable,
			wantCode:     "maas_unavailable",
			wantMessage:  "service temporarily unavailable",
			forbidSubstr: "maas_organizations",
		},
		{
			name:         "500 redacts unexpected internal error",
			err:          errors.New("sql: database is closed"),
			wantStatus:   http.StatusInternalServerError,
			wantCode:     "internal_error",
			wantMessage:  "internal server error",
			forbidSubstr: "database is closed",
		},
		{
			name:        "400 preserves client error message",
			err:         fmt.Errorf("%w: name is required", maas.ErrInvalidInput),
			wantStatus:  http.StatusBadRequest,
			wantCode:    "invalid_input",
			wantMessage: "maas invalid input: name is required",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/maas/v1/organizations", nil)

			writeError(c, tc.err)

			assert.Equal(t, tc.wantStatus, rec.Code)
			var env testEnvelope
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &env))
			assert.False(t, env.Success)
			assert.Equal(t, tc.wantCode, env.Code)
			assert.Equal(t, tc.wantMessage, env.Message)
			if tc.forbidSubstr != "" {
				assert.NotContains(t, rec.Body.String(), tc.forbidSubstr)
			}
		})
	}
}

func TestStepUpChecksAuthorizationBeforeProof(t *testing.T) {
	env := setupHTTPAPITest(t)

	_, ownerToken, ownerIdentity := env.createUserAndSession(t, "stepup-owner", common.RoleCommonUser)
	adminUser, adminToken, _ := env.createUserAndSession(t, "stepup-admin", common.RoleCommonUser)
	viewerUser, viewerToken, _ := env.createUserAndSession(t, "stepup-viewer", common.RoleCommonUser)
	_, outsiderToken, _ := env.createUserAndSession(t, "stepup-outsider", common.RoleCommonUser)

	// Create org and project as owner.
	rec, envResp := env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations", ownerToken, nil, map[string]any{
		"name": "StepUp Org",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var org orgSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &org))

	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": adminUser.Id,
		"role":    maas.OrgRoleAdmin,
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": viewerUser.Id,
		"role":    maas.OrgRoleMember,
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/projects", ownerToken, nil, map[string]any{
		"name": "StepUp Project",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var proj projectSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &proj))

	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": viewerUser.Id,
		"role":    maas.ProjectRoleViewer,
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	// 1. transferOwnership: outsider gets 404 not_found, non-owner org admin gets 403 forbidden (not SECURITY_PROOF_REQUIRED).
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/transfer-ownership", outsiderToken, nil, map[string]any{
		"target_user_id":   adminUser.Id,
		"expected_version": org.Version,
	})
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/transfer-ownership", adminToken, nil, map[string]any{
		"target_user_id":   viewerUser.Id,
		"expected_version": org.Version,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	// 2. createProjectKey: outsider gets 404 not_found, project viewer gets 403 forbidden (not SECURITY_PROOF_REQUIRED).
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", outsiderToken, nil, map[string]any{
		"name":   "outsider-key",
		"scopes": []map[string]any{},
	})
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", viewerToken, nil, map[string]any{
		"name":   "viewer-key",
		"scopes": []map[string]any{},
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	// 3. Suspended project returns 409 conflict WITHOUT burning owner's single-use proof.
	require.NoError(t, env.db.Model(&maas.Project{}).Where("id = ?", proj.ID).Update("status", maas.StatusSuspended).Error)
	keyProof := issueProof(t, ownerIdentity, service.VerificationScopeMaaSKeyCreate, service.MaaSKeyCreateContext{
		ProjectID: proj.PublicID,
		Name:      "reusable-proof-key",
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
		"X-Security-Proof": keyProof,
	}, map[string]any{
		"name":   "reusable-proof-key",
		"scopes": []map[string]any{},
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)

	require.NoError(t, env.db.Model(&maas.Project{}).Where("id = ?", proj.ID).Update("status", maas.StatusActive).Error)
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
		"X-Security-Proof": keyProof,
	}, map[string]any{
		"name":   "reusable-proof-key",
		"scopes": []map[string]any{},
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	// 4. Suspended org returns 409 conflict on transferOwnership WITHOUT burning owner's single-use proof.
	require.NoError(t, env.db.Model(&maas.Organization{}).Where("id = ?", org.ID).Update("status", maas.StatusSuspended).Error)
	transferProof := issueProof(t, ownerIdentity, service.VerificationScopeMaaSOrgTransferOwnership, service.MaaSOrgTransferOwnershipContext{
		OrganizationID: org.PublicID,
		TargetUserID:   adminUser.Id,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/transfer-ownership", ownerToken, map[string]string{
		"X-Security-Proof": transferProof,
	}, map[string]any{
		"target_user_id":   adminUser.Id,
		"expected_version": org.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)

	require.NoError(t, env.db.Model(&maas.Organization{}).Where("id = ?", org.ID).Update("status", maas.StatusActive).Error)
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/transfer-ownership", ownerToken, map[string]string{
		"X-Security-Proof": transferProof,
	}, map[string]any{
		"target_user_id":   adminUser.Id,
		"expected_version": org.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestResolveCatalogPrincipalRejectsInactiveTenant(t *testing.T) {
	env := setupHTTPAPITest(t)

	_, ownerToken, _ := env.createUserAndSession(t, "catalog-inactive-owner", common.RoleCommonUser)
	_, outsiderToken, _ := env.createUserAndSession(t, "catalog-inactive-outsider", common.RoleCommonUser)

	rec, envResp := env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations", ownerToken, nil, map[string]any{
		"name": "Catalog Tenant Org",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var org orgSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &org))

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/projects", ownerToken, nil, map[string]any{
		"name": "Catalog Tenant Project",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var proj projectSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &proj))

	catalogPath := fmt.Sprintf("/maas/v1/catalog/models?organization_id=%s&project_id=%s", org.PublicID, proj.PublicID)

	// Active org and project succeed for member.
	rec, _ = env.doJSON(t, http.MethodGet, catalogPath, ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// Suspended project rejects member with 403 forbidden while outsider still gets 404 not_found.
	require.NoError(t, env.db.Model(&maas.Project{}).Where("id = ?", proj.ID).Update("status", maas.StatusSuspended).Error)
	rec, envResp = env.doJSON(t, http.MethodGet, catalogPath, ownerToken, nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, catalogPath, outsiderToken, nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	// Active project under suspended org rejects member with 403 forbidden.
	require.NoError(t, env.db.Model(&maas.Project{}).Where("id = ?", proj.ID).Update("status", maas.StatusActive).Error)
	require.NoError(t, env.db.Model(&maas.Organization{}).Where("id = ?", org.ID).Update("status", maas.StatusSuspended).Error)
	rec, envResp = env.doJSON(t, http.MethodGet, catalogPath, ownerToken, nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)
}

func TestMaaSP2BillingAdminEstimateAndQoS(t *testing.T) {
	env := setupHTTPAPITest(t)

	_, rootToken, rootIdentity := env.createUserAndSession(t, "p2-root", common.RoleRootUser)
	_, ownerToken, ownerIdentity := env.createUserAndSession(t, "p2-owner", common.RoleCommonUser)
	billingUser, billingToken, _ := env.createUserAndSession(t, "p2-billing", common.RoleCommonUser)
	memberUser, memberToken, _ := env.createUserAndSession(t, "p2-member", common.RoleCommonUser)
	_, outsiderToken, _ := env.createUserAndSession(t, "p2-outsider", common.RoleCommonUser)

	// 1. Setup product, public catalog model, and validated revision.
	rec, envResp := env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-products", rootToken, nil, map[string]any{
		"product_key":   "p2-chat",
		"name":          "P2 Chat",
		"developer_key": "acme",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var product maas.ModelProduct
	require.NoError(t, common.Unmarshal(envResp.Data, &product))

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/catalog-models", rootToken, nil, map[string]any{
		"product_id":      product.ID,
		"public_model_id": "acme/p2-pro",
		"visibility":      maas.VisibilityPublic,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var mdl maas.CatalogModel
	require.NoError(t, common.Unmarshal(envResp.Data, &mdl))

	validSchema := `{"modalities":["text"],"operations":[{"operation":"chat","scenario":"text_generation","input_modalities":["text"],"output_modalities":["text"]}]}`
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/catalog-models/"+mdl.PublicID+"/revisions", rootToken, nil, map[string]any{
		"revision":          "r1",
		"capability_schema": validSchema,
		"schema_version":    1,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var rev maas.ModelRevision
	require.NoError(t, common.Unmarshal(envResp.Data, &rev))
	require.NoError(t, env.db.Model(&maas.ModelRevision{}).Where("id = ?", rev.ID).Update("lifecycle", maas.RevisionLifecycleValidated).Error)

	// 2. Admin price revisions: create sale & cost, list, publish, anti-inversion check.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions", rootToken, nil, map[string]any{
		"kind":        maas.PriceKindSale,
		"target_type": maas.PriceTargetModelRevision,
		"target_id":   rev.ID,
		"revision":    "v1",
		"expression":  "p * 2.0 + c * 6.0",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var salePrice maas.PriceRevision
	require.NoError(t, common.Unmarshal(envResp.Data, &salePrice))

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions", rootToken, nil, map[string]any{
		"kind":        maas.PriceKindCost,
		"target_type": maas.PriceTargetEndpointBinding,
		"target_id":   100,
		"revision":    "v1",
		"expression":  "p * 1.0 + c * 3.0",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var costPrice maas.PriceRevision
	require.NoError(t, common.Unmarshal(envResp.Data, &costPrice))

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions", rootToken, nil, map[string]any{
		"kind":        maas.PriceKindCost,
		"target_type": maas.PriceTargetEndpointBinding,
		"target_id":   101,
		"revision":    "v1",
		"expression":  "p * 5.0 + c * 10.0",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var invertedCost maas.PriceRevision
	require.NoError(t, common.Unmarshal(envResp.Data, &invertedCost))

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/price-revisions?kind=sale", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var pricePage PageResponse[maas.PriceRevision]
	require.NoError(t, common.Unmarshal(envResp.Data, &pricePage))
	assert.Equal(t, int64(1), pricePage.Total)

	// Non-admin rejected on admin pricing endpoints.
	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/price-revisions", ownerToken, nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Publish price revision requires Step-Up MFA proof.
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions/"+salePrice.PublicID+"/publish", rootToken, nil, map[string]any{
		"expected_version": salePrice.Version,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "SECURITY_PROOF_REQUIRED")

	pricePublishProof := issueProof(t, rootIdentity, service.VerificationScopeMaaSBillingPricePublish, service.MaaSBillingPricePublishContext{
		PriceRevisionID: salePrice.PublicID,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions/"+salePrice.PublicID+"/publish", rootToken, map[string]string{
		"X-Security-Proof": pricePublishProof,
	}, map[string]any{
		"expected_version": salePrice.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(envResp.Data, &salePrice))
	assert.Equal(t, maas.PriceStatusPublished, salePrice.Status)

	// Anti-inversion check: passing & failing reports.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions/anti-inversion-check", rootToken, nil, map[string]any{
		"sale_price_revision_id": salePrice.PublicID,
		"cost_price_revision_id": costPrice.PublicID,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var antiReport maas.AntiInversionReport
	require.NoError(t, common.Unmarshal(envResp.Data, &antiReport))
	assert.True(t, antiReport.Passed)
	assert.Empty(t, antiReport.Inversions)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions/anti-inversion-check", rootToken, nil, map[string]any{
		"sale_price_revision_id": salePrice.PublicID,
		"cost_price_revision_id": invertedCost.PublicID,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(envResp.Data, &antiReport))
	assert.False(t, antiReport.Passed)
	assert.NotEmpty(t, antiReport.Inversions)

	// Link published active revision + published sale price for POST /maas/v1/estimates.
	require.NoError(t, env.db.Model(&maas.ModelRevision{}).Where("id = ?", rev.ID).Updates(map[string]any{
		"sale_price_revision_id": salePrice.ID,
		"lifecycle":              maas.RevisionLifecyclePublished,
	}).Error)
	require.NoError(t, env.db.Model(&maas.CatalogModel{}).Where("id = ?", mdl.ID).Update("active_revision_id", rev.ID).Error)

	maxTok := int64(1000)
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/estimates", "", nil, map[string]any{
		"model_id":                   mdl.PublicID,
		"estimated_prompt_tokens":    1000,
		"expected_completion_tokens": 500,
		"max_tokens":                 maxTok,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var est maas.OperationEstimate
	require.NoError(t, common.Unmarshal(envResp.Data, &est))
	assert.Greater(t, est.EstimatedQuota, int64(0))
	assert.GreaterOrEqual(t, est.MaxChargeQuota, est.EstimatedQuota)

	// Anonymous estimates must reject use_preview and explicit revision_id (403) and hide private models (404).
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/estimates", "", nil, map[string]any{
		"model_id":                mdl.PublicID,
		"use_preview":             true,
		"estimated_prompt_tokens": 1000,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/estimates", "", nil, map[string]any{
		"model_id":                mdl.PublicID,
		"revision_id":             rev.PublicID,
		"estimated_prompt_tokens": 1000,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/catalog-models", rootToken, nil, map[string]any{
		"product_id":      product.ID,
		"public_model_id": "acme/p2-private",
		"visibility":      maas.VisibilityPrivate,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var privModel maas.CatalogModel
	require.NoError(t, common.Unmarshal(envResp.Data, &privModel))

	rec, _ = env.doJSON(t, http.MethodPost, "/maas/v1/estimates", "", nil, map[string]any{
		"model_id":                privModel.PublicID,
		"estimated_prompt_tokens": 1000,
	})
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// 3. Setup org, billing/member roles, project, and project key.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations", ownerToken, nil, map[string]any{
		"name": "P2 Billing Org",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var org orgSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &org))

	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": billingUser.Id,
		"role":    maas.OrgRoleBilling,
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": memberUser.Id,
		"role":    maas.OrgRoleMember,
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/projects", ownerToken, nil, map[string]any{
		"name": "P2 Project",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var proj projectSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &proj))

	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": memberUser.Id,
		"role":    maas.ProjectRoleViewer,
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	keyProof := issueProof(t, ownerIdentity, service.VerificationScopeMaaSKeyCreate, service.MaaSKeyCreateContext{
		ProjectID: proj.PublicID,
		Name:      "p2-ops-key",
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
		"X-Security-Proof": keyProof,
	}, map[string]any{
		"name":   "p2-ops-key",
		"scopes": []map[string]any{},
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var createdKey maas.CreateProjectKeyResult
	require.NoError(t, common.Unmarshal(envResp.Data, &createdKey))

	// 4. Tenant Console billing endpoints + RBAC enforcement.
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/billing/account", memberToken, nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/billing/account", outsiderToken, nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/billing/account", billingToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var acctSummary maas.BillingAccountSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &acctSummary))
	assert.Equal(t, org.ID, acctSummary.Account.OrganizationID)

	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/organizations/"+org.PublicID+"/billing/account", billingToken, nil, map[string]any{
		"low_balance_threshold_quota": 50000,
		"expected_version":            acctSummary.Account.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var updatedAcct maas.BillingAccount
	require.NoError(t, common.Unmarshal(envResp.Data, &updatedAcct))
	assert.Equal(t, int64(50000), updatedAcct.LowBalanceThresholdQuota)

	// Deposit is platform-admin-only (tenant route removed -> 404; tenant billing role on admin route -> 403; admin -> 201).
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/billing/deposits", billingToken, nil, map[string]any{
		"business_key": "dep-http-tenant-denied",
		"amount_quota": 250000,
		"currency":     "USD",
	})
	assert.Equal(t, http.StatusNotFound, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/deposits", billingToken, nil, map[string]any{
		"business_key": "dep-http-tenant-denied",
		"amount_quota": 250000,
		"currency":     "USD",
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	// Deposit requires Step-Up MFA proof even for authorized billing admins.
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/deposits", rootToken, nil, map[string]any{
		"business_key": "dep-http-001",
		"amount_quota": 250000,
		"currency":     "USD",
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "SECURITY_PROOF_REQUIRED")

	depositProof := issueProof(t, rootIdentity, service.VerificationScopeMaaSBillingDeposit, service.MaaSBillingDepositContext{
		OrganizationID: org.PublicID,
		AmountQuota:    250000,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/deposits", rootToken, map[string]string{
		"X-Security-Proof": depositProof,
	}, map[string]any{
		"business_key": "dep-http-001",
		"amount_quota": 250000,
		"currency":     "USD",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var depOp maas.BillingOperation
	require.NoError(t, common.Unmarshal(envResp.Data, &depOp))
	assert.Equal(t, int64(250000), depOp.AppliedQuota)

	// Suspended org cannot update low-balance threshold (403), then restore active status.
	require.NoError(t, env.db.Model(&maas.Organization{}).Where("id = ?", org.ID).Update("status", maas.StatusSuspended).Error)
	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/organizations/"+org.PublicID+"/billing/account", billingToken, nil, map[string]any{
		"low_balance_threshold_quota": 60000,
		"expected_version":            updatedAcct.Version,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)
	require.NoError(t, env.db.Model(&maas.Organization{}).Where("id = ?", org.ID).Update("status", maas.StatusActive).Error)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/billing/ledger", billingToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var ledgerPage PageResponse[maas.LedgerEntry]
	require.NoError(t, common.Unmarshal(envResp.Data, &ledgerPage))
	assert.Equal(t, int64(1), ledgerPage.Total)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/billing/operations", billingToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var billOpsPage PageResponse[maas.BillingOperation]
	require.NoError(t, common.Unmarshal(envResp.Data, &billOpsPage))
	assert.Equal(t, int64(1), billOpsPage.Total)

	// 5. Operations (platform + console) & QoS isolation.
	var keyRow maas.ProjectKey
	require.NoError(t, env.db.Where("public_id = ?", createdKey.Key.PublicID).First(&keyRow).Error)
	opSvc := maas.NewOperationService(env.db)
	op, _, err := opSvc.AdmitOperation(t.Context(), maas.AdmitOperationInput{
		OrganizationID:     org.ID,
		ProjectID:          proj.ID,
		ProjectKeyID:       keyRow.ID,
		OperationType:      "chat",
		Scenario:           "text_generation",
		RequestedModel:     mdl.PublicModelID,
		CatalogModelID:     mdl.ID,
		ResolvedRevisionID: rev.ID,
		SalePriceRevID:     salePrice.ID,
		PayloadHash:        maas.SHA256Hex("hello"),
		MaxChargeQuota:     1000,
	})
	require.NoError(t, err)
	att, err := opSvc.CreateAttemptBeforeDispatch(t.Context(), maas.CreateAttemptInput{
		OperationID:        op.ID,
		BindingID:          999,
		ChannelID:          42,
		CostPriceRevID:     costPrice.ID,
		CredentialRef:      "secret-cred-ref",
		EstimatedCostQuota: 500,
	})
	require.NoError(t, err)
	_, _, err = opSvc.CompleteAttempt(t.Context(), maas.CompleteAttemptInput{
		AttemptID:         att.ID,
		SubmitState:       maas.AttemptSubmitSucceeded,
		ProviderRequestID: "upstream-req-secret",
		ActualCostQuota:   320,
		HTTPStatus:        200,
		Billable:          true,
	})
	require.NoError(t, err)
	_, outboxEvt, err := opSvc.FinalizeOperationAndEnqueueOutbox(t.Context(), maas.FinalizeOperationInput{
		OperationID:    op.ID,
		ExecutionState: maas.ExecStateSucceeded,
		DeliveryState:  maas.DeliveryStateReady,
		FundingState:   maas.FundingStateSettlementPending,
		LatencyMs:      420,
		TTFTMs:         95,
	})
	require.NoError(t, err)

	// Project viewer can list project operations; outsider gets 404.
	rec, envResp = env.doJSON(t, http.MethodGet, fmt.Sprintf("/api/maas/v1/organizations/%s/projects/%s/operations", org.PublicID, proj.PublicID), memberToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var opsPage PageResponse[maas.Operation]
	require.NoError(t, common.Unmarshal(envResp.Data, &opsPage))
	assert.Equal(t, int64(1), opsPage.Total)

	rec, _ = env.doJSON(t, http.MethodGet, fmt.Sprintf("/api/maas/v1/organizations/%s/projects/%s/operations", org.PublicID, proj.PublicID), outsiderToken, nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Platform GET /maas/v1/operations/:operation rejects anonymous and strips internal fields for project key.
	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/operations/"+op.PublicID, "", nil, nil)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/operations/"+op.PublicID, createdKey.RawKey, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
	assert.NotContains(t, rec.Body.String(), "secret-cred-ref")
	assert.NotContains(t, rec.Body.String(), "upstream-req-secret")
	var opDetail maas.OperationDetail
	require.NoError(t, common.Unmarshal(envResp.Data, &opDetail))
	assert.Equal(t, op.PublicID, opDetail.Operation.PublicID)
	assert.Len(t, opDetail.Attempts, 1)

	// Platform GET /maas/v1/catalog/models/:id/qos
	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/models/"+mdl.PublicID+"/qos?window_minutes=60", "", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var qos maas.ModelQoSTelemetry
	require.NoError(t, common.Unmarshal(envResp.Data, &qos))
	assert.Equal(t, int64(1), qos.TotalRequests)
	assert.Equal(t, int64(420), qos.LatencyP50Ms)
	assert.Equal(t, int64(95), qos.TTFTP50Ms)

	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/catalog/models/"+mdl.PublicID+"/qos?window_minutes=2", "", nil, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 6. Admin watchdogs & recovery: margin-summary, reconcile, stuck-payments, outbox replay.
	now := time.Now().Unix()
	rec, envResp = env.doJSON(t, http.MethodGet, fmt.Sprintf("/api/maas/v1/admin/billing/margin-summary?from_unix=%d&to_unix=%d", now-3600, now+3600), rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var marginReport maas.MarginSummaryReport
	require.NoError(t, common.Unmarshal(envResp.Data, &marginReport))
	assert.Equal(t, int64(320), marginReport.TotalCostQuota)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/billing/reconcile", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var reconcileResp struct {
		Results []maas.ReconciliationResult `json:"results"`
	}
	require.NoError(t, common.Unmarshal(envResp.Data, &reconcileResp))
	require.Len(t, reconcileResp.Results, 1)
	assert.False(t, reconcileResp.Results[0].Drifted)

	// Seed a stuck payment event older than 10 minutes.
	require.NoError(t, env.db.Create(&maas.PaymentEvent{
		Provider:        "stripe",
		ProviderEventID: "evt_stuck_1",
		ProviderOrderID: "ord_1",
		OrganizationID:  org.ID,
		EventType:       maas.BillingOpTypeDeposit,
		AmountQuota:     1000,
		Currency:        "USD",
		SourceAmount:    "2.00",
		State:           maas.PaymentEventStateReceived,
		CreatedAt:       now - 600,
		UpdatedAt:       now - 600,
	}).Error)
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/billing/stuck-payments?older_than_seconds=300", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var stuckResp struct {
		Items []maas.PaymentEvent `json:"items"`
		Total int64               `json:"total"`
	}
	require.NoError(t, common.Unmarshal(envResp.Data, &stuckResp))
	assert.Equal(t, int64(1), stuckResp.Total)

	// Transition outbox event to dead_letter and replay it via admin API.
	require.NoError(t, env.db.Model(&maas.OutboxEvent{}).Where("id = ?", outboxEvt.ID).Updates(map[string]any{
		"state":    maas.OutboxStateDeadLetter,
		"attempts": 10,
	}).Error)
	rec, envResp = env.doJSON(t, http.MethodPost, fmt.Sprintf("/api/maas/v1/admin/outbox/%d/replay", outboxEvt.ID), rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var replayed maas.OutboxEvent
	require.NoError(t, common.Unmarshal(envResp.Data, &replayed))
	assert.Equal(t, maas.OutboxStatePending, replayed.State)
	assert.Equal(t, 0, replayed.Attempts)
}

func TestPublishRevisionStepUpPreAuthAndProof(t *testing.T) {
	env := setupHTTPAPITest(t)

	_, rootToken, rootIdentity := env.createUserAndSession(t, "pub-stepup-root", common.RoleRootUser)
	_, commonToken, _ := env.createUserAndSession(t, "pub-stepup-common", common.RoleCommonUser)

	rec, envResp := env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-products", rootToken, nil, map[string]any{
		"product_key":   "stepup-pub",
		"name":          "StepUp Pub",
		"developer_key": "acme",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var product maas.ModelProduct
	require.NoError(t, common.Unmarshal(envResp.Data, &product))

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/catalog-models", rootToken, nil, map[string]any{
		"product_id":      product.ID,
		"public_model_id": "acme/stepup-pub",
		"visibility":      maas.VisibilityPublic,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var mdl maas.CatalogModel
	require.NoError(t, common.Unmarshal(envResp.Data, &mdl))

	validSchema := `{"modalities":["text"],"operations":[{"operation":"chat","scenario":"text_generation","input_modalities":["text"],"output_modalities":["text"]}]}`
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/catalog-models/"+mdl.PublicID+"/revisions", rootToken, nil, map[string]any{
		"revision":          "r1",
		"capability_schema": validSchema,
		"schema_version":    1,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var rev maas.ModelRevision
	require.NoError(t, common.Unmarshal(envResp.Data, &rev))
	require.NoError(t, env.db.Model(&maas.ModelRevision{}).Where("id = ?", rev.ID).Update("lifecycle", maas.RevisionLifecycleValidated).Error)

	// 1. Non-admin gets 403 forbidden before Step-Up.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", commonToken, nil, map[string]any{
		"expected_version": rev.Version,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	// 2. Missing expected_version -> 400 invalid_input before Step-Up.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", rootToken, nil, map[string]any{})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	// 3. Nonexistent revision -> 404 not_found before Step-Up.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/rev_does_not_exist/publish", rootToken, nil, map[string]any{
		"expected_version": 1,
	})
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	// 4. Stale expected_version returns 409 version_conflict WITHOUT burning single-use proof.
	proof := issueProof(t, rootIdentity, service.VerificationScopeMaaSCatalogPublish, service.MaaSCatalogPublishContext{
		RevisionID: rev.PublicID,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", rootToken, map[string]string{
		"X-Security-Proof": proof,
	}, map[string]any{
		"expected_version": rev.Version + 99,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "version_conflict", envResp.Code)

	// 5. Missing proof on valid revision & version -> 403 SECURITY_PROOF_REQUIRED.
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", rootToken, nil, map[string]any{
		"expected_version": rev.Version,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "SECURITY_PROOF_REQUIRED")

	// 6. Previously unburned proof still succeeds through Step-Up and reaches PublishRevision.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", rootToken, map[string]string{
		"X-Security-Proof": proof,
	}, map[string]any{
		"expected_version": rev.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "pricing_not_ready", envResp.Code)
}

func TestMaaSControlRoutesHaveAccessTokenSessionRules(t *testing.T) {
	env := setupHTTPAPITest(t)

	registered := map[string]bool{}
	for _, route := range env.engine.Routes() {
		if route.Path == "/api/maas/v1" || len(route.Path) > len("/api/maas/v1/") && route.Path[:len("/api/maas/v1/")] == "/api/maas/v1/" {
			key := route.Method + " " + route.Path
			registered[key] = true
			rule, ok := middleware.AccessTokenRouteRule(key)
			require.True(t, ok, "route %s missing from middleware.accessTokenRouteRules", key)
			assert.Equal(t, "session", rule.Kind(), "route %s must use accessTokenSessionRule", key)
		}
	}

	assert.Equal(t, 70, len(registered), "expected exact 70 MaaS control-plane routes")
	for _, key := range middleware.AccessTokenRouteRuleKeys() {
		if len(key) > 0 && (containsMaaSControlPath(key)) {
			assert.True(t, registered[key], "declared MaaS rule %s has no registered route", key)
		}
	}
}

func TestMaaSAdminBillingRBACAndStepUpPreChecks(t *testing.T) {
	env := setupHTTPAPITest(t)
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() {
		common.IsMasterNode = wasMaster
	})
	require.NoError(t, env.db.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(env.db))

	_, rootToken, _ := env.createUserAndSession(t, "rbac-root", common.RoleRootUser)
	catalogAdmin, catalogAdminToken, _ := env.createUserAndSession(t, "rbac-catalog-admin", common.RoleAdminUser)
	billingAdmin, billingAdminToken, billingAdminIdentity := env.createUserAndSession(t, "rbac-billing-admin", common.RoleAdminUser)

	// Grant catalogAdmin full maas.catalog:* permissions ONLY (no maas.billing:*).
	require.NoError(t, authz.SetUserPermissions(catalogAdmin.Id, authz.PermissionsMap{
		authz.ResourceMaaSCatalog: {
			authz.ActionRead:    true,
			authz.ActionWrite:   true,
			authz.ActionPublish: true,
		},
	}))
	// Grant billingAdmin maas.billing:write + maas.billing:publish.
	require.NoError(t, authz.SetUserPermissions(billingAdmin.Id, authz.PermissionsMap{
		authz.ResourceMaaSBilling: {
			authz.ActionRead:    true,
			authz.ActionWrite:   true,
			authz.ActionPublish: true,
		},
	}))

	// Create org and draft price revision as root.
	rec, envResp := env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations", rootToken, nil, map[string]any{
		"name": "RBAC Billing Org",
		"slug": "rbac-billing-org",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var org maas.Organization
	require.NoError(t, common.Unmarshal(envResp.Data, &org))

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions", rootToken, nil, map[string]any{
		"kind":        maas.PriceKindSale,
		"target_type": maas.PriceTargetModelRevision,
		"target_id":   9001,
		"revision":    "v1",
		"expression":  "p * 2.0 + c * 6.0",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var priceRev maas.PriceRevision
	require.NoError(t, common.Unmarshal(envResp.Data, &priceRev))

	// 1. maas.catalog:write user gets 403 on POST /api/maas/v1/admin/organizations/:org/billing/deposits
	// and on POST /api/maas/v1/admin/price-revisions/:price_rev/publish.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/deposits", catalogAdminToken, nil, map[string]any{
		"business_key": "dep-catalog-denied",
		"amount_quota": 100000,
		"currency":     "USD",
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions/"+priceRev.PublicID+"/publish", catalogAdminToken, nil, map[string]any{
		"expected_version": priceRev.Version,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	// 2. Deposit pre-check: invalid input (400) does NOT burn single-use proof; valid request with proof succeeds.
	depositProof := issueProof(t, billingAdminIdentity, service.VerificationScopeMaaSBillingDeposit, service.MaaSBillingDepositContext{
		OrganizationID: org.PublicID,
		AmountQuota:    100000,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/deposits", billingAdminToken, map[string]string{
		"X-Security-Proof": depositProof,
	}, map[string]any{
		"business_key": "",
		"amount_quota": 100000,
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/deposits", billingAdminToken, map[string]string{
		"X-Security-Proof": depositProof,
	}, map[string]any{
		"business_key": "dep-billing-admin-001",
		"amount_quota": 100000,
		"currency":     "USD",
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	// 3. PublishPriceRevision pre-check: stale version (409) does NOT burn single-use proof; valid version with proof succeeds.
	publishProof := issueProof(t, billingAdminIdentity, service.VerificationScopeMaaSBillingPricePublish, service.MaaSBillingPricePublishContext{
		PriceRevisionID: priceRev.PublicID,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions/"+priceRev.PublicID+"/publish", billingAdminToken, map[string]string{
		"X-Security-Proof": publishProof,
	}, map[string]any{
		"expected_version": priceRev.Version + 99,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "version_conflict", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/price-revisions/"+priceRev.PublicID+"/publish", billingAdminToken, map[string]string{
		"X-Security-Proof": publishProof,
	}, map[string]any{
		"expected_version": priceRev.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var publishedPrice maas.PriceRevision
	require.NoError(t, common.Unmarshal(envResp.Data, &publishedPrice))
	assert.Equal(t, maas.PriceStatusPublished, publishedPrice.Status)
}

func TestMaaSBatch2P1Guardrails(t *testing.T) {
	env := setupHTTPAPITest(t)
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() {
		common.IsMasterNode = wasMaster
	})
	require.NoError(t, env.db.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(env.db))

	_, rootToken, rootIdentity := env.createUserAndSession(t, "b2-root", common.RoleRootUser)
	writeAdmin, writeAdminToken, _ := env.createUserAndSession(t, "b2-write-admin", common.RoleAdminUser)
	_, ownerToken, ownerIdentity := env.createUserAndSession(t, "b2-owner", common.RoleCommonUser)
	adminMember, adminMemberToken, _ := env.createUserAndSession(t, "b2-org-admin", common.RoleCommonUser)
	outsider, _, _ := env.createUserAndSession(t, "b2-outsider", common.RoleCommonUser)

	// Grant writeAdmin maas.catalog:read + maas.catalog:write ONLY (no maas.catalog:publish).
	require.NoError(t, authz.SetUserPermissions(writeAdmin.Id, authz.PermissionsMap{
		authz.ResourceMaaSCatalog: {
			authz.ActionRead:  true,
			authz.ActionWrite: true,
		},
	}))

	// --- Setup product, model, revision, and published prices ---
	rec, envResp := env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-products", rootToken, nil, map[string]any{
		"product_key":   "b2-chat",
		"name":          "B2 Chat",
		"developer_key": "acme",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var product maas.ModelProduct
	require.NoError(t, common.Unmarshal(envResp.Data, &product))

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/catalog-models", rootToken, nil, map[string]any{
		"product_id":      product.ID,
		"public_model_id": "acme/b2-chat",
		"visibility":      maas.VisibilityPublic,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var mdl maas.CatalogModel
	require.NoError(t, common.Unmarshal(envResp.Data, &mdl))

	validSchema := `{"modalities":["text"],"operations":[{"operation":"chat","scenario":"text_generation","input_modalities":["text"],"output_modalities":["text"]}]}`
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/catalog-models/"+mdl.PublicID+"/revisions", rootToken, nil, map[string]any{
		"revision":          "r1",
		"capability_schema": validSchema,
		"schema_version":    1,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var rev maas.ModelRevision
	require.NoError(t, common.Unmarshal(envResp.Data, &rev))

	// P1 #15: publishRevision rejects draft revision BEFORE consuming single-use Step-Up proof.
	pubProof := issueProof(t, rootIdentity, service.VerificationScopeMaaSCatalogPublish, service.MaaSCatalogPublishContext{
		RevisionID: rev.PublicID,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", rootToken, map[string]string{
		"X-Security-Proof": pubProof,
	}, map[string]any{
		"expected_version": rev.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)

	// Validate revision; disabled model or disabled product also rejects BEFORE consuming proof.
	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/admin/model-revisions/"+rev.PublicID, rootToken, nil, map[string]any{
		"validate":         true,
		"expected_version": rev.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(envResp.Data, &rev))

	require.NoError(t, env.db.Model(&maas.ModelProduct{}).Where("id = ?", product.ID).Update("status", maas.CatalogStatusDisabled).Error)
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", rootToken, map[string]string{
		"X-Security-Proof": pubProof,
	}, map[string]any{
		"expected_version": rev.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)
	require.NoError(t, env.db.Model(&maas.ModelProduct{}).Where("id = ?", product.ID).Update("status", maas.CatalogStatusActive).Error)

	// Unburned proof now reaches PublishRevisionWithCAS (returns pricing_not_ready).
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", rootToken, map[string]string{
		"X-Security-Proof": pubProof,
	}, map[string]any{
		"expected_version": rev.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "pricing_not_ready", envResp.Code)

	// Create and publish sale & cost price revisions.
	pricingSvc := maas.NewPricingService(env.db, nil)
	salePrice, err := pricingSvc.CreatePriceRevision(t.Context(), maas.CreatePriceRevisionInput{
		Kind:       maas.PriceKindSale,
		TargetType: maas.PriceTargetModelRevision,
		TargetID:   rev.ID,
		Revision:   "sale-v1",
		Expression: `tier("base", p * 4 + c * 16)`,
	})
	require.NoError(t, err)
	salePrice, err = pricingSvc.PublishPriceRevision(t.Context(), salePrice.PublicID, salePrice.Version)
	require.NoError(t, err)

	costPrice, err := pricingSvc.CreatePriceRevision(t.Context(), maas.CreatePriceRevisionInput{
		Kind:       maas.PriceKindCost,
		TargetType: maas.PriceTargetModelRevision,
		TargetID:   rev.ID,
		Revision:   "cost-v1",
		Expression: `tier("base", p * 1 + c * 5)`,
	})
	require.NoError(t, err)
	costPrice, err = pricingSvc.PublishPriceRevision(t.Context(), costPrice.PublicID, costPrice.Version)
	require.NoError(t, err)

	// P1 #13: POST /admin/model-revisions/:revision/bindings enforces MaaSCatalogPublish for subsidy_approved=1
	// and persists cost_price_revision_id, subsidy_approved, max_cost_per_operation.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/bindings", writeAdminToken, nil, map[string]any{
		"channel_id":             11,
		"upstream_model":         "b2-upstream",
		"protocol":               "openai",
		"cost_price_revision_id": costPrice.ID,
		"subsidy_approved":       1,
		"max_cost_per_operation": 50000,
		"operation_scenarios":    []map[string]string{{"operation": "chat", "scenario": "text_generation"}},
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/bindings", rootToken, nil, map[string]any{
		"channel_id":             11,
		"upstream_model":         "b2-upstream",
		"protocol":               "openai",
		"cost_price_revision_id": costPrice.ID,
		"subsidy_approved":       1,
		"max_cost_per_operation": 50000,
		"operation_scenarios":    []map[string]string{{"operation": "chat", "scenario": "text_generation"}},
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var binding maas.EndpointBinding
	require.NoError(t, common.Unmarshal(envResp.Data, &binding))
	assert.Equal(t, costPrice.ID, binding.CostPriceRevisionID)
	assert.Equal(t, 1, binding.SubsidyApproved)
	assert.Equal(t, int64(50000), binding.MaxCostPerOperation)

	// P1 #15: Published revision binding immutability & last-active-binding guard.
	require.NoError(t, env.db.Model(&maas.ModelRevision{}).Where("id = ?", rev.ID).Updates(map[string]any{
		"sale_price_revision_id": salePrice.ID,
		"lifecycle":              maas.RevisionLifecyclePublished,
	}).Error)

	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/admin/endpoint-bindings/"+binding.PublicID, rootToken, nil, map[string]any{
		"channel_id":       99,
		"expected_version": binding.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/admin/endpoint-bindings/"+binding.PublicID, rootToken, nil, map[string]any{
		"upstream_model":   "other-upstream",
		"expected_version": binding.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/admin/endpoint-bindings/"+binding.PublicID, rootToken, nil, map[string]any{
		"execution_config": map[string]any{"timeout_ms": 5000},
		"expected_version": binding.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/admin/endpoint-bindings/"+binding.PublicID, rootToken, nil, map[string]any{
		"status":           maas.BindingStatusDisabled,
		"expected_version": binding.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)

	// --- Tenant lifecycle guardrails + Step-Up pre-checks + P1 #14 operation key scope ---
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations", ownerToken, nil, map[string]any{
		"name": "B2 Org",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var org orgSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &org))

	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": adminMember.Id,
		"role":    maas.OrgRoleAdmin,
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	// OrgRoleAdmin cannot change org status (403).
	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/organizations/"+org.PublicID, adminMemberToken, nil, map[string]any{
		"status":           maas.StatusSuspended,
		"expected_version": org.Version,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/projects", ownerToken, nil, map[string]any{
		"name": "B2 Project",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var proj projectSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &proj))

	// UpdateProject rejected when parent org is suspended (409).
	require.NoError(t, env.db.Model(&maas.Organization{}).Where("id = ?", org.ID).Update("status", maas.StatusSuspended).Error)
	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/projects/"+proj.PublicID, ownerToken, nil, map[string]any{
		"name":             "B2 Project Renamed",
		"expected_version": proj.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)
	require.NoError(t, env.db.Model(&maas.Organization{}).Where("id = ?", org.ID).Update("status", maas.StatusActive).Error)

	// Archived -> active transition rejected on both org and project (409).
	require.NoError(t, env.db.Model(&maas.Project{}).Where("id = ?", proj.ID).Update("status", maas.CatalogStatusArchived).Error)
	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/projects/"+proj.PublicID, ownerToken, nil, map[string]any{
		"status":           maas.StatusActive,
		"expected_version": proj.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)
	require.NoError(t, env.db.Model(&maas.Project{}).Where("id = ?", proj.ID).Update("status", maas.StatusActive).Error)

	require.NoError(t, env.db.Model(&maas.Organization{}).Where("id = ?", org.ID).Update("status", maas.CatalogStatusArchived).Error)
	rec, envResp = env.doJSON(t, http.MethodPatch, "/api/maas/v1/organizations/"+org.PublicID, ownerToken, nil, map[string]any{
		"status":           maas.StatusActive,
		"expected_version": org.Version,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)
	require.NoError(t, env.db.Model(&maas.Organization{}).Where("id = ?", org.ID).Update("status", maas.StatusActive).Error)

	// P1 #15: createProjectKey validates ExpiresAt and Scopes BEFORE consuming single-use proof.
	keyProof1 := issueProof(t, ownerIdentity, service.VerificationScopeMaaSKeyCreate, service.MaaSKeyCreateContext{
		ProjectID: proj.PublicID,
		Name:      "b2-key-1",
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
		"X-Security-Proof": keyProof1,
	}, map[string]any{
		"name":       "b2-key-1",
		"expires_at": int64(1),
		"scopes":     []map[string]any{},
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
		"X-Security-Proof": keyProof1,
	}, map[string]any{
		"name": "b2-key-1",
		"scopes": []map[string]any{
			{
				"model_id":            mdl.PublicID,
				"operation_scenarios": []map[string]string{{"operation": "chat", "scenario": "text_generation"}},
			},
		},
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	// Same proof still works for a valid key creation!
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
		"X-Security-Proof": keyProof1,
	}, map[string]any{
		"name":   "b2-key-1",
		"scopes": []map[string]any{},
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var key1 maas.CreateProjectKeyResult
	require.NoError(t, common.Unmarshal(envResp.Data, &key1))

	keyProof2 := issueProof(t, ownerIdentity, service.VerificationScopeMaaSKeyCreate, service.MaaSKeyCreateContext{
		ProjectID: proj.PublicID,
		Name:      "b2-key-2",
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
		"X-Security-Proof": keyProof2,
	}, map[string]any{
		"name":   "b2-key-2",
		"scopes": []map[string]any{},
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var key2 maas.CreateProjectKeyResult
	require.NoError(t, common.Unmarshal(envResp.Data, &key2))

	// P1 #14: GET /maas/v1/operations/:operation enforces ProjectKeyID ownership (404 for another key in same project).
	var key1Row maas.ProjectKey
	require.NoError(t, env.db.Where("public_id = ?", key1.Key.PublicID).First(&key1Row).Error)
	opSvc := maas.NewOperationService(env.db)
	op, _, err := opSvc.AdmitOperation(t.Context(), maas.AdmitOperationInput{
		OrganizationID:     org.ID,
		ProjectID:          proj.ID,
		ProjectKeyID:       key1Row.ID,
		OperationType:      "chat",
		Scenario:           "text_generation",
		RequestedModel:     mdl.PublicModelID,
		CatalogModelID:     mdl.ID,
		ResolvedRevisionID: rev.ID,
		SalePriceRevID:     salePrice.ID,
		PayloadHash:        maas.SHA256Hex("b2-scope-check"),
		MaxChargeQuota:     1000,
	})
	require.NoError(t, err)

	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/operations/"+op.PublicID, key1.RawKey, nil, nil)
	assert.Equal(t, http.StatusOK, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/operations/"+op.PublicID, key2.RawKey, nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	// P1 #15: transferOwnership validates ExpectedVersion and active TargetUserID BEFORE consuming proof.
	transferProof := issueProof(t, ownerIdentity, service.VerificationScopeMaaSOrgTransferOwnership, service.MaaSOrgTransferOwnershipContext{
		OrganizationID: org.PublicID,
		TargetUserID:   adminMember.Id,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/transfer-ownership", ownerToken, map[string]string{
		"X-Security-Proof": transferProof,
	}, map[string]any{
		"target_user_id":   adminMember.Id,
		"expected_version": org.Version + 99,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "version_conflict", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/transfer-ownership", ownerToken, nil, map[string]any{
		"target_user_id":   outsider.Id,
		"expected_version": org.Version,
	})
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	// Previously unburned transferProof now succeeds on valid transfer.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/transfer-ownership", ownerToken, map[string]string{
		"X-Security-Proof": transferProof,
	}, map[string]any{
		"target_user_id":   adminMember.Id,
		"expected_version": org.Version,
	})
	require.Equal(t, http.StatusOK, rec.Code)
}

func containsMaaSControlPath(ruleKey string) bool {
	return len(ruleKey) > 0 && (bytes.Contains([]byte(ruleKey), []byte(" /api/maas/v1/")) || bytes.HasSuffix([]byte(ruleKey), []byte(" /api/maas/v1")))
}

func TestMaaSP3AssetsJobsAndOptionCEndpoints(t *testing.T) {
	t.Setenv("MAAS_ASSET_STORAGE_DIR", t.TempDir())

	var capturedChannelQuery string
	var capturedChannelLimit int
	var capturedStripeInput StripeCheckoutInput

	env := setupHTTPAPITest(t, ControlRouteOptions{
		ChannelLister: func(_ context.Context, query string, limit int) ([]ChannelPickerItem, error) {
			capturedChannelQuery = query
			capturedChannelLimit = limit
			return []ChannelPickerItem{
				{ID: 7, Name: "openai-image-prod", Type: 1, Status: 1, Models: []string{"gpt-image-1", "dall-e-3"}},
			}, nil
		},
		StripeCheckoutCreator: func(_ context.Context, input StripeCheckoutInput) (*StripeCheckoutResult, error) {
			capturedStripeInput = input
			return &StripeCheckoutResult{
				CheckoutURL: "https://checkout.stripe.com/c/pay/cs_test_maas_123",
				SessionID:   "cs_test_maas_123",
			}, nil
		},
	})

	_, rootToken, _ := env.createUserAndSession(t, "p3-root", common.RoleRootUser)
	ownerUser, ownerToken, ownerIdentity := env.createUserAndSession(t, "p3-owner", common.RoleCommonUser)
	billingUser, billingToken, _ := env.createUserAndSession(t, "p3-billing", common.RoleCommonUser)

	// Create organization, project, and add billing member.
	tenantSvc := maas.NewTenantService(env.db)
	orgDetail, err := tenantSvc.CreateOrganization(t.Context(), ownerUser.Id, maas.CreateOrganizationInput{Name: "P3 Media Org"})
	require.NoError(t, err)
	org := orgDetail.Organization
	_, err = tenantSvc.AddOrganizationMember(t.Context(), ownerUser.Id, org.PublicID, maas.AddOrganizationMemberInput{
		UserID: billingUser.Id,
		Role:   maas.OrgRoleBilling,
	})
	require.NoError(t, err)
	projDetail, err := tenantSvc.CreateProject(t.Context(), ownerUser.Id, org.PublicID, maas.CreateProjectInput{Name: "P3 Image Studio"})
	require.NoError(t, err)
	proj := projDetail.Project

	// Fund organization ledger account so image job admission succeeds.
	ledgerSvc := maas.NewLedgerService(env.db, nil)
	_, err = ledgerSvc.Deposit(t.Context(), maas.DepositInput{
		OrganizationID: org.ID,
		BusinessKey:    "p3-httpapi-seed-deposit",
		AmountQuota:    500_000,
		Currency:       "USD",
		SourceAmount:   "1.00",
	})
	require.NoError(t, err)

	// --- Option C: GET /api/maas/v1/admin/organizations ---
	rec, envResp := env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/organizations?q=media&page=1&size=50", ownerToken, nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/organizations?q=media&page=1&size=50", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var orgPage PageResponse[AdminOrganizationItem]
	require.NoError(t, common.Unmarshal(envResp.Data, &orgPage))
	require.Equal(t, int64(1), orgPage.Total)
	require.Len(t, orgPage.Items, 1)
	assert.Equal(t, org.PublicID, orgPage.Items[0].PublicID)
	assert.Equal(t, "P3 Media Org", orgPage.Items[0].Name)
	assert.Equal(t, maas.StatusActive, orgPage.Items[0].Status)
	assert.Equal(t, "USD", orgPage.Items[0].Currency)
	assert.Equal(t, int64(500_000), orgPage.Items[0].AvailableQuota)

	// --- Option C: GET /api/maas/v1/admin/channels ---
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/channels?q=image&limit=25", ownerToken, nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/channels?q=image&limit=25", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "image", capturedChannelQuery)
	assert.Equal(t, 25, capturedChannelLimit)
	var chanResp struct {
		Items []ChannelPickerItem `json:"items"`
		Total int64               `json:"total"`
	}
	require.NoError(t, common.Unmarshal(envResp.Data, &chanResp))
	require.Equal(t, int64(1), chanResp.Total)
	require.Len(t, chanResp.Items, 1)
	assert.Equal(t, 7, chanResp.Items[0].ID)
	assert.Equal(t, []string{"gpt-image-1", "dall-e-3"}, chanResp.Items[0].Models)

	// --- Option C: POST /api/maas/v1/organizations/:org/billing/stripe-checkout ---
	// Billing role is read-only and must be forbidden from starting checkout.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/billing/stripe-checkout", billingToken, nil, map[string]any{
		"amount_usd": 25.5,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, "forbidden", envResp.Code)

	// Invalid amount rejected with 400.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/billing/stripe-checkout", ownerToken, nil, map[string]any{
		"amount_usd": 0,
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	// Owner succeeds and receives checkout_url + session_id.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/billing/stripe-checkout", ownerToken, nil, map[string]any{
		"amount_usd":  49.99,
		"success_url": "https://console.example.com/maas?ok=1",
		"cancel_url":  "https://console.example.com/maas?cancel=1",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var checkoutRes StripeCheckoutResult
	require.NoError(t, common.Unmarshal(envResp.Data, &checkoutRes))
	assert.Equal(t, "https://checkout.stripe.com/c/pay/cs_test_maas_123", checkoutRes.CheckoutURL)
	assert.Equal(t, "cs_test_maas_123", checkoutRes.SessionID)
	assert.Equal(t, org.PublicID, capturedStripeInput.OrganizationPublicID)
	assert.Equal(t, ownerUser.Id, capturedStripeInput.ActorUserID)
	assert.InDelta(t, 49.99, capturedStripeInput.AmountUSD, 0.0001)

	// Publish an image.generate catalog model + binding + sale/cost pricing + project keys.
	catSvc := maas.NewCatalogService(env.db)
	prod, err := catSvc.CreateProduct(t.Context(), maas.CreateProductInput{
		ProductKey:   "p3-image-prod",
		Name:         "P3 Image Product",
		DeveloperKey: "openai",
		Status:       maas.CatalogStatusActive,
	})
	require.NoError(t, err)
	mdl, err := catSvc.CreateCatalogModel(t.Context(), maas.CreateCatalogModelInput{
		PublicModelID: "p3-image-gen-1",
		ProductID:     prod.ID,
		Visibility:    maas.VisibilityPublic,
		Status:        maas.CatalogStatusActive,
	})
	require.NoError(t, err)
	imgSchema := `{"modalities":["image"],"operations":[{"operation":"image.generate","scenario":"image_generation","input_modalities":["text"],"output_modalities":["image"]}]}`
	rev, err := catSvc.CreateRevision(t.Context(), mdl.PublicID, maas.CreateRevisionInput{
		Revision:         "2026-12-05",
		CapabilitySchema: imgSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)

	pricingSvc := maas.NewPricingService(env.db, nil)
	salePrice, err := pricingSvc.CreatePriceRevision(t.Context(), maas.CreatePriceRevisionInput{
		Kind:         maas.PriceKindSale,
		TargetType:   maas.PriceTargetModelRevision,
		TargetID:     rev.ID,
		Revision:     "sale-v1",
		Currency:     "USD",
		Unit:         "task",
		RoundingMode: maas.RoundingModeCeil,
		Expression:   `tier("base", image_count * 0.04)`,
	})
	require.NoError(t, err)
	salePrice, err = pricingSvc.PublishPriceRevision(t.Context(), salePrice.PublicID, salePrice.Version)
	require.NoError(t, err)

	rev, err = catSvc.UpdateOrValidateRevision(t.Context(), rev.PublicID, maas.UpdateRevisionInput{
		SalePriceRevisionID: &salePrice.ID,
		Validate:            true,
		ExpectedVersion:     rev.Version,
	})
	require.NoError(t, err)

	binding, err := catSvc.CreateBinding(t.Context(), rev.PublicID, maas.CreateBindingInput{
		OperationScenarios: []maas.OperationScenario{{Operation: maas.OperationImageGenerate, Scenario: "image_generation"}},
		ChannelID:          7,
		UpstreamModel:      "gpt-image-1",
		Protocol:           "openai_image",
		Status:             maas.CatalogStatusActive,
	})
	require.NoError(t, err)
	costPrice, err := pricingSvc.CreatePriceRevision(t.Context(), maas.CreatePriceRevisionInput{
		Kind:         maas.PriceKindCost,
		TargetType:   maas.PriceTargetEndpointBinding,
		TargetID:     binding.ID,
		Revision:     "cost-v1",
		Currency:     "USD",
		Unit:         "task",
		RoundingMode: maas.RoundingModeCeil,
		Expression:   `tier("base", image_count * 0.02)`,
	})
	require.NoError(t, err)
	costPrice, err = pricingSvc.PublishPriceRevision(t.Context(), costPrice.PublicID, costPrice.Version)
	require.NoError(t, err)
	binding, err = catSvc.UpdateBinding(t.Context(), binding.PublicID, maas.UpdateBindingInput{
		CostPriceRevisionID: &costPrice.ID,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)
	nowUnix := time.Now().Unix()
	require.NoError(t, env.db.Create(&maas.CapabilityVerification{
		BindingID:         binding.ID,
		Operation:         maas.OperationImageGenerate,
		Scenario:          "image_generation",
		EvidenceKind:      maas.EvidenceKindContractTest,
		EvidenceRef:       "p3-httpapi-contract-test",
		ContractHash:      rev.SchemaHash,
		ConfigFingerprint: binding.ConfigFingerprint,
		Result:            maas.VerificationResultPassed,
		VerifiedAt:        nowUnix - 5,
		ExpiresAt:         nowUnix + 3600,
		CreatedAt:         nowUnix,
	}).Error)
	_, err = catSvc.PublishRevisionWithCAS(t.Context(), rev.PublicID, rev.Version)
	require.NoError(t, err)

	// Enable the image model in the project's model policy (fail-closed by default).
	rec, _ = env.doJSON(t, http.MethodPut, "/api/maas/v1/projects/"+proj.PublicID+"/model-policies/"+mdl.PublicID, ownerToken, nil, map[string]any{
		"status":              maas.StatusActive,
		"operation_scenarios": []map[string]string{{"operation": maas.OperationImageGenerate, "scenario": "image_generation"}},
	})
	require.Equal(t, http.StatusOK, rec.Code)

	// Create two project keys (key1 and key2) in the same project.
	createKey := func(name string) maas.CreateProjectKeyResult {
		proof := issueProof(t, ownerIdentity, service.VerificationScopeMaaSKeyCreate, service.MaaSKeyCreateContext{
			ProjectID: proj.PublicID,
			Name:      name,
		})
		r, e := env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
			"X-Security-Proof": proof,
		}, map[string]any{
			"name": name,
			"scopes": []map[string]any{
				{
					"model_id":            mdl.PublicID,
					"operation_scenarios": []map[string]string{{"operation": maas.OperationImageGenerate, "scenario": "image_generation"}},
				},
			},
		})
		require.Equal(t, http.StatusCreated, r.Code)
		var out maas.CreateProjectKeyResult
		require.NoError(t, common.Unmarshal(e.Data, &out))
		return out
	}
	key1 := createKey("p3-key-1")
	key2 := createKey("p3-key-2")

	// --- P3 Assets: upload-intent -> signed PUT -> complete -> list/get -> download-url -> signed GET -> delete ---
	// Unauthenticated upload-intent rejected with 401.
	rec, _ = env.doJSON(t, http.MethodPost, "/maas/v1/assets/upload-intents", "", nil, map[string]any{
		"kind":      maas.AssetKindInput,
		"mime_type": "image/png",
	})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/assets/upload-intents", key1.RawKey, nil, map[string]any{
		"kind":       maas.AssetKindInput,
		"mime_type":  "image/png",
		"size_bytes": 11,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, cacheControlPrivateNoStore, rec.Header().Get("Cache-Control"))
	var intent maas.UploadIntentView
	require.NoError(t, common.Unmarshal(envResp.Data, &intent))
	require.NotEmpty(t, intent.Asset.PublicID)
	require.NotEmpty(t, intent.UploadToken)
	assert.Contains(t, intent.UploadURL, "/maas/v1/assets/"+intent.Asset.PublicID+"/upload?token=")

	// Signed upload without token fails 401.
	putReq := httptest.NewRequest(http.MethodPut, "/maas/v1/assets/"+intent.Asset.PublicID+"/upload", bytes.NewReader([]byte("hello-image")))
	putRec := httptest.NewRecorder()
	env.engine.ServeHTTP(putRec, putReq)
	assert.Equal(t, http.StatusUnauthorized, putRec.Code)

	// Signed upload with token (no Bearer header!) succeeds.
	putReq = httptest.NewRequest(http.MethodPut, intent.UploadURL, bytes.NewReader([]byte("hello-image")))
	putReq.Header.Set("Content-Type", "image/png")
	putRec = httptest.NewRecorder()
	env.engine.ServeHTTP(putRec, putReq)
	require.Equal(t, http.StatusOK, putRec.Code)

	// Complete upload.
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/assets/"+intent.Asset.PublicID+"/complete", key1.RawKey, nil, map[string]any{
		"width":  512,
		"height": 512,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var completedAsset maas.AssetView
	require.NoError(t, common.Unmarshal(envResp.Data, &completedAsset))
	assert.Equal(t, maas.DeliveryStateReady, completedAsset.DeliveryState)
	assert.Equal(t, maas.AssetValidationValidated, completedAsset.ValidationState)
	assert.Equal(t, int64(11), completedAsset.SizeBytes)

	// List & Get assets.
	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/assets?page=1&size=10", key1.RawKey, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var assetPage maas.PageResponse[maas.AssetView]
	require.NoError(t, common.Unmarshal(envResp.Data, &assetPage))
	require.Equal(t, int64(1), assetPage.Total)
	assert.Equal(t, intent.Asset.PublicID, assetPage.Items[0].PublicID)

	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/assets/"+intent.Asset.PublicID, key1.RawKey, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	// Issue download URL and fetch bytes via signed GET (no Bearer header!).
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/assets/"+intent.Asset.PublicID+"/download-url", key1.RawKey, nil, map[string]any{
		"audience": maas.AssetDownloadAudienceUser,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var dlView maas.DownloadURLView
	require.NoError(t, common.Unmarshal(envResp.Data, &dlView))
	assert.Contains(t, dlView.URL, "/maas/v1/assets/"+intent.Asset.PublicID+"/download?token=")

	dlReq := httptest.NewRequest(http.MethodGet, dlView.URL, nil)
	dlRec := httptest.NewRecorder()
	env.engine.ServeHTTP(dlRec, dlReq)
	require.Equal(t, http.StatusOK, dlRec.Code)
	assert.Equal(t, cacheControlPrivateNoStore, dlRec.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", dlRec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "hello-image", dlRec.Body.String())

	// Delete asset.
	rec, _ = env.doJSON(t, http.MethodDelete, "/maas/v1/assets/"+intent.Asset.PublicID, key1.RawKey, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/assets/"+intent.Asset.PublicID, key1.RawKey, nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// --- P3 Jobs: POST /maas/v1/jobs, GET /maas/v1/jobs, GET /maas/v1/jobs/:job ---
	// Missing Idempotency-Key fails 400.
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, nil, map[string]any{
		"model_id":    "p3-image-gen-1",
		"operation":   maas.OperationImageGenerate,
		"scenario":    "image_generation",
		"image_count": 2,
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	// Negative n and negative image_count fail 400 invalid_input.
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p3-job-neg-n",
	}, map[string]any{
		"model_id":  "p3-image-gen-1",
		"operation": maas.OperationImageGenerate,
		"scenario":  "image_generation",
		"n":         -1,
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p3-job-neg-count",
	}, map[string]any{
		"model_id":    "p3-image-gen-1",
		"operation":   maas.OperationImageGenerate,
		"scenario":    "image_generation",
		"image_count": -2,
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	// Valid async job creation with Idempotency-Key header returns 201.
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p3-job-idem-1",
	}, map[string]any{
		"model_id":    "p3-image-gen-1",
		"operation":   maas.OperationImageGenerate,
		"scenario":    "image_generation",
		"image_count": 2,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, cacheControlPrivateNoStore, rec.Header().Get("Cache-Control"))
	var createdJob maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &createdJob))
	require.NotEmpty(t, createdJob.ID)
	assert.Equal(t, maas.OperationImageGenerate, createdJob.OperationType)
	assert.False(t, createdJob.Replayed)

	// Replaying same Idempotency-Key returns 200 with Replayed=true and same ID.
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p3-job-idem-1",
	}, map[string]any{
		"model_id":    "p3-image-gen-1",
		"operation":   maas.OperationImageGenerate,
		"scenario":    "image_generation",
		"image_count": 2,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var replayedJob maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &replayedJob))
	assert.Equal(t, createdJob.ID, replayedJob.ID)
	assert.True(t, replayedJob.Replayed)

	// List jobs for key1.
	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/jobs?page=1&size=10", key1.RawKey, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var jobsPage maas.PageResponse[maas.JobView]
	require.NoError(t, common.Unmarshal(envResp.Data, &jobsPage))
	require.Equal(t, int64(1), jobsPage.Total)
	assert.Equal(t, createdJob.ID, jobsPage.Items[0].ID)

	// Get job succeeds for key1, returns 404 for key2 (project-key isolation).
	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/jobs/"+createdJob.ID, key1.RawKey, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/jobs/"+createdJob.ID, key2.RawKey, nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)
}

func TestMaaSP4VideoJobsCancelRetryCacheAndAdminReconcile(t *testing.T) {
	env := setupHTTPAPITest(t)

	_, rootToken, rootIdentity := env.createUserAndSession(t, "p4-root", common.RoleRootUser)
	_, ownerToken, ownerIdentity := env.createUserAndSession(t, "p4-owner", common.RoleCommonUser)
	viewerUser, viewerToken, _ := env.createUserAndSession(t, "p4-viewer", common.RoleCommonUser)

	// Create org, project, add viewer member, and fund org account.
	rec, envResp := env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations", ownerToken, nil, map[string]any{
		"name": "P4 Video Org",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var org orgSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &org))

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/projects", ownerToken, nil, map[string]any{
		"name": "P4 Video Project",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var proj projectSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &proj))

	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": viewerUser.Id,
		"role":    maas.OrgRoleMember,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/members", ownerToken, nil, map[string]any{
		"user_id": viewerUser.Id,
		"role":    maas.ProjectRoleViewer,
	})
	require.Equal(t, http.StatusCreated, rec.Code)

	ledgerSvc := maas.NewLedgerService(env.db, nil)
	_, err := ledgerSvc.Deposit(t.Context(), maas.DepositInput{
		BusinessKey:    "p4-httpapi-deposit-1",
		OrganizationID: org.ID,
		AmountQuota:    20_000_000,
		Currency:       "USD",
	})
	require.NoError(t, err)

	// Setup published video catalog model + binding + sale/cost pricing + verification.
	catSvc := maas.NewCatalogService(env.db)
	pricingSvc := maas.NewPricingService(env.db, nil)

	prod, err := catSvc.CreateProduct(t.Context(), maas.CreateProductInput{
		ProductKey:   "p4-video-prod",
		Name:         "P4 Video Gen",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)
	mdl, err := catSvc.CreateCatalogModel(t.Context(), maas.CreateCatalogModelInput{
		ProductID:     prod.ID,
		PublicModelID: "p4-video-gen-1",
		Visibility:    maas.VisibilityPublic,
	})
	require.NoError(t, err)
	rev, err := catSvc.CreateRevision(t.Context(), mdl.PublicID, maas.CreateRevisionInput{
		Revision: "v1",
		CapabilitySchema: `{
			"modalities":["text","video"],
			"operations":[{"operation":"video.generate","scenario":"text_to_video","input_modalities":["text"],"output_modalities":["video"]}]
		}`,
		SchemaVersion: 1,
	})
	require.NoError(t, err)
	salePrice, err := pricingSvc.CreatePriceRevision(t.Context(), maas.CreatePriceRevisionInput{
		Kind:         maas.PriceKindSale,
		TargetType:   maas.PriceTargetModelRevision,
		TargetID:     rev.ID,
		Revision:     "sale-v1",
		Currency:     "USD",
		Unit:         "task",
		RoundingMode: maas.RoundingModeCeil,
		Expression:   `u("seconds") * 0.10`,
	})
	require.NoError(t, err)
	salePrice, err = pricingSvc.PublishPriceRevision(t.Context(), salePrice.PublicID, salePrice.Version)
	require.NoError(t, err)
	rev, err = catSvc.UpdateOrValidateRevision(t.Context(), rev.PublicID, maas.UpdateRevisionInput{
		SalePriceRevisionID: &salePrice.ID,
		Validate:            true,
		ExpectedVersion:     rev.Version,
	})
	require.NoError(t, err)
	binding, err := catSvc.CreateBinding(t.Context(), rev.PublicID, maas.CreateBindingInput{
		ChannelID:          21,
		UpstreamModel:      "sora-2",
		OperationScenarios: []maas.OperationScenario{{Operation: maas.OperationVideoGenerate, Scenario: "text_to_video"}},
		Protocol:           "openai_video",
		Status:             maas.CatalogStatusActive,
	})
	require.NoError(t, err)
	costPrice, err := pricingSvc.CreatePriceRevision(t.Context(), maas.CreatePriceRevisionInput{
		Kind:         maas.PriceKindCost,
		TargetType:   maas.PriceTargetEndpointBinding,
		TargetID:     binding.ID,
		Revision:     "cost-v1",
		Currency:     "USD",
		Unit:         "task",
		RoundingMode: maas.RoundingModeCeil,
		Expression:   `u("seconds") * 0.04`,
	})
	require.NoError(t, err)
	costPrice, err = pricingSvc.PublishPriceRevision(t.Context(), costPrice.PublicID, costPrice.Version)
	require.NoError(t, err)
	binding, err = catSvc.UpdateBinding(t.Context(), binding.PublicID, maas.UpdateBindingInput{
		CostPriceRevisionID: &costPrice.ID,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)
	nowUnix := time.Now().Unix()
	require.NoError(t, env.db.Create(&maas.CapabilityVerification{
		BindingID:         binding.ID,
		Operation:         maas.OperationVideoGenerate,
		Scenario:          "text_to_video",
		EvidenceKind:      maas.EvidenceKindContractTest,
		EvidenceRef:       "p4-httpapi-contract-test",
		ContractHash:      rev.SchemaHash,
		ConfigFingerprint: binding.ConfigFingerprint,
		Result:            maas.VerificationResultPassed,
		VerifiedAt:        nowUnix - 5,
		ExpiresAt:         nowUnix + 3600,
		CreatedAt:         nowUnix,
	}).Error)
	_, err = catSvc.PublishRevisionWithCAS(t.Context(), rev.PublicID, rev.Version)
	require.NoError(t, err)

	rec, _ = env.doJSON(t, http.MethodPut, "/api/maas/v1/projects/"+proj.PublicID+"/model-policies/"+mdl.PublicID, ownerToken, nil, map[string]any{
		"status":              maas.StatusActive,
		"operation_scenarios": []map[string]string{{"operation": maas.OperationVideoGenerate, "scenario": "text_to_video"}},
	})
	require.Equal(t, http.StatusOK, rec.Code)

	createKey := func(name string) maas.CreateProjectKeyResult {
		proof := issueProof(t, ownerIdentity, service.VerificationScopeMaaSKeyCreate, service.MaaSKeyCreateContext{
			ProjectID: proj.PublicID,
			Name:      name,
		})
		r, e := env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
			"X-Security-Proof": proof,
		}, map[string]any{
			"name": name,
			"scopes": []map[string]any{
				{
					"model_id":            mdl.PublicID,
					"operation_scenarios": []map[string]string{{"operation": maas.OperationVideoGenerate, "scenario": "text_to_video"}},
				},
			},
		})
		require.Equal(t, http.StatusCreated, r.Code)
		var out maas.CreateProjectKeyResult
		require.NoError(t, common.Unmarshal(e.Data, &out))
		return out
	}
	key1 := createKey("p4-key-1")
	key2 := createKey("p4-key-2")

	// 1. Video job create via POST /maas/v1/jobs (reject out-of-bounds duration, accept valid duration_seconds).
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p4-vid-bad-dur",
	}, map[string]any{
		"model_id":         "p4-video-gen-1",
		"operation":        maas.OperationVideoGenerate,
		"scenario":         "text_to_video",
		"duration_seconds": 301,
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p4-vid-1",
	}, map[string]any{
		"model_id":         "p4-video-gen-1",
		"operation":        maas.OperationVideoGenerate,
		"scenario":         "text_to_video",
		"duration_seconds": 5,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var vidJob maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &vidJob))
	require.NotEmpty(t, vidJob.ID)
	assert.Equal(t, maas.OperationVideoGenerate, vidJob.OperationType)
	assert.Equal(t, 3, vidJob.PollAfterSeconds)

	// 2. GET /maas/v1/jobs/:job emits ETag & X-MaaS-Poll-After, supports 304 Not Modified,
	//    and enforces ProjectKey isolation strictly BEFORE 304 even on cache hit.
	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/jobs/"+vidJob.ID, key1.RawKey, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	etag := rec.Header().Get("ETag")
	require.Equal(t, fmt.Sprintf(`W/"%s-v%d"`, vidJob.ID, vidJob.Version), etag)
	assert.Equal(t, "3", rec.Header().Get("X-MaaS-Poll-After"))

	rec, _ = env.doJSON(t, http.MethodGet, "/maas/v1/jobs/"+vidJob.ID, key1.RawKey, map[string]string{
		"If-None-Match": etag,
	}, nil)
	assert.Equal(t, http.StatusNotModified, rec.Code)
	assert.Equal(t, etag, rec.Header().Get("ETag"))

	// key2 in the same project MUST receive 404 even with matching If-None-Match on warm cache!
	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/jobs/"+vidJob.ID, key2.RawKey, map[string]string{
		"If-None-Match": etag,
	}, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	// 3. POST /maas/v1/jobs/:job/cancel: viewer forbidden, key2 not found, key1 transitions to cancel_requested & invalidates cache.
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs/"+vidJob.ID+"/cancel?project_id="+proj.PublicID, viewerToken, nil, map[string]any{"reason": "viewer attempt"})
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs/"+vidJob.ID+"/cancel", key2.RawKey, nil, map[string]any{"reason": "other key"})
	assert.Equal(t, http.StatusNotFound, rec.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs/"+vidJob.ID+"/cancel", key1.RawKey, nil, map[string]any{"reason": "user requested"})
	require.Equal(t, http.StatusOK, rec.Code)
	var cancelledJob maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &cancelledJob))
	assert.Equal(t, maas.ExecStateCancelRequested, cancelledJob.ExecutionState)
	assert.Greater(t, cancelledJob.Version, vidJob.Version)

	// Old ETag must NOT return 304 after cancel invalidated the cache.
	rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/jobs/"+vidJob.ID, key1.RawKey, map[string]string{
		"If-None-Match": etag,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotEqual(t, etag, rec.Header().Get("ETag"))

	// 4. Create second video job, mark outcome_unknown -> retry MUST be blocked (409).
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p4-vid-unknown-1",
	}, map[string]any{
		"model_id":  "p4-video-gen-1",
		"operation": maas.OperationVideoGenerate,
		"scenario":  "text_to_video",
		"seconds":   6,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var unknownJob maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &unknownJob))

	var unknownAttempt maas.OperationAttempt
	require.NoError(t, env.db.Where("operation_id = ?", unknownJob.OperationID).First(&unknownAttempt).Error)
	jobSvc := maas.NewJobService(env.db, nil)
	require.NoError(t, jobSvc.MarkJobOutcomeUnknown(t.Context(), org.ID, unknownJob.OperationID, unknownAttempt.ID, "provider submit timeout"))

	// Retry missing Idempotency-Key -> 400.
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs/"+unknownJob.ID+"/retry", key1.RawKey, nil, nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Retry on outcome_unknown -> 409 conflict!
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs/"+unknownJob.ID+"/retry", key1.RawKey, map[string]string{
		"Idempotency-Key": "p4-retry-blocked-1",
	}, nil)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)

	// 5. Admin Step-Up MFA reconcile-unknown:
	//    - Non-admin forbidden (403).
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/operations/"+unknownJob.ID+"/reconcile-unknown", ownerToken, nil, map[string]any{
		"decision": "confirm_failed_release",
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)

	//    - Pre-check BEFORE consuming proof: calling on non-outcome_unknown op returns 409 without consuming proof.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/operations/"+vidJob.ID+"/reconcile-unknown", rootToken, nil, map[string]any{
		"decision": "confirm_failed_release",
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)

	//    - Missing Step-Up proof on outcome_unknown op returns 403 SECURITY_PROOF_REQUIRED.
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/operations/"+unknownJob.ID+"/reconcile-unknown", rootToken, nil, map[string]any{
		"decision": "confirm_failed_release",
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "SECURITY_PROOF_REQUIRED")

	//    - Valid Step-Up proof succeeds (confirm_failed_release -> failed).
	reconcileProof := issueProof(t, rootIdentity, service.VerificationScopeMaaSBillingOperationReconcile, service.MaaSBillingOperationReconcileContext{
		OperationID: unknownJob.ID,
		Decision:    "confirm_failed_release",
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/operations/"+unknownJob.ID+"/reconcile-unknown", rootToken, map[string]string{
		"X-Security-Proof": reconcileProof,
	}, map[string]any{
		"decision":      "confirm_failed_release",
		"evidence_note": "provider confirmed task not accepted",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var reconciledJob maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &reconciledJob))
	assert.Equal(t, maas.ExecStateFailed, reconciledJob.ExecutionState)
	assert.Equal(t, 0, reconciledJob.PollAfterSeconds)

	// 6. Now that unknownJob is confirmed failed, POST /maas/v1/jobs/:job/retry succeeds (201) and replays (200).
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs/"+unknownJob.ID+"/retry", key1.RawKey, map[string]string{
		"Idempotency-Key": "p4-retry-allowed-1",
	}, nil)
	require.Equal(t, http.StatusCreated, rec.Code)
	var retriedJob maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &retriedJob))
	assert.NotEqual(t, unknownJob.ID, retriedJob.ID)
	assert.Equal(t, unknownJob.OperationID, retriedJob.ParentOperationID)
	assert.Equal(t, 1, retriedJob.RetryNo)
	assert.False(t, retriedJob.Replayed)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs/"+unknownJob.ID+"/retry", key1.RawKey, map[string]string{
		"Idempotency-Key": "p4-retry-allowed-1",
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var replayedRetry maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &replayedRetry))
	assert.Equal(t, retriedJob.ID, replayedRetry.ID)
	assert.True(t, replayedRetry.Replayed)
}

func TestMaaSP5AudioJobsCreateReplayAndRetrieve(t *testing.T) {
	env := setupHTTPAPITest(t)

	_, ownerToken, ownerIdentity := env.createUserAndSession(t, "p5-owner", common.RoleCommonUser)

	// Create org, project, and fund org account.
	rec, envResp := env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations", ownerToken, nil, map[string]any{
		"name": "P5 Audio Org",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var org orgSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &org))

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations/"+org.PublicID+"/projects", ownerToken, nil, map[string]any{
		"name": "P5 Audio Project",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var proj projectSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &proj))

	ledgerSvc := maas.NewLedgerService(env.db, nil)
	_, err := ledgerSvc.Deposit(t.Context(), maas.DepositInput{
		BusinessKey:    "p5-httpapi-deposit-1",
		OrganizationID: org.ID,
		AmountQuota:    20_000_000,
		Currency:       "USD",
	})
	require.NoError(t, err)

	// Setup published audio catalog model supporting both audio.synthesize & audio.transcribe.
	catSvc := maas.NewCatalogService(env.db)
	pricingSvc := maas.NewPricingService(env.db, nil)

	prod, err := catSvc.CreateProduct(t.Context(), maas.CreateProductInput{
		ProductKey:   "p5-audio-prod",
		Name:         "P5 Audio Suite",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)
	mdl, err := catSvc.CreateCatalogModel(t.Context(), maas.CreateCatalogModelInput{
		ProductID:     prod.ID,
		PublicModelID: "p5-audio-1",
		Visibility:    maas.VisibilityPublic,
	})
	require.NoError(t, err)
	rev, err := catSvc.CreateRevision(t.Context(), mdl.PublicID, maas.CreateRevisionInput{
		Revision: "v1",
		CapabilitySchema: `{
			"modalities":["text","audio"],
			"operations":[
				{"operation":"audio.synthesize","scenario":"default","input_modalities":["text"],"output_modalities":["audio"]},
				{"operation":"audio.transcribe","scenario":"default","input_modalities":["audio"],"output_modalities":["text"]}
			]
		}`,
		SchemaVersion: 1,
	})
	require.NoError(t, err)
	salePrice, err := pricingSvc.CreatePriceRevision(t.Context(), maas.CreatePriceRevisionInput{
		Kind:         maas.PriceKindSale,
		TargetType:   maas.PriceTargetModelRevision,
		TargetID:     rev.ID,
		Revision:     "sale-v1",
		Currency:     "USD",
		Unit:         maas.PriceUnitAudio,
		RoundingMode: maas.RoundingModeCeil,
		Expression:   `u("characters") * 0.000015 + u("audio_seconds") * 0.0001`,
	})
	require.NoError(t, err)
	salePrice, err = pricingSvc.PublishPriceRevision(t.Context(), salePrice.PublicID, salePrice.Version)
	require.NoError(t, err)
	rev, err = catSvc.UpdateOrValidateRevision(t.Context(), rev.PublicID, maas.UpdateRevisionInput{
		SalePriceRevisionID: &salePrice.ID,
		Validate:            true,
		ExpectedVersion:     rev.Version,
	})
	require.NoError(t, err)
	binding, err := catSvc.CreateBinding(t.Context(), rev.PublicID, maas.CreateBindingInput{
		ChannelID:     31,
		UpstreamModel: "gpt-4o-audio",
		OperationScenarios: []maas.OperationScenario{
			{Operation: maas.OperationAudioSynthesize, Scenario: maas.DefaultScenario},
			{Operation: maas.OperationAudioTranscribe, Scenario: maas.DefaultScenario},
		},
		Protocol: "openai_audio",
		Status:   maas.CatalogStatusActive,
	})
	require.NoError(t, err)
	costPrice, err := pricingSvc.CreatePriceRevision(t.Context(), maas.CreatePriceRevisionInput{
		Kind:         maas.PriceKindCost,
		TargetType:   maas.PriceTargetEndpointBinding,
		TargetID:     binding.ID,
		Revision:     "cost-v1",
		Currency:     "USD",
		Unit:         maas.PriceUnitAudio,
		RoundingMode: maas.RoundingModeCeil,
		Expression:   `u("characters") * 0.000005 + u("audio_seconds") * 0.00005`,
	})
	require.NoError(t, err)
	costPrice, err = pricingSvc.PublishPriceRevision(t.Context(), costPrice.PublicID, costPrice.Version)
	require.NoError(t, err)
	binding, err = catSvc.UpdateBinding(t.Context(), binding.PublicID, maas.UpdateBindingInput{
		CostPriceRevisionID: &costPrice.ID,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)
	nowUnix := time.Now().Unix()
	for _, op := range []string{maas.OperationAudioSynthesize, maas.OperationAudioTranscribe} {
		require.NoError(t, env.db.Create(&maas.CapabilityVerification{
			BindingID:         binding.ID,
			Operation:         op,
			Scenario:          maas.DefaultScenario,
			EvidenceKind:      maas.EvidenceKindContractTest,
			EvidenceRef:       "p5-httpapi-contract-test-" + op,
			ContractHash:      rev.SchemaHash,
			ConfigFingerprint: binding.ConfigFingerprint,
			Result:            maas.VerificationResultPassed,
			VerifiedAt:        nowUnix - 5,
			ExpiresAt:         nowUnix + 3600,
			CreatedAt:         nowUnix,
		}).Error)
	}
	_, err = catSvc.PublishRevisionWithCAS(t.Context(), rev.PublicID, rev.Version)
	require.NoError(t, err)

	rec, _ = env.doJSON(t, http.MethodPut, "/api/maas/v1/projects/"+proj.PublicID+"/model-policies/"+mdl.PublicID, ownerToken, nil, map[string]any{
		"status": maas.StatusActive,
		"operation_scenarios": []map[string]string{
			{"operation": maas.OperationAudioSynthesize, "scenario": maas.DefaultScenario},
			{"operation": maas.OperationAudioTranscribe, "scenario": maas.DefaultScenario},
		},
	})
	require.Equal(t, http.StatusOK, rec.Code)

	createKey := func(name string) maas.CreateProjectKeyResult {
		proof := issueProof(t, ownerIdentity, service.VerificationScopeMaaSKeyCreate, service.MaaSKeyCreateContext{
			ProjectID: proj.PublicID,
			Name:      name,
		})
		r, e := env.doJSON(t, http.MethodPost, "/api/maas/v1/projects/"+proj.PublicID+"/keys", ownerToken, map[string]string{
			"X-Security-Proof": proof,
		}, map[string]any{
			"name": name,
			"scopes": []map[string]any{
				{
					"model_id": mdl.PublicID,
					"operation_scenarios": []map[string]string{
						{"operation": maas.OperationAudioSynthesize, "scenario": maas.DefaultScenario},
						{"operation": maas.OperationAudioTranscribe, "scenario": maas.DefaultScenario},
					},
				},
			},
		})
		require.Equal(t, http.StatusCreated, r.Code)
		var out maas.CreateProjectKeyResult
		require.NoError(t, common.Unmarshal(e.Data, &out))
		return out
	}
	key1 := createKey("p5-key-1")
	key2 := createKey("p5-key-2")

	// 1. audio.synthesize: reject out-of-bounds input_characters (400), accept valid (201), replay (200).
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p5-tts-bad-chars",
	}, map[string]any{
		"model_id":         "p5-audio-1",
		"operation":        maas.OperationAudioSynthesize,
		"input_characters": maas.MaxTTSInputCharacters + 1,
		"voice":            "alloy",
		"format":           "mp3",
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p5-tts-job-1",
	}, map[string]any{
		"model_id":         "p5-audio-1",
		"operation":        maas.OperationAudioSynthesize,
		"input_characters": 1200,
		"voice":            "alloy",
		"format":           "mp3",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var ttsJob maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &ttsJob))
	require.NotEmpty(t, ttsJob.ID)
	assert.Equal(t, maas.OperationAudioSynthesize, ttsJob.OperationType)
	assert.False(t, ttsJob.Replayed)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p5-tts-job-1",
	}, map[string]any{
		"model_id":         "p5-audio-1",
		"operation":        maas.OperationAudioSynthesize,
		"input_characters": 1200,
		"voice":            "alloy",
		"format":           "mp3",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var ttsReplay maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &ttsReplay))
	assert.Equal(t, ttsJob.ID, ttsReplay.ID)
	assert.True(t, ttsReplay.Replayed)

	// 2. audio.transcribe: reject out-of-bounds duration (400), accept valid (201).
	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p5-asr-bad-dur",
	}, map[string]any{
		"model_id":               "p5-audio-1",
		"operation":              maas.OperationAudioTranscribe,
		"audio_duration_seconds": maas.MaxASRAudioDurationSeconds + 1,
		"format":                 "json",
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/maas/v1/jobs", key1.RawKey, map[string]string{
		"Idempotency-Key": "p5-asr-job-1",
	}, map[string]any{
		"model_id":               "p5-audio-1",
		"operation":              maas.OperationAudioTranscribe,
		"audio_duration_seconds": 90,
		"audio_bytes":            1_440_000,
		"format":                 "json",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var asrJob maas.JobView
	require.NoError(t, common.Unmarshal(envResp.Data, &asrJob))
	require.NotEmpty(t, asrJob.ID)
	assert.Equal(t, maas.OperationAudioTranscribe, asrJob.OperationType)
	assert.False(t, asrJob.Replayed)

	// 3. GET /maas/v1/jobs/:job succeeds for key1 (with ETag/poll headers) and returns 404 for key2.
	for _, job := range []maas.JobView{ttsJob, asrJob} {
		rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/jobs/"+job.ID, key1.RawKey, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.NotEmpty(t, rec.Header().Get("ETag"))
		assert.Equal(t, "3", rec.Header().Get("X-MaaS-Poll-After"))
		var fetched maas.JobView
		require.NoError(t, common.Unmarshal(envResp.Data, &fetched))
		assert.Equal(t, job.ID, fetched.ID)
		assert.Equal(t, job.OperationType, fetched.OperationType)

		rec, envResp = env.doJSON(t, http.MethodGet, "/maas/v1/jobs/"+job.ID, key2.RawKey, nil, nil)
		assert.Equal(t, http.StatusNotFound, rec.Code)
		assert.Equal(t, "not_found", envResp.Code)
	}
}

func TestMaaSP6StatementsVendorReconcileAndLegacyMigration(t *testing.T) {
	env := setupHTTPAPITest(t)

	_, rootToken, rootIdentity := env.createUserAndSession(t, "p6-root", common.RoleRootUser)
	_, ownerToken, _ := env.createUserAndSession(t, "p6-owner", common.RoleCommonUser)
	_, outsiderToken, _ := env.createUserAndSession(t, "p6-outsider", common.RoleCommonUser)

	// Verify PATs are blocked from the two new session-only Step-Up scopes.
	rootPAT := env.createScopedPAT(t, rootIdentity.UserID, "p6-root-pat", []string{
		service.AccessTokenScopeOf(authz.MaaSBillingRead),
		service.AccessTokenScopeOf(authz.MaaSBillingWrite),
	})
	for _, scope := range []string{
		service.VerificationScopeMaaSBillingVendorApprove,
		service.VerificationScopeMaaSBillingMigrate,
	} {
		tokScope, listed := service.AccessTokenVerificationScope(scope)
		assert.True(t, listed, "scope %s must be listed in accessTokenVerificationScopes", scope)
		assert.Empty(t, tokScope, "scope %s must remain session-only", scope)
	}

	// Create org and seed initial deposit + billing activity.
	rec, envResp := env.doJSON(t, http.MethodPost, "/api/maas/v1/organizations", ownerToken, nil, map[string]any{
		"name": "P6 Statements Org",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var org orgSummary
	require.NoError(t, common.Unmarshal(envResp.Data, &org))

	// PAT cannot call P6 routes (session-only).
	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/vendor-reconciliation/batches", rootPAT, nil, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 1. Legacy Balance Migration (Step-Up MFA pre-checks + create + idempotent replay).
	//    - Missing org returns 404 BEFORE consuming Step-Up proof.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/org_does_not_exist/billing/migrate-legacy-balance", rootToken, nil, map[string]any{
		"legacy_user_id":    1001,
		"amount_quota":      5_000_000,
		"funding_source":    maas.LegacyFundingSourcePaid,
		"responsible_party": "finance-ops",
	})
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	//    - Invalid funding_source returns 400 BEFORE consuming Step-Up proof.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/migrate-legacy-balance", rootToken, nil, map[string]any{
		"legacy_user_id":    1001,
		"amount_quota":      5_000_000,
		"funding_source":    "invalid_source",
		"responsible_party": "finance-ops",
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	//    - Valid input without Step-Up proof returns 403 SECURITY_PROOF_REQUIRED.
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/migrate-legacy-balance", rootToken, nil, map[string]any{
		"legacy_user_id":    1001,
		"amount_quota":      5_000_000,
		"currency":          "USD",
		"funding_source":    maas.LegacyFundingSourcePaid,
		"responsible_party": "finance-ops",
		"reference_note":    "initial migration",
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "SECURITY_PROOF_REQUIRED")

	//    - Valid Step-Up proof is PRESERVED when currency mismatches existing/default ("USD") account or note exceeds 4096 bytes.
	migrateProof := issueProof(t, rootIdentity, service.VerificationScopeMaaSBillingMigrate, service.MaaSBillingMigrateContext{
		OrganizationID: org.PublicID,
		AmountQuota:    5_000_000,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/migrate-legacy-balance", rootToken, map[string]string{
		"X-Security-Proof": migrateProof,
	}, map[string]any{
		"legacy_user_id":    1001,
		"amount_quota":      5_000_000,
		"currency":          "EUR",
		"funding_source":    maas.LegacyFundingSourcePaid,
		"responsible_party": "finance-ops",
		"reference_note":    "wrong currency should not burn proof",
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/migrate-legacy-balance", rootToken, map[string]string{
		"X-Security-Proof": migrateProof,
	}, map[string]any{
		"legacy_user_id":    1001,
		"amount_quota":      5_000_000,
		"currency":          "USD",
		"funding_source":    maas.LegacyFundingSourcePaid,
		"responsible_party": "finance-ops",
		"reference_note":    strings.Repeat("x", 4097),
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	//    - Same unburned Step-Up proof now migrates legacy balance (201).
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/migrate-legacy-balance", rootToken, map[string]string{
		"X-Security-Proof": migrateProof,
	}, map[string]any{
		"legacy_user_id":    1001,
		"amount_quota":      5_000_000,
		"currency":          "USD",
		"funding_source":    maas.LegacyFundingSourcePaid,
		"responsible_party": "finance-ops",
		"reference_note":    "initial migration",
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var migRes maas.LegacyBalanceMigrationResult
	require.NoError(t, common.Unmarshal(envResp.Data, &migRes))
	assert.Equal(t, int64(5_000_000), migRes.AmountQuota)
	assert.Equal(t, int64(5_000_000), migRes.AvailableAfter)
	assert.False(t, migRes.Replayed)

	//    - Existing bizKey intent mismatch (different amount_quota) returns 409 BEFORE Step-Up proof check.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/migrate-legacy-balance", rootToken, nil, map[string]any{
		"legacy_user_id":    1001,
		"amount_quota":      9_999_999,
		"currency":          "USD",
		"funding_source":    maas.LegacyFundingSourcePaid,
		"responsible_party": "finance-ops",
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "billing_intent_mismatch", envResp.Code)

	//    - Re-running with fresh proof replays idempotently (200, balance unchanged).
	migrateProof2 := issueProof(t, rootIdentity, service.VerificationScopeMaaSBillingMigrate, service.MaaSBillingMigrateContext{
		OrganizationID: org.PublicID,
		AmountQuota:    5_000_000,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/migrate-legacy-balance", rootToken, map[string]string{
		"X-Security-Proof": migrateProof2,
	}, map[string]any{
		"legacy_user_id":    1001,
		"amount_quota":      5_000_000,
		"currency":          "USD",
		"funding_source":    maas.LegacyFundingSourcePaid,
		"responsible_party": "finance-ops",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var migReplay maas.LegacyBalanceMigrationResult
	require.NoError(t, common.Unmarshal(envResp.Data, &migReplay))
	assert.True(t, migReplay.Replayed)
	assert.Equal(t, migRes.BusinessKey, migReplay.BusinessKey)
	assert.Equal(t, int64(5_000_000), migReplay.AvailableAfter)

	// 2. Admin Monthly Statement Seal + Tenant List/Get/Download.
	periodKey := time.Now().UTC().Format("2006-01")
	watermark := time.Now().UTC().Unix()
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/statements/seal", rootToken, nil, map[string]any{
		"period_key":          periodKey,
		"currency":            "USD",
		"business_timezone":   "UTC",
		"cutoff_watermark_at": watermark,
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	var sealedStmt maas.MonthlyStatementView
	require.NoError(t, common.Unmarshal(envResp.Data, &sealedStmt))
	require.NotEmpty(t, sealedStmt.PublicID)
	assert.Equal(t, maas.StatementStatusSealed, sealedStmt.Status)
	assert.Equal(t, int64(5_000_000), sealedStmt.DepositsQuota)
	assert.False(t, sealedStmt.Replayed)

	//    - Sealing again with the same watermark replays idempotently (200).
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/organizations/"+org.PublicID+"/billing/statements/seal", rootToken, nil, map[string]any{
		"period_key":          periodKey,
		"currency":            "USD",
		"business_timezone":   "UTC",
		"cutoff_watermark_at": watermark,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var replayedStmt maas.MonthlyStatementView
	require.NoError(t, common.Unmarshal(envResp.Data, &replayedStmt))
	assert.True(t, replayedStmt.Replayed)
	assert.Equal(t, sealedStmt.PublicID, replayedStmt.PublicID)
	assert.Equal(t, sealedStmt.ContentSHA256, replayedStmt.ContentSHA256)

	//    - Non-member outsider gets 404 (anti-enumeration) from tenant statement endpoints.
	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/billing/statements", outsiderToken, nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	//    - Org owner lists statements.
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/billing/statements?period_key="+periodKey, ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var stmtPage PageResponse[maas.MonthlyStatementView]
	require.NoError(t, common.Unmarshal(envResp.Data, &stmtPage))
	require.Len(t, stmtPage.Items, 1)
	assert.Equal(t, sealedStmt.PublicID, stmtPage.Items[0].PublicID)

	//    - Org owner gets single statement.
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/billing/statements/"+sealedStmt.PublicID, ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var fetchedStmt maas.MonthlyStatementView
	require.NoError(t, common.Unmarshal(envResp.Data, &fetchedStmt))
	assert.Equal(t, sealedStmt.PublicID, fetchedStmt.PublicID)
	assert.Equal(t, sealedStmt.ContentSHA256, fetchedStmt.ContentSHA256)

	//    - Org owner downloads immutable sealed JSON with exact security & ETag headers.
	rec, _ = env.doJSON(t, http.MethodGet, "/api/maas/v1/organizations/"+org.PublicID+"/billing/statements/"+sealedStmt.PublicID+"/download", ownerToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "sandbox; default-src 'none'", rec.Header().Get("Content-Security-Policy"))
	assert.Equal(t, fmt.Sprintf(`attachment; filename="%s.json"`, sealedStmt.PublicID), rec.Header().Get("Content-Disposition"))
	assert.Equal(t, fmt.Sprintf(`"%s"`, sealedStmt.ContentSHA256), rec.Header().Get("ETag"))
	assert.Equal(t, sealedStmt.CanonicalPayload, rec.Body.String())

	// 3. Admin Vendor Procurement Reconciliation Batch Import, List, Get & Item Approval (Step-Up MFA).
	importPayload := map[string]any{
		"vendor_account":   "openai-prod-acct",
		"period_key":       periodKey,
		"import_batch_key": "batch-2026-11-01",
		"currency":         "USD",
		"source_currency":  "USD",
		"evidence_ref":     "s3://finance-bills/openai-nov.csv",
		"items": []map[string]any{
			{
				"line_key":            "line-001",
				"match_mode":          maas.VendorMatchModeAttempt,
				"provider_request_id": "req-unmatched-001",
				"model_name":          "gpt-4o",
				"vendor_currency":     "USD",
				"vendor_amount_str":   "1.50",
				"vendor_cost_quota":   750_000,
			},
		},
	}
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/vendor-reconciliation/batches", rootToken, nil, importPayload)
	require.Equal(t, http.StatusCreated, rec.Code)
	var batchView maas.VendorReconciliationBatchView
	require.NoError(t, common.Unmarshal(envResp.Data, &batchView))
	require.NotEmpty(t, batchView.PublicID)
	assert.Equal(t, 1, batchView.TotalItems)
	assert.False(t, batchView.Replayed)

	//    - Re-importing the same batch key replays idempotently (200).
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/vendor-reconciliation/batches", rootToken, nil, importPayload)
	require.Equal(t, http.StatusOK, rec.Code)
	var batchReplay maas.VendorReconciliationBatchView
	require.NoError(t, common.Unmarshal(envResp.Data, &batchReplay))
	assert.True(t, batchReplay.Replayed)
	assert.Equal(t, batchView.PublicID, batchReplay.PublicID)

	//    - List vendor batches.
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/vendor-reconciliation/batches?vendor_account=openai-prod-acct", rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var batchList PageResponse[maas.VendorReconciliationBatchView]
	require.NoError(t, common.Unmarshal(envResp.Data, &batchList))
	require.Len(t, batchList.Items, 1)
	assert.Equal(t, batchView.PublicID, batchList.Items[0].PublicID)

	//    - Get vendor batch detail with items.
	rec, envResp = env.doJSON(t, http.MethodGet, "/api/maas/v1/admin/vendor-reconciliation/batches/"+batchView.PublicID, rootToken, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var batchDetail vendorBatchDetailResponse
	require.NoError(t, common.Unmarshal(envResp.Data, &batchDetail))
	require.NotNil(t, batchDetail.Batch)
	assert.Equal(t, batchView.PublicID, batchDetail.Batch.PublicID)
	require.Len(t, batchDetail.Items, 1)
	item := batchDetail.Items[0]

	//    - Approve pre-check BEFORE Step-Up MFA: nonexistent item -> 404; wrong expected_version -> 409.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/vendor-reconciliation/items/vri_missing/approve", rootToken, nil, map[string]any{
		"decision":         maas.VendorApprovalDecisionApprove,
		"expected_version": 1,
	})
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", envResp.Code)

	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/vendor-reconciliation/items/"+item.PublicID+"/approve", rootToken, nil, map[string]any{
		"decision":         maas.VendorApprovalDecisionApprove,
		"expected_version": 99,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "version_conflict", envResp.Code)

	//    - Oversized evidence_note (> 4096 bytes) returns 400 BEFORE Step-Up MFA check.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/vendor-reconciliation/items/"+item.PublicID+"/approve", rootToken, nil, map[string]any{
		"decision":         maas.VendorApprovalDecisionApprove,
		"expected_version": item.Version,
		"evidence_note":    strings.Repeat("n", 4097),
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_input", envResp.Code)

	//    - Missing Step-Up proof on valid pending item -> 403 SECURITY_PROOF_REQUIRED.
	rec, _ = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/vendor-reconciliation/items/"+item.PublicID+"/approve", rootToken, nil, map[string]any{
		"decision":         maas.VendorApprovalDecisionApprove,
		"expected_version": item.Version,
		"evidence_note":    "confirmed against vendor invoice",
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "SECURITY_PROOF_REQUIRED")

	//    - Snapshot customer wallet balance & ledger count BEFORE vendor approval.
	var acctBefore maas.BillingAccount
	require.NoError(t, env.db.Where("organization_id = ?", org.ID).First(&acctBefore).Error)
	var ledgerCountBefore int64
	require.NoError(t, env.db.Model(&maas.LedgerEntry{}).Where("organization_id = ?", org.ID).Count(&ledgerCountBefore).Error)

	//    - Approve with valid Step-Up MFA proof succeeds (200) and appends procurement adjustment ONLY.
	approveProof := issueProof(t, rootIdentity, service.VerificationScopeMaaSBillingVendorApprove, service.MaaSBillingVendorApproveContext{
		ItemID:   item.PublicID,
		Decision: maas.VendorApprovalDecisionApprove,
	})
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/vendor-reconciliation/items/"+item.PublicID+"/approve", rootToken, map[string]string{
		"X-Security-Proof": approveProof,
	}, map[string]any{
		"decision":         maas.VendorApprovalDecisionApprove,
		"expected_version": item.Version,
		"evidence_note":    "confirmed against vendor invoice",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	var approvedItem maas.VendorReconciliationItemView
	require.NoError(t, common.Unmarshal(envResp.Data, &approvedItem))
	assert.Equal(t, maas.VendorApprovalStatusApproved, approvedItem.ApprovalStatus)
	assert.Greater(t, approvedItem.AdjustmentChargeRecordID, int64(0))
	assert.False(t, approvedItem.Replayed)

	//    - Verify ZERO customer billing account / ledger mutation.
	var acctAfter maas.BillingAccount
	require.NoError(t, env.db.Where("organization_id = ?", org.ID).First(&acctAfter).Error)
	var ledgerCountAfter int64
	require.NoError(t, env.db.Model(&maas.LedgerEntry{}).Where("organization_id = ?", org.ID).Count(&ledgerCountAfter).Error)
	assert.Equal(t, acctBefore.AvailableQuota, acctAfter.AvailableQuota)
	assert.Equal(t, ledgerCountBefore, ledgerCountAfter)

	//    - Conflicting decision ("reject" after already approved) returns 409 BEFORE consuming proof.
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/vendor-reconciliation/items/"+item.PublicID+"/approve", rootToken, nil, map[string]any{
		"decision": maas.VendorApprovalDecisionReject,
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "conflict", envResp.Code)
}
