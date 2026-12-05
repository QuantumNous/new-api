package httpapi

import (
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type jobHandler struct {
	jobSvc *maas.JobService
}

func newJobHandler(db *gorm.DB) *jobHandler {
	return &jobHandler{
		jobSvc: maas.NewJobService(db, nil),
	}
}

type createJobRequest struct {
	ModelID         string   `json:"model_id"`
	Model           string   `json:"model,omitempty"`
	Operation       string   `json:"operation"`
	Scenario        string   `json:"scenario,omitempty"`
	ImageCount      int      `json:"image_count,omitempty"`
	N               int      `json:"n,omitempty"`
	InputAssetIDs   []string `json:"input_asset_ids,omitempty"`
	IdempotencyKey  string   `json:"idempotency_key,omitempty"`
	ParentRequestID string   `json:"parent_request_id,omitempty"`
}

func requireProjectScopedPrincipal(c *gin.Context) (*maas.MaaSPrincipal, bool) {
	setPrivateNoStore(c)
	principal := catalogPrincipalFromContext(c)
	if principal == nil || principal.OrganizationID <= 0 || principal.ProjectID <= 0 {
		writeErrorWithStatus(c, http.StatusUnauthorized, "unauthorized", "project-scoped credential required")
		return nil, false
	}
	return principal, true
}

// POST /maas/v1/jobs
func (h *jobHandler) createJob(c *gin.Context) {
	principal, ok := requireProjectScopedPrincipal(c)
	if !ok {
		return
	}

	if c.Request == nil || c.Request.Body == nil {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, maxJSONBodyBytes+1))
	if err != nil || len(rawBody) > maxJSONBodyBytes || len(strings.TrimSpace(string(rawBody))) == 0 {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	var req createJobRequest
	if err := common.Unmarshal(rawBody, &req); err != nil {
		writeError(c, maas.ErrInvalidInput)
		return
	}

	modelID := strings.TrimSpace(req.ModelID)
	if modelID == "" {
		modelID = strings.TrimSpace(req.Model)
	}
	if req.ImageCount < 0 || req.N < 0 {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	imageCount := req.ImageCount
	if imageCount == 0 && req.N > 0 {
		imageCount = req.N
	}
	idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if idempotencyKey == "" {
		idempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	}

	reqID := requestIDFromContext(c)
	headers := map[string]string{}
	if ct := strings.TrimSpace(c.GetHeader("Content-Type")); ct != "" {
		headers["Content-Type"] = ct
	}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}

	job, err := h.jobSvc.CreateJob(c.Request.Context(), maas.CreateJobInput{
		Principal:       *principal,
		ModelID:         modelID,
		Operation:       strings.TrimSpace(req.Operation),
		Scenario:        strings.TrimSpace(req.Scenario),
		RequestID:       reqID,
		RootRequestID:   reqID,
		ParentRequestID: strings.TrimSpace(req.ParentRequestID),
		IdempotencyKey:  idempotencyKey,
		PayloadHash:     maas.SHA256Hex(string(rawBody)),
		ImageCount:      imageCount,
		InputAssetIDs:   req.InputAssetIDs,
		Headers:         headers,
		Body:            rawBody,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	status := http.StatusCreated
	if job != nil && job.Replayed {
		status = http.StatusOK
	}
	writeSuccess(c, status, job)
}

// GET /maas/v1/jobs
func (h *jobHandler) listJobs(c *gin.Context) {
	principal, ok := requireProjectScopedPrincipal(c)
	if !ok {
		return
	}
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	page, size, _ := maas.NormalizePage(pageReq)

	var projectKeyID int64
	if principal.IsProjectKey() {
		projectKeyID = principal.ProjectKeyID
	}

	res, err := h.jobSvc.ListJobs(c.Request.Context(), maas.ListJobsInput{
		OrganizationID: principal.OrganizationID,
		ProjectID:      principal.ProjectID,
		ProjectKeyID:   projectKeyID,
		OperationType:  strings.TrimSpace(c.Query("operation_type")),
		ExecutionState: strings.TrimSpace(c.Query("execution_state")),
		DeliveryState:  strings.TrimSpace(c.Query("delivery_state")),
		Page:           page,
		PageSize:       size,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, res)
}

// GET /maas/v1/jobs/:job
func (h *jobHandler) getJob(c *gin.Context) {
	principal, ok := requireProjectScopedPrincipal(c)
	if !ok {
		return
	}
	var projectKeyID int64
	if principal.IsProjectKey() {
		projectKeyID = principal.ProjectKeyID
	}
	job, err := h.jobSvc.GetJob(c.Request.Context(), principal.OrganizationID, principal.ProjectID, projectKeyID, strings.TrimSpace(c.Param("job")))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, job)
}
