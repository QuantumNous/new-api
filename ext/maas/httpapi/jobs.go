package httpapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type jobHandler struct {
	db     *gorm.DB
	jobSvc *maas.JobService
}

func newJobHandler(db *gorm.DB) *jobHandler {
	return &jobHandler{
		db:     db,
		jobSvc: maas.NewJobService(db, nil),
	}
}

type createJobRequest struct {
	ModelID              string   `json:"model_id"`
	Model                string   `json:"model,omitempty"`
	Operation            string   `json:"operation"`
	Scenario             string   `json:"scenario,omitempty"`
	ImageCount           int      `json:"image_count,omitempty"`
	N                    int      `json:"n,omitempty"`
	DurationSeconds      *int     `json:"duration_seconds,omitempty"`
	Seconds              *int     `json:"seconds,omitempty"`
	InputCharacters      *int64   `json:"input_characters,omitempty"`
	AudioDurationSeconds *int64   `json:"audio_duration_seconds,omitempty"`
	AudioBytes           *int64   `json:"audio_bytes,omitempty"`
	Voice                string   `json:"voice,omitempty"`
	Format               string   `json:"format,omitempty"`
	InputAssetIDs        []string `json:"input_asset_ids,omitempty"`
	IdempotencyKey       string   `json:"idempotency_key,omitempty"`
	ParentRequestID      string   `json:"parent_request_id,omitempty"`
}

type cancelJobRequest struct {
	Reason string `json:"reason,omitempty"`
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
	operation := strings.TrimSpace(req.Operation)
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

	if operation == maas.OperationAudioSynthesize || operation == maas.OperationAudioTranscribe {
		if idempotencyKey == "" {
			writeError(c, maas.ErrInvalidInput)
			return
		}
		var inputCharacters int64
		if req.InputCharacters != nil {
			if *req.InputCharacters < 0 || *req.InputCharacters > maas.MaxTTSInputCharacters {
				writeError(c, maas.ErrInvalidInput)
				return
			}
			inputCharacters = *req.InputCharacters
		}
		var audioDurationSeconds int64
		switch {
		case req.AudioDurationSeconds != nil:
			if *req.AudioDurationSeconds < 0 || *req.AudioDurationSeconds > maas.MaxASRAudioDurationSeconds {
				writeError(c, maas.ErrInvalidInput)
				return
			}
			audioDurationSeconds = *req.AudioDurationSeconds
		case req.DurationSeconds != nil:
			if *req.DurationSeconds < 0 || int64(*req.DurationSeconds) > maas.MaxASRAudioDurationSeconds {
				writeError(c, maas.ErrInvalidInput)
				return
			}
			audioDurationSeconds = int64(*req.DurationSeconds)
		case req.Seconds != nil:
			if *req.Seconds < 0 || int64(*req.Seconds) > maas.MaxASRAudioDurationSeconds {
				writeError(c, maas.ErrInvalidInput)
				return
			}
			audioDurationSeconds = int64(*req.Seconds)
		}
		var audioBytes int64
		if req.AudioBytes != nil {
			if *req.AudioBytes < 0 || *req.AudioBytes > maas.MaxASRAudioBytes {
				writeError(c, maas.ErrInvalidInput)
				return
			}
			audioBytes = *req.AudioBytes
		}

		admitted, err := h.jobSvc.AdmitAudioOperation(c.Request.Context(), maas.AdmitAudioInput{
			Principal:            *principal,
			ModelID:              modelID,
			Operation:            operation,
			Scenario:             strings.TrimSpace(req.Scenario),
			RequestID:            reqID,
			RootRequestID:        reqID,
			ParentRequestID:      strings.TrimSpace(req.ParentRequestID),
			PayloadHash:          maas.SHA256Hex(string(rawBody)),
			IdempotencyKey:       idempotencyKey,
			InputCharacters:      inputCharacters,
			AudioDurationSeconds: audioDurationSeconds,
			AudioBytes:           audioBytes,
			Voice:                strings.TrimSpace(req.Voice),
			Format:               strings.TrimSpace(req.Format),
			InputAssetIDs:        req.InputAssetIDs,
			Headers:              headers,
			Body:                 rawBody,
			Async:                true,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		var projectKeyID int64
		if principal.IsProjectKey() {
			projectKeyID = principal.ProjectKeyID
		}
		job, err := h.jobSvc.GetJob(c.Request.Context(), principal.OrganizationID, principal.ProjectID, projectKeyID, admitted.Operation.PublicID)
		if err != nil {
			writeError(c, err)
			return
		}
		job.Replayed = admitted.Replayed
		status := http.StatusCreated
		if job.Replayed {
			status = http.StatusOK
		}
		writeSuccess(c, status, job)
		return
	}

	if req.ImageCount < 0 || req.N < 0 {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	if req.DurationSeconds != nil && (*req.DurationSeconds < -1 || *req.DurationSeconds > maas.MaxVideoDurationSeconds) {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	if req.Seconds != nil && (*req.Seconds < -1 || *req.Seconds > maas.MaxVideoDurationSeconds) {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	imageCount := req.ImageCount
	if imageCount == 0 && req.N > 0 {
		imageCount = req.N
	}
	durationSeconds := 0
	if req.DurationSeconds != nil {
		durationSeconds = *req.DurationSeconds
	} else if req.Seconds != nil {
		durationSeconds = *req.Seconds
	}

	job, err := h.jobSvc.CreateJob(c.Request.Context(), maas.CreateJobInput{
		Principal:       *principal,
		ModelID:         modelID,
		Operation:       operation,
		Scenario:        strings.TrimSpace(req.Scenario),
		RequestID:       reqID,
		RootRequestID:   reqID,
		ParentRequestID: strings.TrimSpace(req.ParentRequestID),
		IdempotencyKey:  idempotencyKey,
		PayloadHash:     maas.SHA256Hex(string(rawBody)),
		ImageCount:      imageCount,
		DurationSeconds: durationSeconds,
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

func (h *jobHandler) requireJobInvokePrincipal(c *gin.Context) (*maas.MaaSPrincipal, bool) {
	principal, ok := requireProjectScopedPrincipal(c)
	if !ok {
		return nil, false
	}
	if !principal.IsProjectKey() && !principal.IsSession() {
		writeError(c, maas.ErrForbidden)
		return nil, false
	}
	if principal.IsSession() {
		if h.db == nil {
			writeError(c, maas.ErrMaaSUnavailable)
			return nil, false
		}
		ctxDB := h.db.WithContext(c.Request.Context())
		orgRole, err := maas.ResolveOrgRole(ctxDB, principal.OrganizationID, principal.ActorUserID)
		if err != nil {
			writeError(c, err)
			return nil, false
		}
		projectRole, err := maas.ResolveProjectRole(ctxDB, principal.OrganizationID, principal.ProjectID, principal.ActorUserID)
		if err != nil {
			writeError(c, err)
			return nil, false
		}
		if !maas.CanInvokeProject(orgRole, projectRole) {
			writeError(c, maas.ErrForbidden)
			return nil, false
		}
	}
	return principal, true
}

func etagMatches(ifNoneMatch, etag string) bool {
	ifNoneMatch = strings.TrimSpace(ifNoneMatch)
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	target := strings.TrimPrefix(etag, "W/")
	for candidate := range strings.SplitSeq(ifNoneMatch, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" {
			return true
		}
		if strings.TrimPrefix(candidate, "W/") == target {
			return true
		}
	}
	return false
}

// GET /maas/v1/jobs/:job
func (h *jobHandler) getJob(c *gin.Context) {
	principal, ok := requireProjectScopedPrincipal(c)
	if !ok {
		return
	}
	jobPublicID := strings.TrimSpace(c.Param("job"))
	if jobPublicID == "" {
		writeError(c, maas.ErrNotFound)
		return
	}
	job, err := maas.DefaultJobStatusCache().GetOrLoad(
		c.Request.Context(),
		principal.OrganizationID,
		principal.ProjectID,
		jobPublicID,
		func(ctx context.Context) (*maas.JobView, error) {
			return h.jobSvc.GetJob(ctx, principal.OrganizationID, principal.ProjectID, 0, jobPublicID)
		},
	)
	if err != nil {
		writeError(c, err)
		return
	}
	if principal.IsProjectKey() && job.ProjectKeyID != principal.ProjectKeyID {
		writeError(c, maas.ErrNotFound)
		return
	}

	etag := fmt.Sprintf(`W/"%s-v%d"`, job.ID, job.Version)
	c.Header("ETag", etag)
	c.Header("X-MaaS-Poll-After", strconv.Itoa(job.PollAfterSeconds))
	if etagMatches(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	writeSuccess(c, http.StatusOK, job)
}

// POST /maas/v1/jobs/:job/cancel
func (h *jobHandler) cancelJob(c *gin.Context) {
	principal, ok := h.requireJobInvokePrincipal(c)
	if !ok {
		return
	}
	jobPublicID := strings.TrimSpace(c.Param("job"))
	if jobPublicID == "" {
		writeError(c, maas.ErrNotFound)
		return
	}
	var req cancelJobRequest
	if err := decodeOptionalJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	var projectKeyID int64
	if principal.IsProjectKey() {
		projectKeyID = principal.ProjectKeyID
	}
	job, err := h.jobSvc.CancelJob(c.Request.Context(), maas.CancelJobInput{
		OrganizationID: principal.OrganizationID,
		ProjectID:      principal.ProjectID,
		ProjectKeyID:   projectKeyID,
		JobPublicID:    jobPublicID,
		Reason:         strings.TrimSpace(req.Reason),
	})
	if err != nil {
		writeError(c, err)
		return
	}
	maas.InvalidateJobStatusCache(c.Request.Context(), principal.OrganizationID, principal.ProjectID, job.ID)
	writeSuccess(c, http.StatusOK, job)
}

// POST /maas/v1/jobs/:job/retry
func (h *jobHandler) retryJob(c *gin.Context) {
	principal, ok := h.requireJobInvokePrincipal(c)
	if !ok {
		return
	}
	jobPublicID := strings.TrimSpace(c.Param("job"))
	if jobPublicID == "" {
		writeError(c, maas.ErrNotFound)
		return
	}
	idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if idempotencyKey == "" {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	job, err := h.jobSvc.RetryJob(c.Request.Context(), maas.RetryJobInput{
		Principal:      *principal,
		JobPublicID:    jobPublicID,
		IdempotencyKey: idempotencyKey,
		RequestID:      requestIDFromContext(c),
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
