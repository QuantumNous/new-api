package maas

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

const (
	defaultOutboxClaimLimit = 20
	maxOutboxClaimLimit     = 500
	defaultOutboxLease      = 30 * time.Second
	defaultStuckPaymentAge  = 5 * time.Minute
	defaultStuckPayLimit    = 100
	maxOutboxErrorBytes     = 64*1024 - 1
)

// OutboxService manages transactional outbox lease claiming, CAS completion/retry/dead-letter
// transitions, manual dead-letter replay, and the stuck-payment watchdog query.
type OutboxService struct {
	db  *gorm.DB
	now func() int64
}

// NewOutboxService constructs an OutboxService backed by db.
func NewOutboxService(db *gorm.DB) *OutboxService {
	return &OutboxService{
		db:  db,
		now: func() int64 { return time.Now().Unix() },
	}
}

func (s *OutboxService) currentTime() int64 {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now().Unix()
}

func (s *OutboxService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// ClaimPendingOutboxEvents atomically claims due pending events or expired-lease processing events
// in a short transaction, bumping LeaseVersion and Attempts and extending NextRunAt by leaseDuration.
func (s *OutboxService) ClaimPendingOutboxEvents(ctx context.Context, limit int, leaseDuration time.Duration) ([]OutboxEvent, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	if limit <= 0 {
		limit = defaultOutboxClaimLimit
	}
	limit = min(limit, maxOutboxClaimLimit)

	if leaseDuration <= 0 {
		leaseDuration = defaultOutboxLease
	}

	now := s.currentTime()
	leaseSec := max(int64(leaseDuration.Seconds()), int64(1))
	leaseUntil := now + leaseSec

	claimed := make([]OutboxEvent, 0)
	err = db.Transaction(func(tx *gorm.DB) error {
		var candidates []OutboxEvent
		if err := lockForUpdate(tx).
			Where("(state = ? OR state = ?) AND next_run_at <= ?", OutboxStatePending, OutboxStateProcessing, now).
			Order("next_run_at ASC, id ASC").
			Limit(limit).
			Find(&candidates).Error; err != nil {
			return fmt.Errorf("%w: query due outbox events: %v", ErrMaaSUnavailable, err)
		}

		for _, evt := range candidates {
			nextLeaseVersion := evt.LeaseVersion + 1
			if evt.State == OutboxStateProcessing && evt.MaxAttempts > 0 && evt.Attempts >= evt.MaxAttempts {
				res := tx.Model(&OutboxEvent{}).
					Where("id = ? AND lease_version = ? AND state = ? AND next_run_at <= ?",
						evt.ID, evt.LeaseVersion, OutboxStateProcessing, now).
					Updates(map[string]any{
						"state":         OutboxStateDeadLetter,
						"lease_version": nextLeaseVersion,
						"last_error":    "lease expired after reaching max_attempts",
						"updated_at":    now,
					})
				if res.Error != nil {
					return fmt.Errorf("%w: dead-letter expired outbox event %d: %v", ErrMaaSUnavailable, evt.ID, res.Error)
				}
				continue
			}

			nextAttempts := evt.Attempts + 1
			res := tx.Model(&OutboxEvent{}).
				Where("id = ? AND lease_version = ? AND (state = ? OR state = ?) AND next_run_at <= ?",
					evt.ID, evt.LeaseVersion, OutboxStatePending, OutboxStateProcessing, now).
				Updates(map[string]any{
					"state":         OutboxStateProcessing,
					"lease_version": nextLeaseVersion,
					"attempts":      nextAttempts,
					"next_run_at":   leaseUntil,
					"updated_at":    now,
				})
			if res.Error != nil {
				return fmt.Errorf("%w: claim outbox event %d: %v", ErrMaaSUnavailable, evt.ID, res.Error)
			}
			if res.RowsAffected == 1 {
				evt.State = OutboxStateProcessing
				evt.LeaseVersion = nextLeaseVersion
				evt.Attempts = nextAttempts
				evt.NextRunAt = leaseUntil
				evt.UpdatedAt = now
				claimed = append(claimed, evt)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return claimed, nil
}

// MarkOutboxCompleted transitions a processing outbox event to completed using LeaseVersion CAS
// so stale workers cannot overwrite newer leases.
func (s *OutboxService) MarkOutboxCompleted(ctx context.Context, eventID, leaseVersion int64) error {
	db, err := s.requireDB(ctx)
	if err != nil {
		return err
	}
	if eventID <= 0 || leaseVersion <= 0 {
		return fmt.Errorf("%w: event_id and lease_version must be positive", ErrInvalidInput)
	}

	now := s.currentTime()
	res := db.Model(&OutboxEvent{}).
		Where("id = ? AND state = ? AND lease_version = ?", eventID, OutboxStateProcessing, leaseVersion).
		Updates(map[string]any{
			"state":         OutboxStateCompleted,
			"lease_version": leaseVersion + 1,
			"last_error":    "",
			"updated_at":    now,
		})
	if res.Error != nil {
		return fmt.Errorf("%w: mark outbox event completed: %v", ErrMaaSUnavailable, res.Error)
	}
	if res.RowsAffected == 1 {
		return nil
	}

	var existing OutboxEvent
	if err := db.Select("id").Where("id = ?", eventID).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("%w: verify outbox event %d: %v", ErrMaaSUnavailable, eventID, err)
	}
	return ErrVersionConflict
}

// MarkOutboxFailed records a processing failure with LeaseVersion CAS, scheduling a retry
// with backoff until MaxAttempts is reached, then transitioning to dead_letter.
func (s *OutboxService) MarkOutboxFailed(ctx context.Context, eventID, leaseVersion int64, errMsg string, retryDelay time.Duration) error {
	db, err := s.requireDB(ctx)
	if err != nil {
		return err
	}
	if eventID <= 0 || leaseVersion <= 0 {
		return fmt.Errorf("%w: event_id and lease_version must be positive", ErrInvalidInput)
	}
	if len(errMsg) > maxOutboxErrorBytes {
		end := maxOutboxErrorBytes
		for end > 0 && !utf8.RuneStart(errMsg[end]) {
			end--
		}
		errMsg = errMsg[:end]
	}

	now := s.currentTime()
	return db.Transaction(func(tx *gorm.DB) error {
		var evt OutboxEvent
		if err := lockForUpdate(tx).Where("id = ?", eventID).First(&evt).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load outbox event for failure: %v", ErrMaaSUnavailable, err)
		}
		if evt.State != OutboxStateProcessing || evt.LeaseVersion != leaseVersion {
			return ErrVersionConflict
		}

		nextState := OutboxStatePending
		nextRunAt := now
		if evt.Attempts >= evt.MaxAttempts {
			nextState = OutboxStateDeadLetter
		} else {
			delaySec := int64(retryDelay.Seconds())
			if delaySec <= 0 {
				shift := min(max(evt.Attempts-1, 0), 7)
				delaySec = min(int64(30)<<shift, int64(3600))
			}
			nextRunAt = now + delaySec
		}

		res := tx.Model(&OutboxEvent{}).
			Where("id = ? AND state = ? AND lease_version = ?", evt.ID, OutboxStateProcessing, leaseVersion).
			Updates(map[string]any{
				"state":         nextState,
				"next_run_at":   nextRunAt,
				"lease_version": leaseVersion + 1,
				"last_error":    errMsg,
				"updated_at":    now,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: mark outbox event failed: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}
		return nil
	})
}

// ReplayDeadLetterEvent manually resets a dead_letter outbox event back to pending
// with Attempts=0 and NextRunAt=now.
func (s *OutboxService) ReplayDeadLetterEvent(ctx context.Context, eventID int64) (*OutboxEvent, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if eventID <= 0 {
		return nil, fmt.Errorf("%w: event_id must be positive", ErrInvalidInput)
	}

	now := s.currentTime()
	var replayed OutboxEvent
	err = db.Transaction(func(tx *gorm.DB) error {
		var evt OutboxEvent
		if err := lockForUpdate(tx).Where("id = ?", eventID).First(&evt).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load dead-letter outbox event: %v", ErrMaaSUnavailable, err)
		}
		if evt.State != OutboxStateDeadLetter {
			return fmt.Errorf("%w: outbox event %d is in state %s, not dead_letter", ErrConflict, evt.ID, evt.State)
		}

		nextLeaseVersion := evt.LeaseVersion + 1
		res := tx.Model(&OutboxEvent{}).
			Where("id = ? AND state = ? AND lease_version = ?", evt.ID, OutboxStateDeadLetter, evt.LeaseVersion).
			Updates(map[string]any{
				"state":         OutboxStatePending,
				"attempts":      0,
				"next_run_at":   now,
				"lease_version": nextLeaseVersion,
				"last_error":    "",
				"updated_at":    now,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: replay dead-letter outbox event: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}

		evt.State = OutboxStatePending
		evt.Attempts = 0
		evt.NextRunAt = now
		evt.LeaseVersion = nextLeaseVersion
		evt.LastError = ""
		evt.UpdatedAt = now
		replayed = evt
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &replayed, nil
}

// FindStuckPaymentEvents queries PaymentEvent rows still in received state older than olderThan
// (default 5 minutes) for active gateway reconciliation.
func (s *OutboxService) FindStuckPaymentEvents(ctx context.Context, olderThan time.Duration, limit int) ([]PaymentEvent, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	if olderThan <= 0 {
		olderThan = defaultStuckPaymentAge
	}
	if limit <= 0 {
		limit = defaultStuckPayLimit
	}
	limit = min(limit, maxOutboxClaimLimit)

	cutoff := s.currentTime() - int64(olderThan.Seconds())
	var events []PaymentEvent
	if err := db.
		Where("state = ? AND created_at <= ?", PaymentEventStateReceived, cutoff).
		Order("created_at ASC, id ASC").
		Limit(limit).
		Find(&events).Error; err != nil {
		return nil, fmt.Errorf("%w: find stuck payment events: %v", ErrMaaSUnavailable, err)
	}
	if events == nil {
		events = []PaymentEvent{}
	}
	return events, nil
}
