package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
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

func setupHTTPAPITest(t *testing.T) *testEnv {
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
	RegisterMaaSControlRoutes(apiGroup, db, ready.Load)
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

	rootUser, rootToken, _ := env.createUserAndSession(t, "root-admin", common.RoleRootUser)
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

	// A07: Publish revision -> 409 pricing_not_ready in P1
	rec, envResp = env.doJSON(t, http.MethodPost, "/api/maas/v1/admin/model-revisions/"+rev.PublicID+"/publish", rootToken, nil, map[string]any{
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
