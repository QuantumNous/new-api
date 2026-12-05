package maas

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	outboxEventTypeBillingSettled = "maas.billing.settled"
	outboxDestinationInternal     = "internal"
)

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
// and marks unknown or errored events as failed for backoff retry or dead-lettering.
func RunOutboxTick(ctx context.Context, db *gorm.DB, limit int) (int, error) {
	if db == nil {
		return 0, ErrMaaSUnavailable
	}

	outboxSvc := NewOutboxService(db)
	events, err := outboxSvc.ClaimPendingOutboxEvents(ctx, limit, defaultOutboxLease)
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

		reason := fmt.Sprintf("unsupported outbox event destination=%q type=%q", evt.Destination, evt.EventType)
		if failErr := outboxSvc.MarkOutboxFailed(ctx, evt.ID, evt.LeaseVersion, reason, 0); failErr != nil {
			errs = append(errs, fmt.Errorf("fail outbox event %d: %w", evt.ID, failErr))
		}
	}

	return processed, errors.Join(errs...)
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
