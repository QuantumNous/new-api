package maas

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"gorm.io/gorm"
)

const (
	defaultQoSWindow = time.Hour
	maxQoSWindow     = 24 * time.Hour
	maxQoSRows       = 50_000
)

// ModelQoSTelemetry exposes customer-facing availability and latency telemetry for a CatalogModel.
// STRICT ISOLATION: MUST NEVER include upstream provider names, channel IDs, binding IDs, or procurement costs.
type ModelQoSTelemetry struct {
	CatalogModelID   int64   `json:"catalog_model_id"`
	WindowSeconds    int64   `json:"window_seconds"`
	TotalRequests    int64   `json:"total_requests"`
	SucceededCount   int64   `json:"succeeded_count"`
	FailedCount      int64   `json:"failed_count"`
	AvailabilityRate float64 `json:"availability_rate"`
	ErrorRate        float64 `json:"error_rate"`
	TTFTP50Ms        int64   `json:"ttft_p50_ms"`
	TTFTP95Ms        int64   `json:"ttft_p95_ms"`
	LatencyP50Ms     int64   `json:"latency_p50_ms"`
	LatencyP95Ms     int64   `json:"latency_p95_ms"`
}

// QoSService computes customer-facing model availability and latency telemetry from maas_operations.
type QoSService struct {
	db  *gorm.DB
	now func() int64
}

// NewQoSService constructs a QoSService backed by db.
func NewQoSService(db *gorm.DB) *QoSService {
	return &QoSService{
		db:  db,
		now: func() int64 { return time.Now().Unix() },
	}
}

func (s *QoSService) currentTime() int64 {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now().Unix()
}

func (s *QoSService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// GetModelQoS computes availability rate, error rate, and TTFT/latency P50 & P95 over [now-window, now]
// from maas_operations for catalogModelID.
func (s *QoSService) GetModelQoS(ctx context.Context, catalogModelID int64, window time.Duration) (*ModelQoSTelemetry, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if catalogModelID <= 0 {
		return nil, fmt.Errorf("%w: catalog_model_id must be positive", ErrInvalidInput)
	}
	if window <= 0 {
		window = defaultQoSWindow
	}
	if window > maxQoSWindow {
		window = maxQoSWindow
	}

	windowSec := max(int64(window.Seconds()), int64(1))
	now := s.currentTime()
	windowStart := now - windowSec

	type opQoSRow struct {
		ExecutionState string
		LatencyMs      int64
		TTFTMs         int64
	}

	var rows []opQoSRow
	if err := db.Model(&Operation{}).
		Select("execution_state, latency_ms, ttft_ms").
		Where("catalog_model_id = ? AND created_at >= ? AND created_at <= ?", catalogModelID, windowStart, now).
		Order("created_at DESC, id DESC").
		Limit(maxQoSRows).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("%w: query model qos telemetry: %v", ErrMaaSUnavailable, err)
	}

	telemetry := &ModelQoSTelemetry{
		CatalogModelID: catalogModelID,
		WindowSeconds:  windowSec,
		TotalRequests:  int64(len(rows)),
	}
	if len(rows) == 0 {
		return telemetry, nil
	}

	latencies := make([]int64, 0, len(rows))
	ttfts := make([]int64, 0, len(rows))
	var terminalCount int64
	for _, row := range rows {
		switch row.ExecutionState {
		case ExecStateSucceeded:
			telemetry.SucceededCount++
			terminalCount++
		case ExecStateFailed, ExecStateOutcomeUnknown:
			telemetry.FailedCount++
			terminalCount++
		case ExecStateCancelled:
			terminalCount++
		}
		if row.LatencyMs > 0 {
			latencies = append(latencies, row.LatencyMs)
		}
		if row.TTFTMs > 0 {
			ttfts = append(ttfts, row.TTFTMs)
		}
	}

	if terminalCount > 0 {
		telemetry.AvailabilityRate = float64(telemetry.SucceededCount) / float64(terminalCount)
		telemetry.ErrorRate = float64(telemetry.FailedCount) / float64(terminalCount)
	}

	slices.Sort(latencies)
	slices.Sort(ttfts)
	telemetry.LatencyP50Ms = nearestRankPercentile(latencies, 0.50)
	telemetry.LatencyP95Ms = nearestRankPercentile(latencies, 0.95)
	telemetry.TTFTP50Ms = nearestRankPercentile(ttfts, 0.50)
	telemetry.TTFTP95Ms = nearestRankPercentile(ttfts, 0.95)

	return telemetry, nil
}

func nearestRankPercentile(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	idx = max(idx, 0)
	idx = min(idx, len(sorted)-1)
	return sorted[idx]
}
