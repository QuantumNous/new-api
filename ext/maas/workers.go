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
	outboxDestinationInternal      = "internal"

	// workerOutboxLease grants enough time for external asset transfers and upstream image generation.
	workerOutboxLease = 90 * time.Second
)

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
	ReservationExpiryInterval time.Duration
	WatchdogInterval          time.Duration
	StuckPaymentThreshold     time.Duration
	BatchLimit                int
}

// DefaultBackgroundWorkerConfig returns the default production schedule for MaaS background workers.
func DefaultBackgroundWorkerConfig() BackgroundWorkerConfig {
	return BackgroundWorkerConfig{
		OutboxInterval:            30 * time.Second,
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
	return true, nil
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
			if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				return recomputeOperationDeliveryStateTx(tx, payload.OperationID, now)
			}); err != nil {
				if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, err.Error(), 0); failErr != nil {
					return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
				}
				return false, fmt.Errorf("recompute operation %d delivery state: %w", payload.OperationID, err)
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
			return recomputeOperationDeliveryStateTx(tx, payload.OperationID, now)
		}
		return nil
	}); err != nil {
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, err.Error(), 0); failErr != nil {
			return false, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr)
		}
		return false, nil
	}

	if completeErr := outboxSvc.MarkOutboxCompleted(ctx, evt.ID, evt.LeaseVersion); completeErr != nil {
		return false, fmt.Errorf("complete outbox event %d: %w", evt.ID, completeErr)
	}
	return true, nil
}

func markAssetTransferFailed(ctx context.Context, db *gorm.DB, assetID, opID, now int64) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
			return recomputeOperationDeliveryStateTx(tx, opID, now)
		}
		return nil
	})
}

func recomputeOperationDeliveryStateTx(tx *gorm.DB, opID, now int64) error {
	var op Operation
	if err := lockForUpdate(tx).Where("id = ?", opID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return fmt.Errorf("%w: lock operation %d for delivery update: %v", ErrMaaSUnavailable, opID, err)
	}
	if op.DeliveryState != DeliveryStateTransferring && op.DeliveryState != DeliveryStatePending {
		return nil
	}

	var links []OperationAsset
	if err := tx.Where("operation_id = ? AND role = ?", op.ID, OperationAssetRoleOutput).Find(&links).Error; err != nil {
		return fmt.Errorf("%w: load operation output assets: %v", ErrMaaSUnavailable, err)
	}
	if len(links) == 0 {
		return nil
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
			return fmt.Errorf("%w: load output assets for operation %d: %v", ErrMaaSUnavailable, op.ID, err)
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
		return nil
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
		return fmt.Errorf("%w: update operation delivery_state: %v", ErrMaaSUnavailable, updateRes.Error)
	}
	if updateRes.RowsAffected == 0 {
		return ErrVersionConflict
	}
	return nil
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
		reservationTicker := time.NewTicker(cfg.ReservationExpiryInterval)
		watchdogTicker := time.NewTicker(cfg.WatchdogInterval)
		defer outboxTicker.Stop()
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
