package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type keyHandler struct {
	db  *gorm.DB
	svc *maas.KeyService
}

func newKeyHandler(db *gorm.DB, svc *maas.KeyService) *keyHandler {
	return &keyHandler{db: db, svc: svc}
}

// K01: GET /api/maas/v1/projects/:project/keys
func (h *keyHandler) listProjectKeys(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	page, size, _ := maas.NormalizePage(pageReq)
	items, total, err := h.svc.ListProjectKeys(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"), pageReq)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, PageResponse[maas.ProjectKeyView]{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	})
}

// K02: POST /api/maas/v1/projects/:project/keys
func (h *keyHandler) createProjectKey(c *gin.Context) {
	setNoStore(c)

	projectPublicID := c.Param("project")
	var input maas.CreateProjectKeyInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	trimmedName := strings.TrimSpace(input.Name)
	if trimmedName == "" || len(trimmedName) > 128 {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	if input.ExpiresAt != nil {
		val := *input.ExpiresAt
		if val < 0 {
			writeError(c, fmt.Errorf("%w: expires_at must be 0 (never) or a future unix timestamp", maas.ErrInvalidInput))
			return
		}
		if val > 0 && val <= time.Now().Unix() {
			writeError(c, fmt.Errorf("%w: expires_at must be in the future", maas.ErrInvalidInput))
			return
		}
	}

	actorUserID := actorUserIDFromContext(c)
	if _, _, err := h.svc.ListProjectKeys(c.Request.Context(), actorUserID, projectPublicID, maas.PageRequest{Page: 1, Size: 1}); err != nil {
		writeError(c, err)
		return
	}
	var projDetail *maas.ProjectDetail
	if h.db != nil {
		var err error
		projDetail, err = maas.NewTenantService(h.db).GetProject(c.Request.Context(), actorUserID, projectPublicID)
		if err != nil {
			writeError(c, err)
			return
		}
		if projDetail.Organization.Status != maas.StatusActive || projDetail.Project.Status != maas.StatusActive {
			writeError(c, fmt.Errorf("%w: organization and project must be active to issue keys", maas.ErrConflict))
			return
		}
	}
	if len(input.Scopes) > 0 {
		seenModels := make(map[string]struct{}, len(input.Scopes))
		for _, scope := range input.Scopes {
			modelPublicID := strings.TrimSpace(scope.ModelID)
			if modelPublicID == "" {
				writeError(c, fmt.Errorf("%w: scope model_id must not be empty", maas.ErrInvalidInput))
				return
			}
			if _, dup := seenModels[modelPublicID]; dup {
				writeError(c, fmt.Errorf("%w: duplicate scope for model_id %q", maas.ErrInvalidInput, modelPublicID))
				return
			}
			scenarios, err := maas.NormalizeOperationScenarios(scope.OperationScenarios)
			if err != nil {
				writeError(c, fmt.Errorf("%w: invalid operation_scenarios for model_id %q: %v", maas.ErrInvalidInput, modelPublicID, err))
				return
			}
			seenModels[modelPublicID] = struct{}{}

			if h.db != nil && projDetail != nil {
				ctxDB := h.db.WithContext(c.Request.Context())
				var catalogModel maas.CatalogModel
				if err := ctxDB.Where("public_id = ?", modelPublicID).First(&catalogModel).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						writeError(c, fmt.Errorf("%w: model %q not found", maas.ErrInvalidInput, modelPublicID))
						return
					}
					writeError(c, fmt.Errorf("%w: load catalog model: %v", maas.ErrMaaSUnavailable, err))
					return
				}
				if catalogModel.Status != maas.CatalogStatusActive {
					writeError(c, fmt.Errorf("%w: model %q is not active", maas.ErrInvalidInput, modelPublicID))
					return
				}
				var policy maas.ProjectModelPolicy
				if err := ctxDB.Where("organization_id = ? AND project_id = ? AND catalog_model_id = ? AND status = ?",
					projDetail.Organization.ID, projDetail.Project.ID, catalogModel.ID, maas.PolicyStatusActive).First(&policy).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						writeError(c, fmt.Errorf("%w: model %q is not authorized by active project policy", maas.ErrInvalidInput, modelPublicID))
						return
					}
					writeError(c, fmt.Errorf("%w: load project model policy: %v", maas.ErrMaaSUnavailable, err))
					return
				}
				policyScenarios, err := policy.ParseOperationScenarios()
				if err != nil {
					writeError(c, fmt.Errorf("%w: parse project model policy scenarios: %v", maas.ErrMaaSUnavailable, err))
					return
				}
				if !maas.IsOperationScenarioSubset(scenarios, policyScenarios) {
					writeError(c, fmt.Errorf("%w: requested operation_scenarios for model %q exceed project policy", maas.ErrInvalidInput, modelPublicID))
					return
				}
			}
		}
	}

	proofCtx, err := common.Marshal(service.MaaSKeyCreateContext{
		ProjectID: projectPublicID,
		Name:      trimmedName,
	})
	if err != nil {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{
		Scope:   service.VerificationScopeMaaSKeyCreate,
		Context: proofCtx,
	}) == nil {
		return
	}

	result, err := h.svc.CreateProjectKey(c.Request.Context(), actorUserID, projectPublicID, input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, result)
}

// K03: GET /api/maas/v1/projects/:project/keys/:key
func (h *keyHandler) getProjectKey(c *gin.Context) {
	view, err := h.svc.GetProjectKey(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"), c.Param("key"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, view)
}

// K04: PATCH /api/maas/v1/projects/:project/keys/:key
func (h *keyHandler) updateProjectKey(c *gin.Context) {
	var input maas.UpdateProjectKeyInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	view, err := h.svc.UpdateProjectKey(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"), c.Param("key"), input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, view)
}

type revokeProjectKeyRequest struct {
	ExpectedVersion int64 `json:"expected_version"`
}

// K05: DELETE /api/maas/v1/projects/:project/keys/:key (emergency revoke without MFA barrier)
func (h *keyHandler) revokeProjectKey(c *gin.Context) {
	var req revokeProjectKeyRequest
	if err := decodeJSONBody(c, &req); err != nil {
		if rawVer := strings.TrimSpace(c.Query("expected_version")); rawVer != "" {
			v, parseErr := strconv.ParseInt(rawVer, 10, 64)
			if parseErr != nil || v <= 0 {
				writeError(c, maas.ErrInvalidInput)
				return
			}
			req.ExpectedVersion = v
		} else {
			writeError(c, err)
			return
		}
	}
	view, err := h.svc.RevokeProjectKey(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"), c.Param("key"), req.ExpectedVersion)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, view)
}
