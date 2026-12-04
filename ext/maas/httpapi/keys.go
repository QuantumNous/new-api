package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type keyHandler struct {
	svc *maas.KeyService
}

func newKeyHandler(svc *maas.KeyService) *keyHandler {
	return &keyHandler{svc: svc}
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
	if trimmedName == "" {
		writeError(c, maas.ErrInvalidInput)
		return
	}

	actorUserID := actorUserIDFromContext(c)
	if _, _, err := h.svc.ListProjectKeys(c.Request.Context(), actorUserID, projectPublicID, maas.PageRequest{Page: 1, Size: 1}); err != nil {
		writeError(c, err)
		return
	}
	if model.DB != nil {
		projDetail, err := maas.NewTenantService(model.DB).GetProject(c.Request.Context(), actorUserID, projectPublicID)
		if err != nil {
			writeError(c, err)
			return
		}
		if projDetail.Organization.Status != maas.StatusActive || projDetail.Project.Status != maas.StatusActive {
			writeError(c, fmt.Errorf("%w: organization and project must be active to issue keys", maas.ErrConflict))
			return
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
