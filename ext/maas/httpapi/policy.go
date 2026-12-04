package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type policyHandler struct {
	db  *gorm.DB
	svc *maas.PolicyService
}

func newPolicyHandler(db *gorm.DB, svc *maas.PolicyService) *policyHandler {
	return &policyHandler{db: db, svc: svc}
}

func (h *policyHandler) resolveProjectIDs(c *gin.Context, projectPublicID string) (int64, int64, error) {
	if h.db == nil {
		return 0, 0, maas.ErrMaaSUnavailable
	}
	id := strings.TrimSpace(projectPublicID)
	if id == "" {
		return 0, 0, maas.ErrNotFound
	}
	var proj maas.Project
	if err := h.db.WithContext(c.Request.Context()).Where("public_id = ?", id).First(&proj).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, 0, maas.ErrNotFound
		}
		return 0, 0, maas.ErrMaaSUnavailable
	}
	return proj.OrganizationID, proj.ID, nil
}

// M01: GET /api/maas/v1/projects/:project/model-policies
func (h *policyHandler) listProjectModelPolicies(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	orgID, projectID, err := h.resolveProjectIDs(c, c.Param("project"))
	if err != nil {
		writeError(c, err)
		return
	}
	items, err := h.svc.ListProjectModelPolicies(c.Request.Context(), actorUserIDFromContext(c), orgID, projectID)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, paginateSlice(items, pageReq))
}

type upsertProjectModelPolicyRequest struct {
	OperationScenarios []maas.OperationScenario `json:"operation_scenarios"`
	Limits             json.RawMessage          `json:"limits,omitempty"`
	Status             string                   `json:"status,omitempty"`
	ExpectedVersion    int64                    `json:"expected_version"`
}

func normalizeLimitsRaw(raw json.RawMessage) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", nil
	}
	switch common.GetJsonType(raw) {
	case "string":
		var s string
		if err := common.Unmarshal(raw, &s); err != nil {
			return "", maas.ErrInvalidInput
		}
		return s, nil
	case "object":
		return trimmed, nil
	default:
		return "", maas.ErrInvalidInput
	}
}

// M02: PUT /api/maas/v1/projects/:project/model-policies/:model
func (h *policyHandler) upsertProjectModelPolicy(c *gin.Context) {
	var req upsertProjectModelPolicyRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	limitsStr, err := normalizeLimitsRaw(req.Limits)
	if err != nil {
		writeError(c, err)
		return
	}
	orgID, projectID, err := h.resolveProjectIDs(c, c.Param("project"))
	if err != nil {
		writeError(c, err)
		return
	}
	modelPublicID := c.Param("model")
	policy, err := h.svc.UpsertProjectModelPolicy(c.Request.Context(), actorUserIDFromContext(c), maas.UpsertProjectModelPolicyInput{
		OrganizationID:     orgID,
		ProjectID:          projectID,
		ModelPublicID:      modelPublicID,
		OperationScenarios: req.OperationScenarios,
		Limits:             limitsStr,
		Status:             req.Status,
		ExpectedVersion:    req.ExpectedVersion,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	scenarios, err := policy.ParseOperationScenarios()
	if err != nil {
		writeError(c, maas.ErrMaaSUnavailable)
		return
	}
	var catalogModel maas.CatalogModel
	if err := h.db.WithContext(c.Request.Context()).Where("id = ?", policy.CatalogModelID).First(&catalogModel).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(c, maas.ErrNotFound)
			return
		}
		writeError(c, maas.ErrMaaSUnavailable)
		return
	}

	writeSuccess(c, http.StatusOK, maas.ProjectModelPolicyView{
		ModelID:            catalogModel.PublicID,
		PublicModelID:      catalogModel.PublicModelID,
		OperationScenarios: scenarios,
		Limits:             policy.Limits,
		Status:             policy.Status,
		Version:            policy.Version,
		CreatedAt:          policy.CreatedAt,
		UpdatedAt:          policy.UpdatedAt,
	})
}

// M03: GET /api/maas/v1/projects/:project/model-access/:model
func (h *policyHandler) getProjectModelAccess(c *gin.Context) {
	orgID, projectID, err := h.resolveProjectIDs(c, c.Param("project"))
	if err != nil {
		writeError(c, err)
		return
	}
	principal := maas.MaaSPrincipal{
		Kind:           maas.PrincipalKindSession,
		ActorUserID:    actorUserIDFromContext(c),
		OrganizationID: orgID,
		ProjectID:      projectID,
	}
	view, err := h.svc.GetProjectModelAccess(c.Request.Context(), principal, c.Param("model"), 0)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, view)
}
