package maas

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	outboxEventTypeBillingSettled = "maas.billing.settled"
	// OutboxEventTypeAssetTransfer identifies transactional outbox events that transfer
	// upstream media URLs into private MaaS asset storage without re-generating.
	OutboxEventTypeAssetTransfer = "maas.asset.transfer"
	// OutboxEventTypeImageJobExecute identifies transactional outbox events that execute
	// admitted async P3 image jobs against upstream channels.
	OutboxEventTypeImageJobExecute = "maas.job.image.execute"
	// OutboxEventTypeAudioJobExecute identifies transactional outbox events that execute
	// admitted async P5 audio jobs (TTS/ASR) against upstream channels.
	OutboxEventTypeAudioJobExecute = "maas.job.audio.execute"
	outboxDestinationInternal      = "internal"

	// workerOutboxLease grants enough time for external asset transfers and upstream image generation.
	workerOutboxLease = 90 * time.Second

	// AttemptSubmitSubmitting marks an OperationAttempt whose upstream submit RPC has been
	// initiated so a crashed/retried worker never blind-retries a duplicate upstream submit.
	AttemptSubmitSubmitting = "submitting"

	videoInitialPollDelaySeconds = 5
	videoPollRescheduleSeconds   = 5
	videoPollBackoffSeconds      = 10
	videoPollLease               = 60 * time.Second
	maxVideoPollAge              = 2 * time.Hour
)

// VideoJobSubmitRequest carries the outbox payload for submitting an async P4 video job.
type VideoJobSubmitRequest struct {
	OperationID     int64    `json:"operation_id"`
	AttemptID       int64    `json:"attempt_id"`
	OrganizationID  int64    `json:"organization_id"`
	ProjectID       int64    `json:"project_id"`
	BindingID       int64    `json:"binding_id"`
	ChannelID       int      `json:"channel_id"`
	UpstreamModel   string   `json:"upstream_model"`
	Operation       string   `json:"operation"`
	Scenario        string   `json:"scenario"`
	DurationSeconds int      `json:"duration_seconds"`
	InputAssetIDs   []string `json:"input_asset_ids,omitempty"`
	IdempotencyKey  string   `json:"idempotency_key,omitempty"`
	RequestBody     string   `json:"request_body,omitempty"`
}

// VideoJobSubmitResult carries the upstream submission outcome for a P4 video job.
type VideoJobSubmitResult struct {
	ProviderRequestID     string   `json:"provider_request_id,omitempty"`
	ProviderTaskID        string   `json:"provider_task_id,omitempty"`
	Status                string   `json:"status"`
	HTTPStatus            int      `json:"http_status"`
	LatencyMs             int64    `json:"latency_ms"`
	OutputURLs            []string `json:"output_urls,omitempty"`
	ActualDurationSeconds int      `json:"actual_duration_seconds,omitempty"`
}

// VideoJobPollRequest carries the parameters for polling an in-flight P4 video job.
type VideoJobPollRequest struct {
	OperationID    int64  `json:"operation_id"`
	AttemptID      int64  `json:"attempt_id"`
	OrganizationID int64  `json:"organization_id"`
	ProjectID      int64  `json:"project_id"`
	BindingID      int64  `json:"binding_id"`
	ChannelID      int    `json:"channel_id"`
	ProviderTaskID string `json:"provider_task_id"`
}

// VideoJobPollResult carries the upstream poll outcome for a P4 video job.
type VideoJobPollResult struct {
	Status                string   `json:"status"`
	HTTPStatus            int      `json:"http_status"`
	LatencyMs             int64    `json:"latency_ms"`
	OutputURLs            []string `json:"output_urls,omitempty"`
	ActualDurationSeconds int      `json:"actual_duration_seconds,omitempty"`
	ErrorCode             string   `json:"error_code,omitempty"`
	ErrorMessage          string   `json:"error_message,omitempty"`
}

// VideoJobCancelRequest carries the outbox payload for cancelling an async P4 video job.
type VideoJobCancelRequest struct {
	OperationID    int64  `json:"operation_id"`
	AttemptID      int64  `json:"attempt_id"`
	OrganizationID int64  `json:"organization_id"`
	ProjectID      int64  `json:"project_id"`
	BindingID      int64  `json:"binding_id"`
	ChannelID      int    `json:"channel_id"`
	UpstreamModel  string `json:"upstream_model,omitempty"`
	ProviderTaskID string `json:"provider_task_id,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// VideoJobCancelResult carries the upstream cancellation outcome for a P4 video job.
type VideoJobCancelResult struct {
	ConfirmedCancelled    bool     `json:"confirmed_cancelled"`
	AlreadySucceeded      bool     `json:"already_succeeded"`
	HTTPStatus            int      `json:"http_status"`
	LatencyMs             int64    `json:"latency_ms"`
	OutputURLs            []string `json:"output_urls,omitempty"`
	ActualDurationSeconds int      `json:"actual_duration_seconds,omitempty"`
}

// VideoJobSubmitter submits an admitted P4 video job to an upstream provider.
type VideoJobSubmitter func(ctx context.Context, req VideoJobSubmitRequest) (*VideoJobSubmitResult, error)

// VideoJobPoller polls an in-flight P4 video job at an upstream provider.
type VideoJobPoller func(ctx context.Context, req VideoJobPollRequest) (*VideoJobPollResult, error)

// VideoJobCanceller requests cancellation of an in-flight P4 video job at an upstream provider.
type VideoJobCanceller func(ctx context.Context, req VideoJobCancelRequest) (*VideoJobCancelResult, error)

var (
	videoJobExecutorMu       sync.RWMutex
	defaultVideoJobSubmitter VideoJobSubmitter
	defaultVideoJobPoller    VideoJobPoller
	defaultVideoJobCanceller VideoJobCanceller
)

// SetDefaultVideoJobExecutors registers the process-wide P4 video submit, poll, and cancel executors.
func SetDefaultVideoJobExecutors(submitter VideoJobSubmitter, poller VideoJobPoller, canceller VideoJobCanceller) {
	videoJobExecutorMu.Lock()
	defer videoJobExecutorMu.Unlock()
	defaultVideoJobSubmitter = submitter
	defaultVideoJobPoller = poller
	defaultVideoJobCanceller = canceller
}

func getDefaultVideoJobSubmitter() VideoJobSubmitter {
	videoJobExecutorMu.RLock()
	defer videoJobExecutorMu.RUnlock()
	return defaultVideoJobSubmitter
}

func getDefaultVideoJobPoller() VideoJobPoller {
	videoJobExecutorMu.RLock()
	defer videoJobExecutorMu.RUnlock()
	return defaultVideoJobPoller
}

func getDefaultVideoJobCanceller() VideoJobCanceller {
	videoJobExecutorMu.RLock()
	defer videoJobExecutorMu.RUnlock()
	return defaultVideoJobCanceller
}

// ImageJobExecutionRequest carries the outbox payload for executing an async P3 image job.
type ImageJobExecutionRequest struct {
	OperationID    int64    `json:"operation_id"`
	AttemptID      int64    `json:"attempt_id"`
	OrganizationID int64    `json:"organization_id"`
	ProjectID      int64    `json:"project_id"`
	BindingID      int64    `json:"binding_id"`
	ChannelID      int      `json:"channel_id"`
	UpstreamModel  string   `json:"upstream_model"`
	Operation      string   `json:"operation"`
	Scenario       string   `json:"scenario"`
	ImageCount     int      `json:"image_count"`
	InputAssetIDs  []string `json:"input_asset_ids,omitempty"`
	RequestBody    string   `json:"request_body,omitempty"`
}

// ImageJobExecutionResult carries the upstream execution outcome used to settle an async P3 image job.
type ImageJobExecutionResult struct {
	ProviderRequestID string   `json:"provider_request_id,omitempty"`
	HTTPStatus        int      `json:"http_status"`
	LatencyMs         int64    `json:"latency_ms"`
	ActualImageCount  int      `json:"actual_image_count"`
	OutputURLs        []string `json:"output_urls,omitempty"`
	OutputBase64Count int      `json:"output_base64_count"`
}

// ImageJobExecutor executes an admitted async P3 image job against an upstream channel.
type ImageJobExecutor func(ctx context.Context, req ImageJobExecutionRequest) (*ImageJobExecutionResult, error)

var (
	imageJobExecutorMu      sync.RWMutex
	defaultImageJobExecutor ImageJobExecutor
)

// SetDefaultImageJobExecutor registers the process-wide executor for async maas.job.image.execute outbox events.
func SetDefaultImageJobExecutor(fn ImageJobExecutor) {
	imageJobExecutorMu.Lock()
	defer imageJobExecutorMu.Unlock()
	defaultImageJobExecutor = fn
}

func getDefaultImageJobExecutor() ImageJobExecutor {
	imageJobExecutorMu.RLock()
	defer imageJobExecutorMu.RUnlock()
	return defaultImageJobExecutor
}

// AudioJobExecutionRequest carries the outbox payload for executing an async P5 audio job.
type AudioJobExecutionRequest struct {
	OperationID          int64    `json:"operation_id"`
	AttemptID            int64    `json:"attempt_id"`
	OrganizationID       int64    `json:"organization_id"`
	ProjectID            int64    `json:"project_id"`
	BindingID            int64    `json:"binding_id"`
	ChannelID            int      `json:"channel_id"`
	UpstreamModel        string   `json:"upstream_model"`
	Operation            string   `json:"operation"`
	Scenario             string   `json:"scenario"`
	InputCharacters      int64    `json:"input_characters,omitempty"`
	AudioDurationSeconds int64    `json:"audio_duration_seconds,omitempty"`
	Voice                string   `json:"voice,omitempty"`
	Format               string   `json:"format,omitempty"`
	InputAssetIDs        []string `json:"input_asset_ids,omitempty"`
	RequestBody          string   `json:"request_body,omitempty"`
}

// AudioJobExecutionResult carries the upstream execution outcome used to settle an async P5 audio job.
type AudioJobExecutionResult struct {
	ProviderRequestID     string `json:"provider_request_id,omitempty"`
	HTTPStatus            int    `json:"http_status"`
	LatencyMs             int64  `json:"latency_ms"`
	ActualCharacters      int64  `json:"actual_characters,omitempty"`
	ActualDurationSeconds int64  `json:"actual_duration_seconds,omitempty"`
	PromptTokens          int64  `json:"prompt_tokens,omitempty"`
	CompletionTokens      int64  `json:"completion_tokens,omitempty"`
	AudioInputTokens      int64  `json:"audio_input_tokens,omitempty"`
	AudioOutputTokens     int64  `json:"audio_output_tokens,omitempty"`
	OutputAudioBytes      int64  `json:"output_audio_bytes,omitempty"`
	PartialOutput         bool   `json:"partial_output,omitempty"`
}

// AudioJobExecutor executes an admitted async P5 audio job against an upstream channel.
type AudioJobExecutor func(ctx context.Context, req AudioJobExecutionRequest) (*AudioJobExecutionResult, error)

var (
	audioJobExecutorMu      sync.RWMutex
	defaultAudioJobExecutor AudioJobExecutor
)

// SetDefaultAudioJobExecutor registers the process-wide executor for async maas.job.audio.execute outbox events.
func SetDefaultAudioJobExecutor(fn AudioJobExecutor) {
	audioJobExecutorMu.Lock()
	defer audioJobExecutorMu.Unlock()
	defaultAudioJobExecutor = fn
}

func getDefaultAudioJobExecutor() AudioJobExecutor {
	audioJobExecutorMu.RLock()
	defer audioJobExecutorMu.RUnlock()
	return defaultAudioJobExecutor
}

type assetTransferOutboxPayload struct {
	OrganizationID int64  `json:"organization_id"`
	ProjectID      int64  `json:"project_id"`
	OperationID    int64  `json:"operation_id"`
	AssetID        int64  `json:"asset_id"`
	AssetPublicID  string `json:"asset_public_id"`
	OriginalURL    string `json:"original_url"`
}

// BackgroundWorkerConfig configures intervals and batch limits for master-node MaaS background workers.
type BackgroundWorkerConfig struct {
	OutboxInterval            time.Duration
	VideoPollInterval         time.Duration
	ReservationExpiryInterval time.Duration
	WatchdogInterval          time.Duration
	StuckPaymentThreshold     time.Duration
	BatchLimit                int
}

// DefaultBackgroundWorkerConfig returns the default production schedule for MaaS background workers.
func DefaultBackgroundWorkerConfig() BackgroundWorkerConfig {
	return BackgroundWorkerConfig{
		OutboxInterval:            30 * time.Second,
		VideoPollInterval:         10 * time.Second,
		ReservationExpiryInterval: 2 * time.Minute,
		WatchdogInterval:          5 * time.Minute,
		StuckPaymentThreshold:     5 * time.Minute,
		BatchLimit:                50,
	}
}

func normalizeBackgroundWorkerConfig(cfg BackgroundWorkerConfig) BackgroundWorkerConfig {
	def := DefaultBackgroundWorkerConfig()
	if cfg.OutboxInterval <= 0 {
		cfg.OutboxInterval = def.OutboxInterval
	}
	if cfg.VideoPollInterval <= 0 {
		cfg.VideoPollInterval = def.VideoPollInterval
	}
	if cfg.ReservationExpiryInterval <= 0 {
		cfg.ReservationExpiryInterval = def.ReservationExpiryInterval
	}
	if cfg.WatchdogInterval <= 0 {
		cfg.WatchdogInterval = def.WatchdogInterval
	}
	if cfg.StuckPaymentThreshold <= 0 {
		cfg.StuckPaymentThreshold = def.StuckPaymentThreshold
	}
	if cfg.BatchLimit <= 0 {
		cfg.BatchLimit = def.BatchLimit
	}
	return cfg
}

// WatchdogTickReport summarizes one execution of RunWatchdogTick.
type WatchdogTickReport struct {
	ExpiredReservations int
	ReconciledAccounts  int
	DriftedAccounts     []ReconciliationResult
	StuckPaymentEvents  []PaymentEvent
}

// RunOutboxTick claims pending outbox events, completes internal maas.billing.settled events,
// executes async image job and asset transfer events, and marks unknown or errored events as
// failed for backoff retry or dead-lettering.
func RunOutboxTick(ctx context.Context, db *gorm.DB, limit int) (int, error) {
	if db == nil {
		return 0, ErrMaaSUnavailable
	}

	outboxSvc := NewOutboxService(db)
	events, err := outboxSvc.ClaimPendingOutboxEvents(ctx, limit, workerOutboxLease)
	if err != nil {
		return 0, err
	}

	processed := 0
	var errs []error
	for _, evt := range events {
		if evt.Destination == outboxDestinationInternal && evt.EventType == outboxEventTypeBillingSettled {
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				errs = append(errs, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr))
				continue
			}
			processed++
			continue
		}
		if evt.Destination == outboxDestinationInternal && evt.EventType == OutboxEventTypeAssetTransfer {
			handled, handleErr := handleAssetTransferOutboxEvent(ctx, db, outboxSvc, evt)
			if handleErr != nil {
				errs = append(errs, handleErr)
			}
			if handled {
				processed++
			}
			continue
		}
		if evt.Destination == outboxDestinationInternal && evt.EventType == OutboxEventTypeImageJobExecute {
			handled, handleErr := handleImageJobExecuteOutboxEvent(ctx, db, outboxSvc, evt)
			if handleErr != nil {
				errs = append(errs, handleErr)
			}
			if handled {
				processed++
			}
			continue
		}
		if evt.Destination == outboxDestinationInternal && evt.EventType == OutboxEventTypeAudioJobExecute {
			handled, handleErr := handleAudioJobExecuteOutboxEvent(ctx, db, outboxSvc, evt)
			if handleErr != nil {
				errs = append(errs, handleErr)
			}
			if handled {
				processed++
			}
			continue
		}
		if evt.Destination == outboxDestinationInternal && evt.EventType == OutboxEventTypeVideoJobSubmit {
			handled, handleErr := handleVideoJobSubmitOutboxEvent(ctx, db, outboxSvc, evt)
			if handleErr != nil {
				errs = append(errs, handleErr)
			}
			if handled {
				processed++
			}
			continue
		}
		if evt.Destination == outboxDestinationInternal && evt.EventType == OutboxEventTypeVideoJobCancel {
			handled, handleErr := handleVideoJobCancelOutboxEvent(ctx, db, outboxSvc, evt)
			if handleErr != nil {
				errs = append(errs, handleErr)
			}
			if handled {
				processed++
			}
			continue
		}

		reason := fmt.Sprintf("unsupported outbox event destination=%q type=%q", evt.Destination, evt.EventType)
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, reason, 0); failErr != nil {
			errs = append(errs, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr))
		}
	}

	return processed, errors.Join(errs...)
}

func handleImageJobExecuteOutboxEvent(ctx context.Context, db *gorm.DB, outboxSvc *OutboxService, evt OutboxEvent) (bool, error) {
	var req ImageJobExecutionRequest
	if err := common.UnmarshalJsonStr(evt.Payload, &req); err != nil || req.OperationID <= 0 || req.AttemptID <= 0 || req.OrganizationID <= 0 {
		reason := "invalid image job execute payload: missing operation_id, attempt_id, or organization_id"
		if err != nil {
			reason = fmt.Sprintf("invalid image job execute payload: %v", err)
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, reason, 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	var op Operation
	if err := db.WithContext(ctx).Where("id = ? AND organization_id = ?", req.OperationID, req.OrganizationID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
			}
			return true, nil
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, fmt.Sprintf("load operation %d: %v", req.OperationID, err), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}
	if slices.Contains(validTerminalExecStates, op.ExecutionState) {
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	admissionSvc := NewAdmissionService(db, nil)
	executor := getDefaultImageJobExecutor()
	if executor == nil {
		if failOpErr := admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
			OrganizationID: req.OrganizationID,
			OperationID:    req.OperationID,
			AttemptID:      req.AttemptID,
			SubmitState:    AttemptSubmitFailed,
			ErrorCode:      ErrorCode(ErrMaaSUnavailable),
			ErrorMessage:   "image job executor is not configured",
			ReleaseReason:  "image_job_executor_unconfigured",
		}); failOpErr != nil && !errors.Is(failOpErr, ErrConflict) && !errors.Is(failOpErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, failOpErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("fail and release operation %d without executor: %w", req.OperationID, failOpErr)
		}
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	res, execErr := executor(ctx, req)
	if execErr == nil && res == nil {
		execErr = fmt.Errorf("%w: image job executor returned nil result", ErrInvalidInput)
	}
	if execErr == nil {
		jobSvc := NewJobService(db, nil)
		_, settleErr := jobSvc.SettleImageOperation(ctx, SettleImageInput{
			OrganizationID:    req.OrganizationID,
			OperationID:       req.OperationID,
			AttemptID:         req.AttemptID,
			ProviderRequestID: res.ProviderRequestID,
			HTTPStatus:        res.HTTPStatus,
			LatencyMs:         res.LatencyMs,
			ActualImageCount:  res.ActualImageCount,
			OutputURLs:        res.OutputURLs,
			OutputBase64Count: res.OutputBase64Count,
			Body:              []byte(req.RequestBody),
		})
		if settleErr != nil && !errors.Is(settleErr, ErrConflict) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, settleErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("settle image operation %d: %w", req.OperationID, settleErr)
		}
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	retryable := errors.Is(execErr, ErrMaaSUnavailable)
	exhausted := evt.MaxAttempts > 0 && evt.Attempts >= evt.MaxAttempts
	if retryable && !exhausted {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, execErr.Error(), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	releaseReason := "image_job_execution_failed"
	if retryable && exhausted {
		releaseReason = "image_job_retries_exhausted"
	}
	if failOpErr := admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
		OrganizationID: req.OrganizationID,
		OperationID:    req.OperationID,
		AttemptID:      req.AttemptID,
		SubmitState:    AttemptSubmitFailed,
		ErrorCode:      ErrorCode(execErr),
		ErrorMessage:   execErr.Error(),
		ReleaseReason:  releaseReason,
	}); failOpErr != nil && !errors.Is(failOpErr, ErrConflict) && !errors.Is(failOpErr, ErrNotFound) {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, failOpErr.Error(), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, fmt.Errorf("fail and release operation %d: %w", req.OperationID, failOpErr)
	}

	if retryable && exhausted {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, execErr.Error(), 0); failErr != nil {
			return false, fmt.Errorf("dead-letter outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
		return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
	}
	InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
	return true, nil
}

func handleAudioJobExecuteOutboxEvent(ctx context.Context, db *gorm.DB, outboxSvc *OutboxService, evt OutboxEvent) (bool, error) {
	var req AudioJobExecutionRequest
	if err := common.UnmarshalJsonStr(evt.Payload, &req); err != nil || req.OperationID <= 0 || req.AttemptID <= 0 || req.OrganizationID <= 0 {
		reason := "invalid audio job execute payload: missing operation_id, attempt_id, or organization_id"
		if err != nil {
			reason = fmt.Sprintf("invalid audio job execute payload: %v", err)
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, reason, 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	var op Operation
	if err := db.WithContext(ctx).Where("id = ? AND organization_id = ?", req.OperationID, req.OrganizationID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
			}
			return true, nil
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, fmt.Sprintf("load operation %d: %v", req.OperationID, err), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}
	if slices.Contains(validTerminalExecStates, op.ExecutionState) {
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	admissionSvc := NewAdmissionService(db, nil)
	executor := getDefaultAudioJobExecutor()
	if executor == nil {
		if failOpErr := admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
			OrganizationID: req.OrganizationID,
			OperationID:    req.OperationID,
			AttemptID:      req.AttemptID,
			SubmitState:    AttemptSubmitFailed,
			ErrorCode:      ErrorCode(ErrMaaSUnavailable),
			ErrorMessage:   "audio job executor is not configured",
			ReleaseReason:  "audio_job_executor_unconfigured",
		}); failOpErr != nil && !errors.Is(failOpErr, ErrConflict) && !errors.Is(failOpErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, failOpErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("fail and release audio operation %d without executor: %w", req.OperationID, failOpErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	res, execErr := executor(ctx, req)
	if execErr == nil && res == nil {
		execErr = fmt.Errorf("%w: audio job executor returned nil result", ErrInvalidInput)
	}
	if execErr == nil {
		jobSvc := NewJobService(db, nil)
		_, settleErr := jobSvc.SettleAudioOperation(ctx, SettleAudioInput{
			OrganizationID:        req.OrganizationID,
			OperationID:           req.OperationID,
			AttemptID:             req.AttemptID,
			ProviderRequestID:     res.ProviderRequestID,
			HTTPStatus:            res.HTTPStatus,
			LatencyMs:             res.LatencyMs,
			ActualCharacters:      res.ActualCharacters,
			ActualDurationSeconds: res.ActualDurationSeconds,
			PromptTokens:          res.PromptTokens,
			CompletionTokens:      res.CompletionTokens,
			AudioInputTokens:      res.AudioInputTokens,
			AudioOutputTokens:     res.AudioOutputTokens,
			OutputAudioBytes:      res.OutputAudioBytes,
			PartialOutput:         res.PartialOutput,
			Body:                  []byte(req.RequestBody),
		})
		if settleErr != nil && !errors.Is(settleErr, ErrConflict) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, settleErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("settle audio operation %d: %w", req.OperationID, settleErr)
		}
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	retryable := errors.Is(execErr, ErrMaaSUnavailable)
	exhausted := evt.MaxAttempts > 0 && evt.Attempts >= evt.MaxAttempts
	if retryable && !exhausted {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, execErr.Error(), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	releaseReason := "audio_job_execution_failed"
	if retryable && exhausted {
		releaseReason = "audio_job_retries_exhausted"
	}
	if failOpErr := admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
		OrganizationID: req.OrganizationID,
		OperationID:    req.OperationID,
		AttemptID:      req.AttemptID,
		SubmitState:    AttemptSubmitFailed,
		ErrorCode:      ErrorCode(execErr),
		ErrorMessage:   execErr.Error(),
		ReleaseReason:  releaseReason,
	}); failOpErr != nil && !errors.Is(failOpErr, ErrConflict) && !errors.Is(failOpErr, ErrNotFound) {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, failOpErr.Error(), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, fmt.Errorf("fail and release audio operation %d: %w", req.OperationID, failOpErr)
	}
	InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)

	if retryable && exhausted {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, execErr.Error(), 0); failErr != nil {
			return false, fmt.Errorf("dead-letter outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
		return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
	}
	return true, nil
}

func normalizeVideoProviderStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ExecStateQueued, "pending", "submitted":
		return ExecStateQueued
	case ExecStateRunning, "in_progress", "processing":
		return ExecStateRunning
	case ExecStateSucceeded, "completed", "success":
		return ExecStateSucceeded
	case ExecStateFailed, "error":
		return ExecStateFailed
	case ExecStateCancelled, "canceled":
		return ExecStateCancelled
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func handleVideoJobSubmitOutboxEvent(ctx context.Context, db *gorm.DB, outboxSvc *OutboxService, evt OutboxEvent) (bool, error) {
	var req VideoJobSubmitRequest
	if err := common.UnmarshalJsonStr(evt.Payload, &req); err != nil || req.OperationID <= 0 || req.AttemptID <= 0 || req.OrganizationID <= 0 {
		reason := "invalid video job submit payload: missing operation_id, attempt_id, or organization_id"
		if err != nil {
			reason = fmt.Sprintf("invalid video job submit payload: %v", err)
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, reason, 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	var op Operation
	if err := db.WithContext(ctx).Where("id = ? AND organization_id = ?", req.OperationID, req.OrganizationID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
			}
			return true, nil
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, fmt.Sprintf("load operation %d: %v", req.OperationID, err), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}
	if slices.Contains(validTerminalExecStates, op.ExecutionState) {
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}
	if op.ExecutionState == ExecStateCancelRequested {
		var curAttempt OperationAttempt
		if err := db.WithContext(ctx).Where("id = ? AND operation_id = ?", req.AttemptID, req.OperationID).First(&curAttempt).Error; err == nil && curAttempt.SubmitState != AttemptSubmitPending {
			jobSvc := NewJobService(db, nil)
			if markErr := jobSvc.MarkJobOutcomeUnknown(ctx, req.OrganizationID, req.OperationID, req.AttemptID, "cancel requested after submit RPC was already initiated"); markErr != nil && !errors.Is(markErr, ErrConflict) && !errors.Is(markErr, ErrNotFound) {
				if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, markErr.Error(), 0); failErr != nil {
					return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
				}
				return false, fmt.Errorf("mark video operation %d outcome_unknown: %w", req.OperationID, markErr)
			}
			InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
			}
			return true, nil
		}
		if cancelErr := cancelAndReleaseVideoOperation(ctx, db, op, req.AttemptID, "cancelled_before_submit"); cancelErr != nil && !errors.Is(cancelErr, ErrConflict) && !errors.Is(cancelErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, cancelErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("cancel operation %d before submit: %w", req.OperationID, cancelErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	admissionSvc := NewAdmissionService(db, nil)
	submitter := getDefaultVideoJobSubmitter()
	if submitter == nil {
		if failOpErr := admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
			OrganizationID: req.OrganizationID,
			OperationID:    req.OperationID,
			AttemptID:      req.AttemptID,
			SubmitState:    AttemptSubmitFailed,
			ErrorCode:      ErrorCode(ErrMaaSUnavailable),
			ErrorMessage:   "video job submitter is not configured",
			ReleaseReason:  "video_job_submitter_unconfigured",
		}); failOpErr != nil && !errors.Is(failOpErr, ErrConflict) && !errors.Is(failOpErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, failOpErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("fail and release video operation %d without submitter: %w", req.OperationID, failOpErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	// Durable submit-before-RPC fence: atomically claim pending -> submitting BEFORE invoking
	// the upstream provider so a crash/lease-loss retry never triggers a blind duplicate submit.
	claimNow := time.Now().UTC().Unix()
	claimRes := db.WithContext(ctx).Model(&OperationAttempt{}).
		Where("id = ? AND operation_id = ? AND submit_state = ?", req.AttemptID, req.OperationID, AttemptSubmitPending).
		Updates(map[string]any{
			"submit_state": AttemptSubmitSubmitting,
			"updated_at":   claimNow,
		})
	if claimRes.Error != nil {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, fmt.Sprintf("claim attempt %d for submit: %v", req.AttemptID, claimRes.Error), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}
	if claimRes.RowsAffected == 0 {
		jobSvc := NewJobService(db, nil)
		if markErr := jobSvc.MarkJobOutcomeUnknown(ctx, req.OrganizationID, req.OperationID, req.AttemptID, "submit attempt already in progress or submitted on prior worker; refusing blind duplicate retry"); markErr != nil && !errors.Is(markErr, ErrConflict) && !errors.Is(markErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, markErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("mark video operation %d outcome_unknown on duplicate submit guard: %w", req.OperationID, markErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	res, submitErr := submitter(ctx, req)
	if submitErr != nil {
		// Section 4.2: uncertain timeout/network errors MUST transition to outcome_unknown
		// while preserving the fund reservation — NEVER blind retry!
		if errors.Is(submitErr, ErrMaaSUnavailable) {
			jobSvc := NewJobService(db, nil)
			if markErr := jobSvc.MarkJobOutcomeUnknown(ctx, req.OrganizationID, req.OperationID, req.AttemptID, submitErr.Error()); markErr != nil && !errors.Is(markErr, ErrConflict) && !errors.Is(markErr, ErrNotFound) {
				if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, markErr.Error(), 0); failErr != nil {
					return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
				}
				return false, fmt.Errorf("mark video operation %d outcome_unknown: %w", req.OperationID, markErr)
			}
			InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
			}
			return true, nil
		}

		// Permanent 4xx / invalid input error: fail and release reservation cleanly.
		if failOpErr := admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
			OrganizationID: req.OrganizationID,
			OperationID:    req.OperationID,
			AttemptID:      req.AttemptID,
			SubmitState:    AttemptSubmitFailed,
			ErrorCode:      ErrorCode(submitErr),
			ErrorMessage:   submitErr.Error(),
			ReleaseReason:  "video_job_submit_failed",
		}); failOpErr != nil && !errors.Is(failOpErr, ErrConflict) && !errors.Is(failOpErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, failOpErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("fail and release video operation %d: %w", req.OperationID, failOpErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	if res == nil {
		if failOpErr := admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
			OrganizationID: req.OrganizationID,
			OperationID:    req.OperationID,
			AttemptID:      req.AttemptID,
			SubmitState:    AttemptSubmitFailed,
			ErrorCode:      ErrorCode(ErrInvalidInput),
			ErrorMessage:   "video job submitter returned nil result",
			ReleaseReason:  "video_job_submit_nil_result",
		}); failOpErr != nil && !errors.Is(failOpErr, ErrConflict) && !errors.Is(failOpErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, failOpErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("fail and release video operation %d: %w", req.OperationID, failOpErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	status := normalizeVideoProviderStatus(res.Status)
	switch status {
	case ExecStateSucceeded:
		jobSvc := NewJobService(db, nil)
		_, settleErr := jobSvc.SettleVideoOperation(ctx, SettleVideoInput{
			OrganizationID:        req.OrganizationID,
			OperationID:           req.OperationID,
			AttemptID:             req.AttemptID,
			ProviderRequestID:     res.ProviderRequestID,
			HTTPStatus:            res.HTTPStatus,
			LatencyMs:             res.LatencyMs,
			ActualDurationSeconds: res.ActualDurationSeconds,
			OutputURLs:            res.OutputURLs,
			Body:                  []byte(req.RequestBody),
		})
		if settleErr != nil && !errors.Is(settleErr, ErrConflict) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, settleErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("settle video operation %d: %w", req.OperationID, settleErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)

	case ExecStateQueued, ExecStateRunning:
		if strings.TrimSpace(res.ProviderTaskID) == "" {
			jobSvc := NewJobService(db, nil)
			if markErr := jobSvc.MarkJobOutcomeUnknown(ctx, req.OrganizationID, req.OperationID, req.AttemptID, fmt.Sprintf("video job submit returned %s without provider_task_id", status)); markErr != nil && !errors.Is(markErr, ErrConflict) && !errors.Is(markErr, ErrNotFound) {
				if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, markErr.Error(), 0); failErr != nil {
					return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
				}
				return false, fmt.Errorf("mark video operation %d outcome_unknown for empty provider_task_id: %w", req.OperationID, markErr)
			}
			InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
			break
		}
		now := time.Now().UTC().Unix()
		if err := markVideoAttemptSubmitted(ctx, db, req.OrganizationID, req.OperationID, req.AttemptID, status, res, now); err != nil && !errors.Is(err, ErrConflict) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, err.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("mark video operation %d submitted: %w", req.OperationID, err)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)

	case ExecStateCancelled:
		if cancelErr := cancelAndReleaseVideoOperation(ctx, db, op, req.AttemptID, "provider_cancelled_on_submit"); cancelErr != nil && !errors.Is(cancelErr, ErrConflict) && !errors.Is(cancelErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, cancelErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("cancel video operation %d: %w", req.OperationID, cancelErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)

	default:
		if failOpErr := admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
			OrganizationID:    req.OrganizationID,
			OperationID:       req.OperationID,
			AttemptID:         req.AttemptID,
			SubmitState:       AttemptSubmitFailed,
			ProviderRequestID: res.ProviderRequestID,
			ProviderTaskID:    res.ProviderTaskID,
			HTTPStatus:        res.HTTPStatus,
			LatencyMs:         res.LatencyMs,
			ErrorCode:         "upstream_failed",
			ErrorMessage:      fmt.Sprintf("video job submit returned status %q", res.Status),
			ReleaseReason:     "video_job_submit_provider_failed",
		}); failOpErr != nil && !errors.Is(failOpErr, ErrConflict) && !errors.Is(failOpErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, failOpErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("fail and release video operation %d: %w", req.OperationID, failOpErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
	}

	if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
		return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
	}
	return true, nil
}

func markVideoAttemptSubmitted(ctx context.Context, db *gorm.DB, orgID, opID, attemptID int64, execState string, res *VideoJobSubmitResult, now int64) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lockedOp Operation
		if err := lockForUpdate(tx).Where("id = ? AND organization_id = ?", opID, orgID).First(&lockedOp).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: lock video operation %d: %v", ErrMaaSUnavailable, opID, err)
		}
		if slices.Contains(validTerminalExecStates, lockedOp.ExecutionState) {
			return fmt.Errorf("%w: operation %d already terminal %s", ErrConflict, opID, lockedOp.ExecutionState)
		}

		// Preserve cancel_requested if a cancellation arrived while submit was in flight.
		if lockedOp.ExecutionState != ExecStateCancelRequested && lockedOp.ExecutionState != execState {
			opRes := tx.Model(&Operation{}).
				Where("id = ? AND version = ?", lockedOp.ID, lockedOp.Version).
				Updates(map[string]any{
					"execution_state": execState,
					"version":         lockedOp.Version + 1,
					"updated_at":      now,
				})
			if opRes.Error != nil {
				return fmt.Errorf("%w: update video operation state: %v", ErrMaaSUnavailable, opRes.Error)
			}
			if opRes.RowsAffected == 0 {
				return ErrVersionConflict
			}
		}

		var lockedAttempt OperationAttempt
		if err := lockForUpdate(tx).Where("id = ? AND operation_id = ?", attemptID, opID).First(&lockedAttempt).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: lock video attempt %d: %v", ErrMaaSUnavailable, attemptID, err)
		}
		updates := map[string]any{
			"provider_task_id": strings.TrimSpace(res.ProviderTaskID),
			"submit_state":     AttemptSubmitSubmitted,
			"http_status":      res.HTTPStatus,
			"next_run_at":      now + videoInitialPollDelaySeconds,
			"lease_version":    lockedAttempt.LeaseVersion + 1,
			"updated_at":       now,
		}
		if reqID := strings.TrimSpace(res.ProviderRequestID); reqID != "" {
			updates["provider_request_id"] = reqID
		}
		attRes := tx.Model(&OperationAttempt{}).
			Where("id = ? AND lease_version = ?", lockedAttempt.ID, lockedAttempt.LeaseVersion).
			Updates(updates)
		if attRes.Error != nil {
			return fmt.Errorf("%w: update video attempt %d: %v", ErrMaaSUnavailable, attemptID, attRes.Error)
		}
		if attRes.RowsAffected == 0 {
			return ErrVersionConflict
		}
		return nil
	})
}

func handleVideoJobCancelOutboxEvent(ctx context.Context, db *gorm.DB, outboxSvc *OutboxService, evt OutboxEvent) (bool, error) {
	var req VideoJobCancelRequest
	if err := common.UnmarshalJsonStr(evt.Payload, &req); err != nil || req.OperationID <= 0 || req.OrganizationID <= 0 {
		reason := "invalid video job cancel payload: missing operation_id or organization_id"
		if err != nil {
			reason = fmt.Sprintf("invalid video job cancel payload: %v", err)
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, reason, 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	var op Operation
	if err := db.WithContext(ctx).Where("id = ? AND organization_id = ?", req.OperationID, req.OrganizationID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
			}
			return true, nil
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, fmt.Sprintf("load operation %d: %v", req.OperationID, err), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}
	if slices.Contains(validTerminalExecStates, op.ExecutionState) {
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	var attempt OperationAttempt
	attemptLoaded := false
	if req.AttemptID > 0 {
		if err := db.WithContext(ctx).Where("id = ? AND operation_id = ?", req.AttemptID, op.ID).First(&attempt).Error; err == nil {
			attemptLoaded = true
		}
	} else {
		if err := db.WithContext(ctx).Where("operation_id = ?", op.ID).Order("attempt_no DESC").First(&attempt).Error; err == nil {
			attemptLoaded = true
		}
	}
	if attemptLoaded {
		req.AttemptID = attempt.ID
		if strings.TrimSpace(req.ProviderTaskID) == "" {
			req.ProviderTaskID = strings.TrimSpace(attempt.ProviderTaskID)
		}
		if req.ChannelID <= 0 {
			req.ChannelID = attempt.ChannelID
		}
		if req.BindingID <= 0 {
			req.BindingID = attempt.BindingID
		}
	}

	// Only cancel-and-release immediately when provider_task_id is empty AND submit_state is strictly pending.
	// If submit_state is submitting, a submit RPC is in flight — return retryable backoff instead of refunding.
	if strings.TrimSpace(req.ProviderTaskID) == "" {
		if attemptLoaded && attempt.SubmitState == AttemptSubmitSubmitting {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, "video job submit RPC is in flight; retrying cancellation after submit settles", 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, nil
		}
		if attemptLoaded && attempt.SubmitState == AttemptSubmitPending {
			if cancelErr := cancelAndReleaseVideoOperation(ctx, db, op, req.AttemptID, req.Reason); cancelErr != nil && !errors.Is(cancelErr, ErrConflict) && !errors.Is(cancelErr, ErrNotFound) {
				if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, cancelErr.Error(), 0); failErr != nil {
					return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
				}
				return false, fmt.Errorf("cancel unsubmitted video operation %d: %w", op.ID, cancelErr)
			}
			InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
			}
			return true, nil
		}
		jobSvc := NewJobService(db, nil)
		if markErr := jobSvc.MarkJobOutcomeUnknown(ctx, op.OrganizationID, op.ID, req.AttemptID, "cannot cancel video job without provider_task_id in non-pending submit state"); markErr != nil && !errors.Is(markErr, ErrConflict) && !errors.Is(markErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, markErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("mark video operation %d outcome_unknown on cancel without task id: %w", op.ID, markErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	canceller := getDefaultVideoJobCanceller()
	if canceller == nil {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, "video job canceller is not configured", 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	res, cancelErr := canceller(ctx, req)
	if cancelErr != nil {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, cancelErr.Error(), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}
	if res == nil {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, "video job canceller returned nil result", 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	if res.AlreadySucceeded {
		jobSvc := NewJobService(db, nil)
		_, settleErr := jobSvc.SettleVideoOperation(ctx, SettleVideoInput{
			OrganizationID:        op.OrganizationID,
			OperationID:           op.ID,
			AttemptID:             req.AttemptID,
			HTTPStatus:            res.HTTPStatus,
			LatencyMs:             res.LatencyMs,
			ActualDurationSeconds: res.ActualDurationSeconds,
			OutputURLs:            res.OutputURLs,
			Body:                  jobSvc.loadOriginalJobRequestBody(ctx, db, op.ID),
		})
		if settleErr != nil && !errors.Is(settleErr, ErrConflict) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, settleErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("settle late-completed video operation %d: %w", op.ID, settleErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	if res.ConfirmedCancelled {
		if releaseErr := cancelAndReleaseVideoOperation(ctx, db, op, req.AttemptID, req.Reason); releaseErr != nil && !errors.Is(releaseErr, ErrConflict) && !errors.Is(releaseErr, ErrNotFound) {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, releaseErr.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("release cancelled video operation %d: %w", op.ID, releaseErr)
		}
		InvalidateJobStatusCache(ctx, op.OrganizationID, op.ProjectID, op.PublicID)
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	// Cancellation was not yet confirmed by the provider; retry with backoff.
	if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, "provider has not confirmed cancellation yet", 0); failErr != nil {
		return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
	}
	return false, nil
}

func cancelAndReleaseVideoOperation(ctx context.Context, db *gorm.DB, op Operation, attemptID int64, reason string) error {
	releaseReason := strings.TrimSpace(reason)
	if releaseReason == "" {
		releaseReason = "video_job_cancelled"
	}

	ledgerSvc := NewLedgerService(db, nil)
	now := time.Now().UTC().Unix()
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Global lock order: BillingAccount -> FundReservation -> BudgetPeriod -> Operation.
		if _, err := ledgerSvc.releaseReservationOrExpiredTx(tx, ReleaseReservationInput{
			BusinessKey:    fmt.Sprintf("release:op:%d", op.ID),
			OrganizationID: op.OrganizationID,
			OperationID:    op.ID,
			Reason:         releaseReason,
		}); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}

		var lockedOp Operation
		if err := lockForUpdate(tx).Where("id = ? AND organization_id = ?", op.ID, op.OrganizationID).First(&lockedOp).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: lock operation %d for cancel release: %v", ErrMaaSUnavailable, op.ID, err)
		}
		if slices.Contains(validTerminalExecStates, lockedOp.ExecutionState) {
			if lockedOp.ExecutionState == ExecStateCancelled {
				return nil
			}
			return fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, lockedOp.ID, lockedOp.ExecutionState)
		}
		opRes := tx.Model(&Operation{}).
			Where("id = ? AND version = ?", lockedOp.ID, lockedOp.Version).
			Updates(map[string]any{
				"execution_state": ExecStateCancelled,
				"funding_state":   FundingStateReleased,
				"error_code":      "cancelled",
				"version":         lockedOp.Version + 1,
				"updated_at":      now,
			})
		if opRes.Error != nil {
			return fmt.Errorf("%w: mark operation %d cancelled: %v", ErrMaaSUnavailable, lockedOp.ID, opRes.Error)
		}
		if opRes.RowsAffected == 0 {
			return ErrVersionConflict
		}

		if attemptID > 0 {
			var lockedAttempt OperationAttempt
			if err := lockForUpdate(tx).Where("id = ? AND operation_id = ?", attemptID, lockedOp.ID).First(&lockedAttempt).Error; err == nil {
				attUpdates := map[string]any{
					"next_run_at":   int64(0),
					"lease_version": lockedAttempt.LeaseVersion + 1,
					"updated_at":    now,
				}
				if lockedAttempt.SubmitState != AttemptSubmitSucceeded && lockedAttempt.SubmitState != AttemptSubmitFailed {
					attUpdates["submit_state"] = AttemptSubmitFailed
					attUpdates["error_message"] = releaseReason
				}
				_ = tx.Model(&OperationAttempt{}).
					Where("id = ? AND lease_version = ?", lockedAttempt.ID, lockedAttempt.LeaseVersion).
					Updates(attUpdates).Error
			}
		}
		return nil
	})
}

type claimedVideoPollItem struct {
	op      Operation
	attempt OperationAttempt
}

// RunVideoPollTick claims due queued/running/cancel_requested video attempts whose
// next_run_at <= now with a lease, polls the upstream provider via the registered
// VideoJobPoller, advances state cleanly, and invalidates JobStatusCache on every state change.
func RunVideoPollTick(ctx context.Context, db *gorm.DB, limit int) (int, error) {
	if db == nil {
		return 0, ErrMaaSUnavailable
	}
	poller := getDefaultVideoJobPoller()
	if poller == nil {
		return 0, nil
	}
	if limit <= 0 {
		limit = DefaultBackgroundWorkerConfig().BatchLimit
	}

	now := time.Now().UTC().Unix()
	var claimed []claimedVideoPollItem

	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var candidates []OperationAttempt
		if err := tx.Where("submit_state = ? AND provider_task_id <> '' AND next_run_at > 0 AND next_run_at <= ?", AttemptSubmitSubmitted, now).
			Order("next_run_at ASC, id ASC").
			Limit(limit).
			Find(&candidates).Error; err != nil {
			return fmt.Errorf("%w: query due video attempts: %v", ErrMaaSUnavailable, err)
		}
		for _, cand := range candidates {
			var op Operation
			if err := tx.Where("id = ?", cand.OperationID).First(&op).Error; err != nil {
				continue
			}
			if op.OperationType != OperationVideoGenerate {
				continue
			}
			if op.ExecutionState != ExecStateQueued &&
				op.ExecutionState != ExecStateRunning &&
				op.ExecutionState != ExecStateCancelRequested {
				// Operation already reached terminal state; stop scheduling this attempt.
				_ = tx.Model(&OperationAttempt{}).
					Where("id = ? AND lease_version = ?", cand.ID, cand.LeaseVersion).
					Updates(map[string]any{
						"next_run_at":   int64(0),
						"lease_version": cand.LeaseVersion + 1,
						"updated_at":    now,
					}).Error
				continue
			}

			nextLeaseVersion := cand.LeaseVersion + 1
			leaseUntil := now + int64(videoPollLease.Seconds())
			res := tx.Model(&OperationAttempt{}).
				Where("id = ? AND lease_version = ? AND next_run_at <= ?", cand.ID, cand.LeaseVersion, now).
				Updates(map[string]any{
					"lease_version": nextLeaseVersion,
					"next_run_at":   leaseUntil,
					"updated_at":    now,
				})
			if res.Error != nil {
				return fmt.Errorf("%w: claim video attempt %d: %v", ErrMaaSUnavailable, cand.ID, res.Error)
			}
			if res.RowsAffected == 1 {
				cand.LeaseVersion = nextLeaseVersion
				cand.NextRunAt = leaseUntil
				claimed = append(claimed, claimedVideoPollItem{op: op, attempt: cand})
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}

	processed := 0
	var errs []error
	admissionSvc := NewAdmissionService(db, nil)
	jobSvc := NewJobService(db, nil)

	for _, item := range claimed {
		pollNow := time.Now().UTC().Unix()
		if item.op.CreatedAt > 0 && pollNow-item.op.CreatedAt > int64(maxVideoPollAge.Seconds()) {
			if markErr := jobSvc.MarkJobOutcomeUnknown(ctx, item.op.OrganizationID, item.op.ID, item.attempt.ID, fmt.Sprintf("video job exceeded max poll age (%s)", maxVideoPollAge)); markErr != nil && !errors.Is(markErr, ErrConflict) && !errors.Is(markErr, ErrNotFound) {
				errs = append(errs, fmt.Errorf("escalate aged video operation %d to outcome_unknown: %w", item.op.ID, markErr))
				_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, pollNow+videoPollBackoffSeconds, pollNow)
				continue
			}
			_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, 0, pollNow)
			InvalidateJobStatusCache(ctx, item.op.OrganizationID, item.op.ProjectID, item.op.PublicID)
			processed++
			continue
		}

		res, pollErr := poller(ctx, VideoJobPollRequest{
			OperationID:    item.op.ID,
			AttemptID:      item.attempt.ID,
			OrganizationID: item.op.OrganizationID,
			ProjectID:      item.op.ProjectID,
			BindingID:      item.attempt.BindingID,
			ChannelID:      item.attempt.ChannelID,
			ProviderTaskID: item.attempt.ProviderTaskID,
		})
		pollNow = time.Now().UTC().Unix()
		if pollErr != nil || res == nil {
			if pollErr != nil && (errors.Is(pollErr, ErrInvalidInput) || errors.Is(pollErr, ErrNotFound)) {
				if markErr := jobSvc.MarkJobOutcomeUnknown(ctx, item.op.OrganizationID, item.op.ID, item.attempt.ID, fmt.Sprintf("permanent video poll error: %v", pollErr)); markErr != nil && !errors.Is(markErr, ErrConflict) && !errors.Is(markErr, ErrNotFound) {
					errs = append(errs, fmt.Errorf("escalate permanent poll error for video operation %d: %w", item.op.ID, markErr))
					_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, pollNow+videoPollBackoffSeconds, pollNow)
					continue
				}
				_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, 0, pollNow)
				InvalidateJobStatusCache(ctx, item.op.OrganizationID, item.op.ProjectID, item.op.PublicID)
				processed++
				continue
			}
			if pollErr == nil {
				pollErr = fmt.Errorf("%w: video job poller returned nil result", ErrMaaSUnavailable)
			}
			errs = append(errs, fmt.Errorf("poll video operation %d attempt %d: %w", item.op.ID, item.attempt.ID, pollErr))
			_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, pollNow+videoPollBackoffSeconds, pollNow)
			continue
		}

		status := normalizeVideoProviderStatus(res.Status)
		switch status {
		case ExecStateSucceeded:
			_, settleErr := jobSvc.SettleVideoOperation(ctx, SettleVideoInput{
				OrganizationID:        item.op.OrganizationID,
				OperationID:           item.op.ID,
				AttemptID:             item.attempt.ID,
				HTTPStatus:            res.HTTPStatus,
				LatencyMs:             res.LatencyMs,
				ActualDurationSeconds: res.ActualDurationSeconds,
				OutputURLs:            res.OutputURLs,
				Body:                  jobSvc.loadOriginalJobRequestBody(ctx, db, item.op.ID),
			})
			if settleErr != nil && !errors.Is(settleErr, ErrConflict) {
				errs = append(errs, fmt.Errorf("settle polled video operation %d: %w", item.op.ID, settleErr))
				_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, pollNow+videoPollBackoffSeconds, pollNow)
				continue
			}
			_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, 0, pollNow)
			InvalidateJobStatusCache(ctx, item.op.OrganizationID, item.op.ProjectID, item.op.PublicID)
			processed++

		case ExecStateFailed:
			errCode := strings.TrimSpace(res.ErrorCode)
			if errCode == "" {
				errCode = "upstream_failed"
			}
			errMsg := strings.TrimSpace(res.ErrorMessage)
			if errMsg == "" {
				errMsg = "upstream video generation failed"
			}
			if failErr := admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
				OrganizationID: item.op.OrganizationID,
				OperationID:    item.op.ID,
				AttemptID:      item.attempt.ID,
				SubmitState:    AttemptSubmitFailed,
				ProviderTaskID: item.attempt.ProviderTaskID,
				HTTPStatus:     res.HTTPStatus,
				LatencyMs:      res.LatencyMs,
				ErrorCode:      errCode,
				ErrorMessage:   errMsg,
				ReleaseReason:  "video_job_provider_failed",
			}); failErr != nil && !errors.Is(failErr, ErrConflict) && !errors.Is(failErr, ErrNotFound) {
				errs = append(errs, fmt.Errorf("fail polled video operation %d: %w", item.op.ID, failErr))
				_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, pollNow+videoPollBackoffSeconds, pollNow)
				continue
			}
			_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, 0, pollNow)
			InvalidateJobStatusCache(ctx, item.op.OrganizationID, item.op.ProjectID, item.op.PublicID)
			processed++

		case ExecStateCancelled:
			if cancelErr := cancelAndReleaseVideoOperation(ctx, db, item.op, item.attempt.ID, res.ErrorMessage); cancelErr != nil && !errors.Is(cancelErr, ErrConflict) && !errors.Is(cancelErr, ErrNotFound) {
				errs = append(errs, fmt.Errorf("cancel polled video operation %d: %w", item.op.ID, cancelErr))
				_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, pollNow+videoPollBackoffSeconds, pollNow)
				continue
			}
			InvalidateJobStatusCache(ctx, item.op.OrganizationID, item.op.ProjectID, item.op.PublicID)
			processed++

		case ExecStateQueued, ExecStateRunning:
			stateChanged, advErr := advanceInFlightVideoOperation(ctx, db, item.op.ID, item.op.OrganizationID, item.attempt.ID, item.attempt.LeaseVersion, status, pollNow+videoPollRescheduleSeconds, pollNow)
			if advErr != nil && !errors.Is(advErr, ErrConflict) {
				errs = append(errs, fmt.Errorf("advance polled video operation %d: %w", item.op.ID, advErr))
				continue
			}
			if stateChanged {
				InvalidateJobStatusCache(ctx, item.op.OrganizationID, item.op.ProjectID, item.op.PublicID)
			}
			processed++

		default:
			_ = rescheduleVideoAttemptPoll(ctx, db, item.attempt.ID, item.attempt.LeaseVersion, pollNow+videoPollBackoffSeconds, pollNow)
			processed++
		}
	}

	return processed, errors.Join(errs...)
}

func rescheduleVideoAttemptPoll(ctx context.Context, db *gorm.DB, attemptID, expectedLeaseVersion, nextRunAt, now int64) error {
	return db.WithContext(ctx).Model(&OperationAttempt{}).
		Where("id = ? AND lease_version = ?", attemptID, expectedLeaseVersion).
		Updates(map[string]any{
			"next_run_at":   nextRunAt,
			"lease_version": expectedLeaseVersion + 1,
			"updated_at":    now,
		}).Error
}

func advanceInFlightVideoOperation(ctx context.Context, db *gorm.DB, opID, orgID, attemptID, expectedLeaseVersion int64, nextExecState string, nextRunAt, now int64) (bool, error) {
	stateChanged := false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lockedOp Operation
		if err := lockForUpdate(tx).Where("id = ? AND organization_id = ?", opID, orgID).First(&lockedOp).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: lock video operation %d: %v", ErrMaaSUnavailable, opID, err)
		}
		if slices.Contains(validTerminalExecStates, lockedOp.ExecutionState) {
			nextRunAt = 0
		} else if lockedOp.ExecutionState != ExecStateCancelRequested && lockedOp.ExecutionState != nextExecState {
			opRes := tx.Model(&Operation{}).
				Where("id = ? AND version = ?", lockedOp.ID, lockedOp.Version).
				Updates(map[string]any{
					"execution_state": nextExecState,
					"version":         lockedOp.Version + 1,
					"updated_at":      now,
				})
			if opRes.Error != nil {
				return fmt.Errorf("%w: update video operation state: %v", ErrMaaSUnavailable, opRes.Error)
			}
			if opRes.RowsAffected == 0 {
				return ErrVersionConflict
			}
			stateChanged = true
		}

		attRes := tx.Model(&OperationAttempt{}).
			Where("id = ? AND lease_version = ?", attemptID, expectedLeaseVersion).
			Updates(map[string]any{
				"next_run_at":   nextRunAt,
				"lease_version": expectedLeaseVersion + 1,
				"updated_at":    now,
			})
		if attRes.Error != nil {
			return fmt.Errorf("%w: reschedule video attempt %d: %v", ErrMaaSUnavailable, attemptID, attRes.Error)
		}
		return nil
	})
	return stateChanged, err
}

func handleAssetTransferOutboxEvent(ctx context.Context, db *gorm.DB, outboxSvc *OutboxService, evt OutboxEvent) (bool, error) {
	var payload assetTransferOutboxPayload
	if err := common.UnmarshalJsonStr(evt.Payload, &payload); err != nil || payload.AssetID <= 0 {
		reason := "invalid asset transfer payload: missing asset_id"
		if err != nil {
			reason = fmt.Sprintf("invalid asset transfer payload: %v", err)
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, reason, 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	var asset Asset
	if err := db.WithContext(ctx).Where("id = ?", payload.AssetID).First(&asset).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
			}
			return true, nil
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, fmt.Sprintf("load asset %d: %v", payload.AssetID, err), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	now := time.Now().UTC().Unix()
	if asset.DeliveryState == DeliveryStateReady || asset.DeliveryState == DeliveryStateDeleted || asset.DeliveryState == DeliveryStateExpired {
		if payload.OperationID > 0 {
			var updatedOp *Operation
			if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var recomputeErr error
				updatedOp, recomputeErr = recomputeOperationDeliveryStateTx(tx, payload.OperationID, now)
				return recomputeErr
			}); err != nil {
				if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, err.Error(), 0); failErr != nil {
					return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
				}
				return false, fmt.Errorf("recompute operation %d delivery state: %w", payload.OperationID, err)
			}
			if updatedOp != nil {
				InvalidateJobStatusCache(ctx, updatedOp.OrganizationID, updatedOp.ProjectID, updatedOp.PublicID)
			}
		}
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	originalURL := strings.TrimSpace(payload.OriginalURL)
	if originalURL == "" {
		originalURL = strings.TrimSpace(asset.OriginalURL)
	}
	if originalURL == "" || !isExternalAssetFetchEnabled() {
		if err := markAssetTransferFailed(ctx, db, asset.ID, payload.OperationID, now); err != nil {
			if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, err.Error(), 0); failErr != nil {
				return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
			}
			return false, fmt.Errorf("mark asset %d transfer_failed: %w", asset.ID, err)
		}
		if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
			return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
		}
		return true, nil
	}

	storage := DefaultAssetStorage()
	storageKey := strings.TrimSpace(asset.StorageKey)
	if storageKey == "" {
		storageKey = fmt.Sprintf("org_%d/prj_%d/%s", asset.OrganizationID, asset.ProjectID, asset.PublicID)
	}

	res, transferErr := TransferExternalURL(ctx, storage, storageKey, originalURL, DefaultMaxAssetBytes)
	if transferErr != nil {
		retryable := errors.Is(transferErr, ErrMaaSUnavailable)
		nonRetryable := !retryable && (errors.Is(transferErr, ErrForbidden) || errors.Is(transferErr, ErrInvalidInput))
		exhausted := evt.MaxAttempts > 0 && evt.Attempts >= evt.MaxAttempts
		if nonRetryable || exhausted {
			if markErr := markAssetTransferFailed(ctx, db, asset.ID, payload.OperationID, now); markErr != nil {
				if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, markErr.Error(), 0); failErr != nil {
					return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
				}
				return false, fmt.Errorf("mark asset %d transfer_failed: %w", asset.ID, markErr)
			}
		}
		if nonRetryable {
			if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
				return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
			}
			return true, nil
		}
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, transferErr.Error(), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	var updatedOp *Operation
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lockedAsset Asset
		if err := lockForUpdate(tx).Where("id = ?", asset.ID).First(&lockedAsset).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return fmt.Errorf("%w: lock asset %d: %v", ErrMaaSUnavailable, asset.ID, err)
		}
		if lockedAsset.DeliveryState == DeliveryStateDeleted || lockedAsset.DeliveryState == DeliveryStateExpired {
			return nil
		}
		updateRes := tx.Model(&Asset{}).
			Where("id = ? AND version = ?", lockedAsset.ID, lockedAsset.Version).
			Updates(map[string]any{
				"storage_backend":  storage.BackendName(),
				"storage_key":      storageKey,
				"size_bytes":       res.SizeBytes,
				"sha256":           res.SHA256,
				"mime_type":        res.MimeType,
				"validation_state": AssetValidationValidated,
				"delivery_state":   DeliveryStateReady,
				"version":          lockedAsset.Version + 1,
				"updated_at":       now,
			})
		if updateRes.Error != nil {
			return fmt.Errorf("%w: mark asset ready: %v", ErrMaaSUnavailable, updateRes.Error)
		}
		if updateRes.RowsAffected == 0 {
			return ErrVersionConflict
		}
		if payload.OperationID > 0 {
			var recomputeErr error
			updatedOp, recomputeErr = recomputeOperationDeliveryStateTx(tx, payload.OperationID, now)
			return recomputeErr
		}
		return nil
	}); err != nil {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, err.Error(), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}
	if updatedOp != nil {
		InvalidateJobStatusCache(ctx, updatedOp.OrganizationID, updatedOp.ProjectID, updatedOp.PublicID)
	}

	if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
		return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
	}
	return true, nil
}

func markAssetTransferFailed(ctx context.Context, db *gorm.DB, assetID, opID, now int64) error {
	var updatedOp *Operation
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lockedAsset Asset
		if err := lockForUpdate(tx).Where("id = ?", assetID).First(&lockedAsset).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return fmt.Errorf("%w: lock asset %d for transfer_failed: %v", ErrMaaSUnavailable, assetID, err)
		}
		if lockedAsset.DeliveryState == DeliveryStatePending || lockedAsset.DeliveryState == DeliveryStateTransferring {
			updateRes := tx.Model(&Asset{}).
				Where("id = ? AND version = ?", lockedAsset.ID, lockedAsset.Version).
				Updates(map[string]any{
					"delivery_state": DeliveryStateTransferFailed,
					"version":        lockedAsset.Version + 1,
					"updated_at":     now,
				})
			if updateRes.Error != nil {
				return fmt.Errorf("%w: mark asset transfer_failed: %v", ErrMaaSUnavailable, updateRes.Error)
			}
			if updateRes.RowsAffected == 0 {
				return ErrVersionConflict
			}
		}
		if opID > 0 {
			var recomputeErr error
			updatedOp, recomputeErr = recomputeOperationDeliveryStateTx(tx, opID, now)
			return recomputeErr
		}
		return nil
	})
	if err == nil && updatedOp != nil {
		InvalidateJobStatusCache(ctx, updatedOp.OrganizationID, updatedOp.ProjectID, updatedOp.PublicID)
	}
	return err
}

func recomputeOperationDeliveryStateTx(tx *gorm.DB, opID, now int64) (*Operation, error) {
	var op Operation
	if err := lockForUpdate(tx).Where("id = ?", opID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: lock operation %d for delivery update: %v", ErrMaaSUnavailable, opID, err)
	}
	if op.DeliveryState != DeliveryStateTransferring && op.DeliveryState != DeliveryStatePending {
		return nil, nil
	}

	var links []OperationAsset
	if err := tx.Where("operation_id = ? AND role = ?", op.ID, OperationAssetRoleOutput).Find(&links).Error; err != nil {
		return nil, fmt.Errorf("%w: load operation output assets: %v", ErrMaaSUnavailable, err)
	}
	if len(links) == 0 {
		return nil, nil
	}

	seen := make(map[int64]struct{}, len(links))
	assetIDs := make([]int64, 0, len(links))
	for _, link := range links {
		if _, ok := seen[link.AssetID]; ok {
			continue
		}
		seen[link.AssetID] = struct{}{}
		assetIDs = append(assetIDs, link.AssetID)
	}

	hasInFlight := false
	hasFailed := false
	for start := 0; start < len(assetIDs); start += maxSQLInChunkSize {
		end := min(start+maxSQLInChunkSize, len(assetIDs))
		var assets []Asset
		if err := tx.Where("id IN ?", assetIDs[start:end]).Find(&assets).Error; err != nil {
			return nil, fmt.Errorf("%w: load output assets for operation %d: %v", ErrMaaSUnavailable, op.ID, err)
		}
		for _, a := range assets {
			switch a.DeliveryState {
			case DeliveryStatePending, DeliveryStateTransferring:
				hasInFlight = true
			case DeliveryStateTransferFailed:
				hasFailed = true
			}
		}
	}
	if hasInFlight {
		return nil, nil
	}

	nextState := DeliveryStateReady
	if hasFailed {
		nextState = DeliveryStateTransferFailed
	}
	updateRes := tx.Model(&Operation{}).
		Where("id = ? AND version = ?", op.ID, op.Version).
		Updates(map[string]any{
			"delivery_state": nextState,
			"version":        op.Version + 1,
			"updated_at":     now,
		})
	if updateRes.Error != nil {
		return nil, fmt.Errorf("%w: update operation delivery_state: %v", ErrMaaSUnavailable, updateRes.Error)
	}
	if updateRes.RowsAffected == 0 {
		return nil, ErrVersionConflict
	}
	return &op, nil
}

// RunWatchdogTick expires stale fund reservations, reconciles all billing accounts (logging any drift),
// and queries stuck payment events older than stuckThreshold (logging each stuck event).
func RunWatchdogTick(ctx context.Context, db *gorm.DB, stuckThreshold time.Duration, limit int) (*WatchdogTickReport, error) {
	if db == nil {
		return nil, ErrMaaSUnavailable
	}

	ledgerSvc := NewLedgerService(db, nil)
	outboxSvc := NewOutboxService(db)

	report := &WatchdogTickReport{
		DriftedAccounts:    []ReconciliationResult{},
		StuckPaymentEvents: []PaymentEvent{},
	}

	expired, expireErr := ledgerSvc.ExpireStaleReservations(ctx, limit)
	report.ExpiredReservations = expired

	recResults, recErr := ledgerSvc.RunReconciliationWatchdog(ctx)
	report.ReconciledAccounts = len(recResults)
	for _, res := range recResults {
		if res.Drifted {
			report.DriftedAccounts = append(report.DriftedAccounts, res)
			common.SysError(common.LogText(
				"maas reconciliation drift detected: account_id=%d org_id=%d avail_drift=%d reserved_drift=%d active_reserved_drift=%d frozen=%t",
				res.AccountID, res.OrganizationID, res.AvailableDrift, res.ReservedDrift, res.ActiveReservedDrift, res.AccountFrozen,
			))
		}
	}

	stuckEvents, stuckErr := outboxSvc.FindStuckPaymentEvents(ctx, stuckThreshold, limit)
	report.StuckPaymentEvents = stuckEvents
	for _, pe := range stuckEvents {
		common.SysError(common.LogText(
			"maas stuck payment event detected: id=%d provider=%s provider_event_id=%s org_id=%d created_at=%d",
			pe.ID, pe.Provider, pe.ProviderEventID, pe.OrganizationID, pe.CreatedAt,
		))
	}

	return report, errors.Join(expireErr, recErr, stuckErr)
}

// StartBackgroundWorkers spawns a single master-node goroutine running the MaaS outbox,
// reservation expiry, and reconciliation/stuck-payment watchdog tickers until ctx is cancelled.
func StartBackgroundWorkers(ctx context.Context, db *gorm.DB, cfg BackgroundWorkerConfig) {
	if db == nil {
		common.SysError(common.LogText("maas background workers not started: database is nil"))
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg = normalizeBackgroundWorkerConfig(cfg)

	go func() {
		outboxTicker := time.NewTicker(cfg.OutboxInterval)
		videoPollTicker := time.NewTicker(cfg.VideoPollInterval)
		reservationTicker := time.NewTicker(cfg.ReservationExpiryInterval)
		watchdogTicker := time.NewTicker(cfg.WatchdogInterval)
		defer outboxTicker.Stop()
		defer videoPollTicker.Stop()
		defer reservationTicker.Stop()
		defer watchdogTicker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-outboxTicker.C:
				runWorkerTickSafely("outbox", func() {
					if _, err := RunOutboxTick(ctx, db, cfg.BatchLimit); err != nil && !errors.Is(err, context.Canceled) {
						common.SysError(common.LogText("maas outbox worker tick failed: %v", err))
					}
				})
			case <-videoPollTicker.C:
				runWorkerTickSafely("video_poll", func() {
					if _, err := RunVideoPollTick(ctx, db, cfg.BatchLimit); err != nil && !errors.Is(err, context.Canceled) {
						common.SysError(common.LogText("maas video poll worker tick failed: %v", err))
					}
				})
			case <-reservationTicker.C:
				runWorkerTickSafely("reservation_expiry", func() {
					if _, err := NewLedgerService(db, nil).ExpireStaleReservations(ctx, cfg.BatchLimit); err != nil && !errors.Is(err, context.Canceled) {
						common.SysError(common.LogText("maas reservation expiry worker tick failed: %v", err))
					}
				})
			case <-watchdogTicker.C:
				runWorkerTickSafely("watchdog", func() {
					if _, err := RunWatchdogTick(ctx, db, cfg.StuckPaymentThreshold, cfg.BatchLimit); err != nil && !errors.Is(err, context.Canceled) {
						common.SysError(common.LogText("maas watchdog worker tick failed: %v", err))
					}
				})
			}
		}
	}()
}

func runWorkerTickSafely(name string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			common.SysError(common.LogText("maas background worker %s panic: %v", name, r))
		}
	}()
	fn()
}
