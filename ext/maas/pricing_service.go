package maas

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
)

// Public ID prefix and pricing safety defaults.
const (
	PrefixPriceRevision = "prc_"

	// PriceRevision unit identifiers.
	PriceUnitToken = "token"
	PriceUnitImage = "image"
	PriceUnitVideo = "video"
	PriceUnitAudio = "audio"
	PriceUnitTask  = "task"

	// DefaultQuotaPerUnit matches common.QuotaPerUnit ($0.002 / 1K tokens = 500,000 quota per USD).
	DefaultQuotaPerUnit int64 = 500_000

	// maxPriceExpressionBytes enforces the MySQL TEXT 64 KiB byte ceiling.
	maxPriceExpressionBytes = 64*1024 - 1

	// maxEstimateTokensLimit matches maxTokensLimit in relay/helper/valid_request.go.
	maxEstimateTokensLimit int64 = math.MaxInt32 / 2

	// defaultEstimateMaxOutputTokens is used when neither caller nor model schema specifies max_tokens.
	defaultEstimateMaxOutputTokens int64 = 4096

	// maxReasonableUSDPerMillionTokens catches accidental $/1M-token vs $/token magnitude mistakes
	// (e.g. entering $3/token as 3,000,000 or $3/1K as 3,000 in a v1 $/1M-token expression).
	maxReasonableUSDPerMillionTokens float64 = 2000.0

	// maxMarginSummaryRows bounds in-memory aggregation for GenerateMarginSummary.
	maxMarginSummaryRows = 50_000
)

// PricingService manages immutable sale/cost price revisions, billingexpr-backed
// evaluation and pre-flight estimation, static anti-inversion publish gating,
// per-operation cost exposure guards, and commercial margin inspection.
type PricingService struct {
	db  *gorm.DB
	now func() time.Time
}

// NewPricingService constructs a PricingService backed by db and an optional clock.
func NewPricingService(db *gorm.DB, now func() time.Time) *PricingService {
	if now == nil {
		now = time.Now
	}
	return &PricingService{
		db:  db,
		now: now,
	}
}

func (s *PricingService) nowUnix() int64 {
	return s.now().UTC().Unix()
}

// CreatePriceRevisionInput defines parameters for creating a draft PriceRevision.
type CreatePriceRevisionInput struct {
	Kind                string `json:"kind"`
	TargetType          string `json:"target_type"`
	TargetID            int64  `json:"target_id"`
	Revision            string `json:"revision"`
	Expression          string `json:"expression"`
	ExpressionVersion   string `json:"expression_version"`
	Unit                string `json:"unit"`
	Currency            string `json:"currency"`
	QuotaPerUnit        int64  `json:"quota_per_unit"`
	RoundingMode        string `json:"rounding_mode"`
	MinChargeQuota      int64  `json:"min_charge_quota"`
	MaxCostPerOperation int64  `json:"max_cost_per_operation"`
	Source              string `json:"source"`
	EvidenceRef         string `json:"evidence_ref"`
	EffectiveFrom       int64  `json:"effective_from"`
}

// ListPriceRevisionsInput defines filter and pagination parameters for listing price revisions.
type ListPriceRevisionsInput struct {
	Kind       string
	TargetType string
	TargetID   int64
	Status     string
	Page       int
	PageSize   int
}

// UsageEstimateInput carries token, media, or task usage dimensions for expression evaluation.
type UsageEstimateInput struct {
	PromptTokens           int64
	CompletionTokens       int64
	ContextLength          int64
	CacheReadTokens        int64
	CacheCreationTokens    int64
	CacheCreation1h        int64
	CacheCreation12h       int64
	ImageInputTokens       int64
	ImageCacheTokens       int64
	ImageOutputTokens      int64
	AudioInputTokens       int64
	AudioOutputTokens      int64
	ExclusiveSubcategories bool
	ImageCount             *int
	Headers                map[string]string
	Body                   []byte
	TaskUsage              map[string]any
	TaskUsageBilling       bool
	QuotaPerUnit           int64
	RoundingMode           string
	MinChargeQuota         int64
}

// EvaluationResult holds the deterministic quota evaluation output for an expression.
type EvaluationResult struct {
	Quota       int64                   `json:"quota"`
	RawQuota    float64                 `json:"raw_quota"`
	TierName    string                  `json:"tier_name"`
	BillingUnit billingexpr.BillingUnit `json:"billing_unit"`
	Clamped     bool                    `json:"clamped"`
	Clamp       *common.QuotaClamp      `json:"-"`
}

// AntiInversionScenarioResult records one probe point evaluated against both sale and cost revisions.
type AntiInversionScenarioResult struct {
	Name             string `json:"name"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens,omitempty"`
	SaleQuota        int64  `json:"sale_quota"`
	CostQuota        int64  `json:"cost_quota"`
	MarginQuota      int64  `json:"margin_quota"`
	SaleTier         string `json:"sale_tier"`
	CostTier         string `json:"cost_tier"`
	Inverted         bool   `json:"inverted"`
}

// AntiInversionReport summarizes static anti-inversion and magnitude checks across the probe matrix.
type AntiInversionReport struct {
	Passed          bool                          `json:"passed"`
	SubsidyBypassed bool                          `json:"subsidy_bypassed"`
	SaleRevisionID  string                        `json:"sale_revision_id"`
	CostRevisionID  string                        `json:"cost_revision_id"`
	Scenarios       []AntiInversionScenarioResult `json:"scenarios"`
	Inversions      []AntiInversionScenarioResult `json:"inversions,omitempty"`
	Warnings        []string                      `json:"warnings,omitempty"`
}

// EstimateInput defines a pre-flight operation cost estimation request (POST /maas/v1/estimates).
type EstimateInput struct {
	ModelPublicID            string            `json:"model_id"`
	RevisionPublicID         string            `json:"revision_id,omitempty"`
	UsePreview               bool              `json:"use_preview,omitempty"`
	AllowUnpublished         bool              `json:"-"`
	Operation                string            `json:"operation,omitempty"`
	Scenario                 string            `json:"scenario,omitempty"`
	EstimatedPromptTokens    int64             `json:"estimated_prompt_tokens"`
	ExpectedCompletionTokens int64             `json:"expected_completion_tokens,omitempty"`
	MaxTokens                *int64            `json:"max_tokens,omitempty"`
	CacheReadTokens          int64             `json:"cache_read_tokens,omitempty"`
	ImageCount               *int              `json:"image_count,omitempty"`
	Headers                  map[string]string `json:"headers,omitempty"`
	Body                     []byte            `json:"body,omitempty"`
	TaskUsage                map[string]any    `json:"task_usage,omitempty"`
}

// OperationEstimate returns the pre-flight expected and worst-case upper-bound quota estimates.
type OperationEstimate struct {
	ModelPublicID            string   `json:"model_id"`
	RevisionPublicID         string   `json:"revision_id"`
	SalePriceRevisionID      int64    `json:"sale_price_revision_id"`
	SalePriceRevisionPubID   string   `json:"sale_price_revision_public_id"`
	ExpressionVersion        string   `json:"expression_version"`
	Currency                 string   `json:"currency"`
	QuotaPerUnit             int64    `json:"quota_per_unit"`
	EstimatedQuota           int64    `json:"estimated_quota"`
	MaxChargeQuota           int64    `json:"max_charge_quota"`
	EstimatedTier            string   `json:"estimated_tier"`
	MaxChargeTier            string   `json:"max_charge_tier"`
	BoundedPromptTokens      int64    `json:"bounded_prompt_tokens"`
	BoundedExpectedOutTokens int64    `json:"bounded_expected_output_tokens"`
	BoundedMaxOutTokens      int64    `json:"bounded_max_output_tokens"`
	Clamped                  bool     `json:"clamped"`
	Assumptions              []string `json:"assumptions"`
}

// MarginSummaryItem aggregates sale, cost, and gross margin for one organization/model bucket.
type MarginSummaryItem struct {
	OrganizationID   int64   `json:"organization_id"`
	CatalogModelID   int64   `json:"catalog_model_id"`
	RequestedModel   string  `json:"requested_model,omitempty"`
	BindingIDs       []int64 `json:"binding_ids,omitempty"`
	SaleQuota        int64   `json:"sale_quota"`
	CostQuota        int64   `json:"cost_quota"`
	AdjustmentQuota  int64   `json:"adjustment_quota"`
	GrossMarginQuota int64   `json:"gross_margin_quota"`
	MarginRate       float64 `json:"margin_rate"`
	NegativeMargin   bool    `json:"negative_margin"`
	RecordCount      int64   `json:"record_count"`
}

// MarginSummaryReport summarizes commercial gross margin and negative-margin alerts over [FromUnix, ToUnix).
type MarginSummaryReport struct {
	FromUnix             int64               `json:"from_unix"`
	ToUnix               int64               `json:"to_unix"`
	TotalSaleQuota       int64               `json:"total_sale_quota"`
	TotalCostQuota       int64               `json:"total_cost_quota"`
	TotalAdjustmentQuota int64               `json:"total_adjustment_quota"`
	TotalMarginQuota     int64               `json:"total_margin_quota"`
	Items                []MarginSummaryItem `json:"items"`
	NegativeMarginItems  []MarginSummaryItem `json:"negative_margin_items"`
}

type pricingProbeScenario struct {
	name                string
	promptTokens        int64
	completionTokens    int64
	cacheReadTokens     int64
	cacheCreationTokens int64
	cacheCreation1h     int64
	cacheCreation12h    int64
	imageInputTokens    int64
	audioInputTokens    int64
	audioOutputTokens   int64
	contextLength       int64
}

var antiInversionProbeMatrix = []pricingProbeScenario{
	{name: "tiny_prompt_only", promptTokens: 100, completionTokens: 0, contextLength: 100},
	{name: "small_balanced", promptTokens: 1_000, completionTokens: 500, contextLength: 1_000},
	{name: "medium_balanced", promptTokens: 8_000, completionTokens: 2_000, contextLength: 8_000},
	{name: "tier_32k_boundary", promptTokens: 32_000, completionTokens: 4_000, contextLength: 32_000},
	{name: "tier_32k_plus_1", promptTokens: 32_001, completionTokens: 4_000, contextLength: 32_001},
	{name: "tier_128k_boundary", promptTokens: 128_000, completionTokens: 4_000, contextLength: 128_000},
	{name: "tier_128k_plus_1", promptTokens: 128_001, completionTokens: 4_000, contextLength: 128_001},
	{name: "tier_200k_plus_1", promptTokens: 200_001, completionTokens: 4_000, contextLength: 200_001},
	{name: "tier_256k_boundary", promptTokens: 256_000, completionTokens: 8_000, contextLength: 256_000},
	{name: "output_heavy", promptTokens: 1_000, completionTokens: 16_000, contextLength: 1_000},
	{name: "cache_heavy", promptTokens: 20_000, completionTokens: 2_000, cacheReadTokens: 100_000, contextLength: 120_000},
	{name: "cache_write_standard", promptTokens: 4_000, completionTokens: 1_000, cacheCreationTokens: 40_000, contextLength: 44_000},
	{name: "cache_write_1h", promptTokens: 4_000, completionTokens: 1_000, cacheCreation1h: 40_000, contextLength: 44_000},
	{name: "cache_write_12h", promptTokens: 4_000, completionTokens: 1_000, cacheCreation12h: 40_000, contextLength: 44_000},
	{name: "image_input_heavy", promptTokens: 2_000, completionTokens: 1_000, imageInputTokens: 20_000, contextLength: 22_000},
	{name: "audio_input_heavy", promptTokens: 2_000, completionTokens: 1_000, audioInputTokens: 20_000, contextLength: 22_000},
	{name: "audio_output_heavy", promptTokens: 2_000, completionTokens: 1_000, audioOutputTokens: 10_000, contextLength: 2_000},
	{name: "one_million_prompt", promptTokens: 1_000_000, completionTokens: 0, contextLength: 1_000_000},
	{name: "one_million_completion", promptTokens: 0, completionTokens: 1_000_000, contextLength: 1_000_000},
}

// CreatePriceRevision validates and persists a new draft PriceRevision.
func (s *PricingService) CreatePriceRevision(ctx context.Context, in CreatePriceRevisionInput) (*PriceRevision, error) {
	if s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	kind := NormalizeASCIIKey(in.Kind)
	if !IsValidPriceKind(kind) {
		return nil, fmt.Errorf("%w: invalid price kind %q", ErrInvalidInput, in.Kind)
	}
	targetType := NormalizeASCIIKey(in.TargetType)
	if !IsValidPriceTarget(targetType) {
		return nil, fmt.Errorf("%w: invalid price target_type %q", ErrInvalidInput, in.TargetType)
	}
	if in.TargetID <= 0 {
		return nil, fmt.Errorf("%w: target_id must be positive", ErrInvalidInput)
	}
	revision := NormalizeASCIIKey(in.Revision)
	if revision == "" || len(revision) > 40 {
		return nil, fmt.Errorf("%w: revision must be 1..40 characters", ErrInvalidInput)
	}

	exprStr := strings.TrimSpace(in.Expression)
	if exprStr == "" {
		return nil, fmt.Errorf("%w: expression is required", ErrInvalidInput)
	}
	if len(exprStr) > maxPriceExpressionBytes {
		return nil, fmt.Errorf("%w: expression exceeds %d bytes", ErrInvalidInput, maxPriceExpressionBytes)
	}
	if len(in.EvidenceRef) > maxPriceExpressionBytes {
		return nil, fmt.Errorf("%w: evidence_ref exceeds %d bytes", ErrInvalidInput, maxPriceExpressionBytes)
	}
	if in.MinChargeQuota < 0 || in.MinChargeQuota > int64(common.MaxWalletQuota) {
		return nil, fmt.Errorf("%w: min_charge_quota must be between 0 and %d", ErrInvalidInput, int64(common.MaxWalletQuota))
	}
	if in.MaxCostPerOperation < 0 {
		return nil, fmt.Errorf("%w: max_cost_per_operation must be non-negative", ErrInvalidInput)
	}

	quotaPerUnit := in.QuotaPerUnit
	if quotaPerUnit == 0 {
		quotaPerUnit = DefaultQuotaPerUnit
	}
	if quotaPerUnit < 0 {
		return nil, fmt.Errorf("%w: quota_per_unit must be positive", ErrInvalidInput)
	}

	roundingMode := NormalizeASCIIKey(in.RoundingMode)
	if roundingMode == "" {
		roundingMode = RoundingModeHalfUp
	}
	if roundingMode != RoundingModeHalfUp && roundingMode != RoundingModeCeil {
		return nil, fmt.Errorf("%w: unsupported rounding_mode %q", ErrInvalidInput, in.RoundingMode)
	}

	unit := NormalizeASCIIKey(in.Unit)
	if unit == "" {
		unit = "token"
	}
	if len(unit) > 24 {
		return nil, fmt.Errorf("%w: unit exceeds 24 characters", ErrInvalidInput)
	}

	currency := strings.ToUpper(strings.TrimSpace(in.Currency))
	if currency == "" {
		currency = "USD"
	}
	if len(currency) > 12 {
		return nil, fmt.Errorf("%w: currency exceeds 12 characters", ErrInvalidInput)
	}

	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = "manual"
	}
	if len(source) > 64 {
		return nil, fmt.Errorf("%w: source exceeds 64 characters", ErrInvalidInput)
	}

	exprVersion := NormalizeASCIIKey(in.ExpressionVersion)
	if exprVersion == "" {
		parsedVer, _ := billingexpr.ParseExprVersion(exprStr)
		exprVersion = fmt.Sprintf("v%d", parsedVer)
	}
	if len(exprVersion) > 16 {
		return nil, fmt.Errorf("%w: expression_version exceeds 16 characters", ErrInvalidInput)
	}

	if err := s.validateExpressionForRevision(exprStr, unit, quotaPerUnit, roundingMode, in.MinChargeQuota); err != nil {
		return nil, err
	}

	pubID, err := NewPublicID(PrefixPriceRevision)
	if err != nil {
		return nil, fmt.Errorf("generate price revision public_id: %w", err)
	}

	now := s.nowUnix()
	effectiveFrom := in.EffectiveFrom
	if effectiveFrom <= 0 {
		effectiveFrom = now
	}

	rev := PriceRevision{
		PublicID:            pubID,
		Kind:                kind,
		TargetType:          targetType,
		TargetID:            in.TargetID,
		Revision:            revision,
		Expression:          exprStr,
		ExpressionVersion:   exprVersion,
		Unit:                unit,
		Currency:            currency,
		QuotaPerUnit:        quotaPerUnit,
		RoundingMode:        roundingMode,
		MinChargeQuota:      in.MinChargeQuota,
		MaxCostPerOperation: in.MaxCostPerOperation,
		Source:              source,
		EvidenceRef:         strings.TrimSpace(in.EvidenceRef),
		EffectiveFrom:       effectiveFrom,
		Status:              PriceStatusDraft,
		Version:             1,
		CreatedAt:           now,
		UpdatedAt:           now,
	}

	if err := s.db.WithContext(ctx).Create(&rev).Error; err != nil {
		if isUniqueConstraintError(err) {
			return nil, fmt.Errorf("%w: price revision (%s, %s, %d, %s) already exists", ErrConflict, kind, targetType, in.TargetID, revision)
		}
		return nil, err
	}
	return &rev, nil
}

// PublishPriceRevision transitions a PriceRevision from draft to published using optimistic version CAS.
// Once published, a PriceRevision is immutable and cannot be republished or edited.
func (s *PricingService) PublishPriceRevision(ctx context.Context, priceRevPublicID string, expectedVersion int64) (*PriceRevision, error) {
	if s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	pubID := strings.TrimSpace(priceRevPublicID)
	if pubID == "" {
		return nil, fmt.Errorf("%w: price revision public_id is required", ErrInvalidInput)
	}
	if expectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be positive", ErrInvalidInput)
	}

	var published PriceRevision
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rev PriceRevision
		if err := lockForUpdate(tx).Where("public_id = ?", pubID).First(&rev).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if rev.Version != expectedVersion {
			return ErrVersionConflict
		}
		if rev.Status != PriceStatusDraft {
			return fmt.Errorf("%w: price revision %s is immutable in status %s", ErrConflict, rev.PublicID, rev.Status)
		}
		if err := s.validateExpressionForRevision(rev.Expression, rev.Unit, rev.QuotaPerUnit, rev.RoundingMode, rev.MinChargeQuota); err != nil {
			return err
		}

		now := s.nowUnix()
		nextVersion := expectedVersion + 1
		res := tx.Model(&PriceRevision{}).
			Where("id = ? AND version = ? AND status = ?", rev.ID, expectedVersion, PriceStatusDraft).
			Updates(map[string]any{
				"status":     PriceStatusPublished,
				"version":    nextVersion,
				"updated_at": now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}
		rev.Status = PriceStatusPublished
		rev.Version = nextVersion
		rev.UpdatedAt = now
		published = rev
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &published, nil
}

// ListPriceRevisions returns filtered, paginated PriceRevisions ordered newest first.
func (s *PricingService) ListPriceRevisions(ctx context.Context, in ListPriceRevisionsInput) ([]PriceRevision, int64, error) {
	if s.db == nil {
		return nil, 0, ErrMaaSUnavailable
	}

	query := s.db.WithContext(ctx).Model(&PriceRevision{})
	if kind := NormalizeASCIIKey(in.Kind); kind != "" {
		if !IsValidPriceKind(kind) {
			return nil, 0, fmt.Errorf("%w: invalid price kind %q", ErrInvalidInput, in.Kind)
		}
		query = query.Where("kind = ?", kind)
	}
	if targetType := NormalizeASCIIKey(in.TargetType); targetType != "" {
		if !IsValidPriceTarget(targetType) {
			return nil, 0, fmt.Errorf("%w: invalid price target_type %q", ErrInvalidInput, in.TargetType)
		}
		query = query.Where("target_type = ?", targetType)
	}
	if in.TargetID > 0 {
		query = query.Where("target_id = ?", in.TargetID)
	}
	if status := NormalizeASCIIKey(in.Status); status != "" {
		if !IsValidPriceStatus(status) {
			return nil, 0, fmt.Errorf("%w: invalid price status %q", ErrInvalidInput, in.Status)
		}
		query = query.Where("status = ?", status)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page, pageSize := normalizePagination(in.Page, in.PageSize)
	items := make([]PriceRevision, 0)
	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// GetPriceRevisionByPublicID fetches a PriceRevision by its public ID.
func (s *PricingService) GetPriceRevisionByPublicID(ctx context.Context, publicID string) (*PriceRevision, error) {
	if s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	pubID := strings.TrimSpace(publicID)
	if pubID == "" {
		return nil, fmt.Errorf("%w: price revision public_id is required", ErrInvalidInput)
	}
	var rev PriceRevision
	if err := s.db.WithContext(ctx).Where("public_id = ?", pubID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &rev, nil
}

// EvaluateExpressionQuota compiles and evaluates a billingexpr expression against usage,
// converts the output to quota via common.QuotaRoundChecked (never bare float->int casts),
// applies the optional MinChargeQuota floor, and rejects negative/NaN/Inf outputs.
func (s *PricingService) EvaluateExpressionQuota(exprStr string, usage UsageEstimateInput) (EvaluationResult, error) {
	exprStr = strings.TrimSpace(exprStr)
	if exprStr == "" {
		return EvaluationResult{}, fmt.Errorf("%w: expression is required", ErrInvalidInput)
	}
	if len(exprStr) > maxPriceExpressionBytes {
		return EvaluationResult{}, fmt.Errorf("%w: expression exceeds %d bytes", ErrInvalidInput, maxPriceExpressionBytes)
	}
	if err := validateUsageEstimateInput(usage); err != nil {
		return EvaluationResult{}, err
	}

	quotaPerUnit := usage.QuotaPerUnit
	if quotaPerUnit == 0 {
		quotaPerUnit = DefaultQuotaPerUnit
	}
	roundingMode := NormalizeASCIIKey(usage.RoundingMode)
	if roundingMode == "" {
		roundingMode = RoundingModeHalfUp
	}
	if roundingMode != RoundingModeHalfUp && roundingMode != RoundingModeCeil {
		return EvaluationResult{}, fmt.Errorf("%w: unsupported rounding_mode %q", ErrInvalidInput, usage.RoundingMode)
	}

	usedVars := billingexpr.UsedVars(exprStr)

	p := float64(usage.PromptTokens)
	c := float64(usage.CompletionTokens)
	cr := float64(usage.CacheReadTokens)
	cc := float64(usage.CacheCreationTokens)
	cc1h := float64(usage.CacheCreation1h)
	cc12h := float64(usage.CacheCreation12h)
	img := float64(usage.ImageInputTokens)
	imgCR := float64(usage.ImageCacheTokens)
	imgO := float64(usage.ImageOutputTokens)
	ai := float64(usage.AudioInputTokens)
	ao := float64(usage.AudioOutputTokens)

	// Mirror service.BuildTieredTokenParams semantics:
	// - Inclusive (OpenAI): len = PromptTokens; subtract subcategories from p/c only when usedVars[var] is true,
	//   folding unpriced cc1h at 6/3.75x and cc12h at 2x into cc (if used) or p (cc is already disjoint from cc1h/cc12h).
	// - Exclusive (Claude / disjoint probe matrix): len = PromptTokens + cr + cc + cc1h;
	//   fold unpriced subcategories into p/c (and unpriced cc1h at 6/3.75x, cc12h at 2x into cc/p).
	inputLen := p
	if usage.ExclusiveSubcategories {
		inputLen = p + cr + cc + cc1h
	}
	if usage.ContextLength > 0 {
		inputLen = float64(usage.ContextLength)
	}

	if usage.ExclusiveSubcategories {
		if !usedVars["cr"] {
			p += cr
		}
		if !usedVars["cc1h"] {
			cc += cc1h * types.ClaudeCacheCreation1hMultiplier
			cc1h = 0
		}
		if !usedVars["cc12h"] {
			cc += cc12h * types.OpenAICacheCreation12hMultiplier
			cc12h = 0
		}
		if !usedVars["cc"] {
			p += cc
			cc = 0
		}
		if !usedVars["img"] {
			p += img
			img = 0
		}
		if !usedVars["img_cr"] {
			p += imgCR
			imgCR = 0
		}
		if !usedVars["ai"] {
			p += ai
			ai = 0
		}
		if !usedVars["img_o"] {
			c += imgO
			imgO = 0
		}
		if !usedVars["ao"] {
			c += ao
			ao = 0
		}
	} else {
		if usedVars["cr"] {
			p -= cr
		}
		// PromptTokens already counts every cache write once; cc, cc1h, and cc12h are
		// disjoint write buckets. Unpriced long-lived writes join cc at their multiplier
		// (or add the extra multiplier weight directly to p when cc is also unpriced).
		ccTokens := cc
		if usedVars["cc1h"] {
			p -= cc1h
		} else {
			ccTokens += cc1h
			cc += cc1h * types.ClaudeCacheCreation1hMultiplier
			cc1h = 0
		}
		if usedVars["cc12h"] {
			p -= cc12h
		} else {
			ccTokens += cc12h
			cc += cc12h * types.OpenAICacheCreation12hMultiplier
			cc12h = 0
		}
		if usedVars["cc"] {
			p -= ccTokens
		} else {
			p += cc - ccTokens
			cc = 0
		}
		if usedVars["img"] {
			p -= img
		}
		if usedVars["img_cr"] {
			p -= imgCR
		}
		if usedVars["ai"] {
			p -= ai
		}
		if usedVars["img_o"] {
			c -= imgO
		}
		if usedVars["ao"] {
			c -= ao
		}
	}

	p = max(p, 0)
	c = max(c, 0)

	params := billingexpr.TokenParams{
		P:     p,
		C:     c,
		Len:   inputLen,
		CR:    cr,
		CC:    cc,
		CC1h:  cc1h,
		CC12h: cc12h,
		Img:   img,
		ImgCR: imgCR,
		ImgO:  imgO,
		AI:    ai,
		AO:    ao,
	}
	reqInput := billingexpr.RequestInput{
		Headers:    usage.Headers,
		Body:       usage.Body,
		Usage:      usage.TaskUsage,
		ImageCount: usage.ImageCount,
	}

	rawOutput, trace, err := billingexpr.RunExprWithRequest(exprStr, params, reqInput)
	if err != nil {
		return EvaluationResult{}, fmt.Errorf("%w: billing expression evaluation failed: %v", ErrInvalidInput, err)
	}
	if math.IsNaN(rawOutput) || math.IsInf(rawOutput, 0) || rawOutput < 0 {
		return EvaluationResult{}, fmt.Errorf("%w: billing expression returned invalid value %v", ErrInvalidInput, rawOutput)
	}

	isTaskExpr := usage.TaskUsageBilling || len(billingexpr.UsedUsageKeys(exprStr)) > 0
	var quotaFloat float64
	if isTaskExpr {
		quotaFloat = rawOutput * float64(quotaPerUnit)
	} else {
		quotaFloat = rawOutput / 1_000_000.0 * float64(quotaPerUnit)
	}
	if math.IsNaN(quotaFloat) || math.IsInf(quotaFloat, 0) || quotaFloat < 0 {
		return EvaluationResult{}, fmt.Errorf("%w: converted quota is invalid (%v)", ErrInvalidInput, quotaFloat)
	}

	roundInput := quotaFloat
	if roundingMode == RoundingModeCeil {
		roundInput = math.Ceil(quotaFloat)
	}
	roundedInt, clamp := common.QuotaRoundChecked(roundInput)
	if roundedInt < 0 {
		return EvaluationResult{}, fmt.Errorf("%w: rounded quota must not be negative", ErrInvalidInput)
	}

	quota := int64(roundedInt)
	if usage.MinChargeQuota > 0 && quota < usage.MinChargeQuota {
		quota = usage.MinChargeQuota
	}

	return EvaluationResult{
		Quota:       quota,
		RawQuota:    quotaFloat,
		TierName:    trace.MatchedTier,
		BillingUnit: trace.BillingUnit,
		Clamped:     clamp != nil,
		Clamp:       clamp,
	}, nil
}

// ValidateAntiInversion executes the static anti-inversion publish gate comparing a sale
// PriceRevision against a cost PriceRevision across a deterministic matrix of usage scenarios.
//
// It verifies unit/currency/quota_per_unit alignment, blocks $/token magnitude anomalies, and
// fails closed with ErrPriceInversion whenever any reachable scenario has costQuota > saleQuota
// unless the target binding explicitly sets SubsidyApproved == 1.
func (s *PricingService) ValidateAntiInversion(_ context.Context, saleRev *PriceRevision, costRev *PriceRevision, binding *EndpointBinding) (*AntiInversionReport, error) {
	if saleRev == nil || costRev == nil {
		return nil, fmt.Errorf("%w: both sale and cost price revisions are required", ErrInvalidInput)
	}
	if saleRev.Kind != PriceKindSale {
		return nil, fmt.Errorf("%w: saleRev must have kind=%s, got %q", ErrInvalidInput, PriceKindSale, saleRev.Kind)
	}
	if costRev.Kind != PriceKindCost {
		return nil, fmt.Errorf("%w: costRev must have kind=%s, got %q", ErrInvalidInput, PriceKindCost, costRev.Kind)
	}

	saleCurrency := strings.ToUpper(strings.TrimSpace(saleRev.Currency))
	costCurrency := strings.ToUpper(strings.TrimSpace(costRev.Currency))
	if saleCurrency == "" {
		saleCurrency = "USD"
	}
	if costCurrency == "" {
		costCurrency = "USD"
	}
	if saleCurrency != costCurrency {
		return nil, fmt.Errorf("%w: currency mismatch between sale (%s) and cost (%s)", ErrInvalidInput, saleCurrency, costCurrency)
	}

	saleUnit := NormalizeASCIIKey(saleRev.Unit)
	costUnit := NormalizeASCIIKey(costRev.Unit)
	if saleUnit == "" {
		saleUnit = "token"
	}
	if costUnit == "" {
		costUnit = "token"
	}
	if saleUnit != costUnit {
		return nil, fmt.Errorf("%w: unit mismatch between sale (%s) and cost (%s)", ErrInvalidInput, saleUnit, costUnit)
	}

	saleQPU := effectiveQuotaPerUnit(saleRev.QuotaPerUnit)
	costQPU := effectiveQuotaPerUnit(costRev.QuotaPerUnit)
	if saleQPU != costQPU {
		return nil, fmt.Errorf("%w: quota_per_unit mismatch between sale (%d) and cost (%d)", ErrInvalidInput, saleQPU, costQPU)
	}

	if err := s.validateExpressionForRevision(saleRev.Expression, saleUnit, saleQPU, saleRev.RoundingMode, saleRev.MinChargeQuota); err != nil {
		return nil, fmt.Errorf("sale price revision validation failed: %w", err)
	}
	if err := s.validateExpressionForRevision(costRev.Expression, costUnit, costQPU, costRev.RoundingMode, costRev.MinChargeQuota); err != nil {
		return nil, fmt.Errorf("cost price revision validation failed: %w", err)
	}

	saleUsedVars := billingexpr.UsedVars(saleRev.Expression)
	costUsedVars := billingexpr.UsedVars(costRev.Expression)
	saleUsageKeys := billingexpr.UsedUsageKeys(saleRev.Expression)
	costUsageKeys := billingexpr.UsedUsageKeys(costRev.Expression)
	saleIsTask := isTaskUsageExpression(saleUnit, saleRev.Expression)
	costIsTask := isTaskUsageExpression(costUnit, costRev.Expression)
	isTaskExpr := saleIsTask || costIsTask
	runTokenMatrix := !saleIsTask || !costIsTask
	probeImageOrTask := saleUnit == PriceUnitTask ||
		costUnit == PriceUnitTask ||
		saleUnit == PriceUnitImage ||
		costUnit == PriceUnitImage ||
		saleUsedVars["image_count"] ||
		costUsedVars["image_count"] ||
		saleUsageKeys["image_count"] ||
		costUsageKeys["image_count"]
	probeVideoOrTask := saleUnit == PriceUnitTask ||
		costUnit == PriceUnitTask ||
		saleUnit == PriceUnitVideo ||
		costUnit == PriceUnitVideo ||
		saleUsageKeys["seconds"] ||
		costUsageKeys["seconds"] ||
		saleUsageKeys["video_seconds"] ||
		costUsageKeys["video_seconds"]
	probeAudioChars := (isTaskExpr && (saleUnit == PriceUnitAudio || costUnit == PriceUnitAudio)) ||
		saleUsageKeys["characters"] ||
		costUsageKeys["characters"] ||
		saleUsageKeys["tts_characters"] ||
		costUsageKeys["tts_characters"]
	probeAudioSeconds := (isTaskExpr && (saleUnit == PriceUnitAudio || costUnit == PriceUnitAudio)) ||
		saleUsageKeys["audio_seconds"] ||
		costUsageKeys["audio_seconds"] ||
		saleUsageKeys["minutes"] ||
		costUsageKeys["minutes"]

	imageProbeCounts := []int{1, 2, 4, 10}
	videoProbeSeconds := []int{1, 5, 10, 30, 300}
	audioProbeChars := []int64{100, 1_000, 50_000}
	audioProbeSeconds := []int64{1, 60, 600}
	totalScenarios := 0
	if runTokenMatrix {
		totalScenarios += len(antiInversionProbeMatrix)
	}
	if probeImageOrTask {
		totalScenarios += len(imageProbeCounts)
	}
	if probeVideoOrTask {
		totalScenarios += len(videoProbeSeconds)
	}
	if probeAudioChars {
		totalScenarios += len(audioProbeChars)
	}
	if probeAudioSeconds {
		totalScenarios += len(audioProbeSeconds)
	}

	report := &AntiInversionReport{
		Passed:         true,
		SaleRevisionID: saleRev.PublicID,
		CostRevisionID: costRev.PublicID,
		Scenarios:      make([]AntiInversionScenarioResult, 0, totalScenarios),
	}

	evaluateProbe := func(name string, promptTokens, completionTokens, cacheReadTokens int64, baseUsage UsageEstimateInput) error {
		saleUsage := baseUsage
		saleUsage.TaskUsageBilling = saleIsTask
		saleUsage.QuotaPerUnit = saleQPU
		saleUsage.RoundingMode = saleRev.RoundingMode
		saleUsage.MinChargeQuota = saleRev.MinChargeQuota
		saleRes, err := s.EvaluateExpressionQuota(saleRev.Expression, saleUsage)
		if err != nil {
			return fmt.Errorf("sale evaluation failed on scenario %s: %w", name, err)
		}
		if saleRes.Clamped {
			return fmt.Errorf("%w: sale price magnitude anomaly (quota saturated on scenario %s)", ErrInvalidInput, name)
		}

		costUsage := baseUsage
		costUsage.TaskUsageBilling = costIsTask
		costUsage.QuotaPerUnit = costQPU
		costUsage.RoundingMode = costRev.RoundingMode
		costUsage.MinChargeQuota = costRev.MinChargeQuota
		costRes, err := s.EvaluateExpressionQuota(costRev.Expression, costUsage)
		if err != nil {
			return fmt.Errorf("cost evaluation failed on scenario %s: %w", name, err)
		}
		if costRes.Clamped {
			return fmt.Errorf("%w: cost price magnitude anomaly (quota saturated on scenario %s)", ErrInvalidInput, name)
		}

		margin := saleRes.Quota - costRes.Quota
		inverted := costRes.Quota > saleRes.Quota
		item := AntiInversionScenarioResult{
			Name:             name,
			PromptTokens:     promptTokens,
			CompletionTokens: completionTokens,
			CacheReadTokens:  cacheReadTokens,
			SaleQuota:        saleRes.Quota,
			CostQuota:        costRes.Quota,
			MarginQuota:      margin,
			SaleTier:         saleRes.TierName,
			CostTier:         costRes.TierName,
			Inverted:         inverted,
		}
		report.Scenarios = append(report.Scenarios, item)
		if inverted {
			report.Inversions = append(report.Inversions, item)
		}
		return nil
	}

	if runTokenMatrix {
		for _, sc := range antiInversionProbeMatrix {
			probeUsage := UsageEstimateInput{
				PromptTokens:           sc.promptTokens,
				CompletionTokens:       sc.completionTokens,
				CacheReadTokens:        sc.cacheReadTokens,
				CacheCreationTokens:    sc.cacheCreationTokens,
				CacheCreation1h:        sc.cacheCreation1h,
				CacheCreation12h:       sc.cacheCreation12h,
				ImageInputTokens:       sc.imageInputTokens,
				AudioInputTokens:       sc.audioInputTokens,
				AudioOutputTokens:      sc.audioOutputTokens,
				ContextLength:          sc.contextLength,
				ExclusiveSubcategories: true,
			}
			if err := evaluateProbe(sc.name, sc.promptTokens, sc.completionTokens, sc.cacheReadTokens, probeUsage); err != nil {
				return nil, err
			}
		}
	}

	if probeImageOrTask {
		for _, n := range imageProbeCounts {
			imgCount := n
			taskUsage := map[string]any{
				"image_count": float64(n),
			}
			for key := range saleUsageKeys {
				taskUsage[key] = float64(n)
			}
			for key := range costUsageKeys {
				taskUsage[key] = float64(n)
			}
			probeUsage := UsageEstimateInput{
				ImageCount: &imgCount,
				TaskUsage:  taskUsage,
			}
			if err := evaluateProbe(fmt.Sprintf("image_count_%d", n), 0, 0, 0, probeUsage); err != nil {
				return nil, err
			}
		}
	}

	if probeVideoOrTask {
		for _, sec := range videoProbeSeconds {
			taskUsage := map[string]any{
				"seconds":       float64(sec),
				"video_seconds": float64(sec),
			}
			for key := range saleUsageKeys {
				if _, exists := taskUsage[key]; !exists {
					taskUsage[key] = float64(sec)
				}
			}
			for key := range costUsageKeys {
				if _, exists := taskUsage[key]; !exists {
					taskUsage[key] = float64(sec)
				}
			}
			probeUsage := UsageEstimateInput{
				TaskUsage: taskUsage,
			}
			if err := evaluateProbe(fmt.Sprintf("video_seconds_%d", sec), 0, 0, 0, probeUsage); err != nil {
				return nil, err
			}
		}
	}

	if probeAudioChars {
		for _, chars := range audioProbeChars {
			taskUsage := map[string]any{
				"characters":     float64(chars),
				"tts_characters": float64(chars),
			}
			for key := range saleUsageKeys {
				if _, exists := taskUsage[key]; !exists {
					taskUsage[key] = float64(0)
				}
			}
			for key := range costUsageKeys {
				if _, exists := taskUsage[key]; !exists {
					taskUsage[key] = float64(0)
				}
			}
			probeUsage := UsageEstimateInput{
				PromptTokens: chars,
				TaskUsage:    taskUsage,
			}
			if err := evaluateProbe(fmt.Sprintf("audio_characters_%d", chars), chars, 0, 0, probeUsage); err != nil {
				return nil, err
			}
		}
	}

	if probeAudioSeconds {
		for _, sec := range audioProbeSeconds {
			taskUsage := map[string]any{
				"seconds":       float64(sec),
				"audio_seconds": float64(sec),
				"minutes":       float64(sec) / 60.0,
			}
			for key := range saleUsageKeys {
				if _, exists := taskUsage[key]; !exists {
					taskUsage[key] = float64(0)
				}
			}
			for key := range costUsageKeys {
				if _, exists := taskUsage[key]; !exists {
					taskUsage[key] = float64(0)
				}
			}
			probeUsage := UsageEstimateInput{
				TaskUsage: taskUsage,
			}
			if err := evaluateProbe(fmt.Sprintf("audio_seconds_%d", sec), 0, 0, 0, probeUsage); err != nil {
				return nil, err
			}
		}
	}

	if len(report.Inversions) > 0 {
		if binding != nil && binding.SubsidyApproved == 1 {
			report.Passed = true
			report.SubsidyBypassed = true
			for _, inv := range report.Inversions {
				report.Warnings = append(report.Warnings, fmt.Sprintf(
					"subsidy_approved bypass on scenario %s: cost_quota=%d exceeds sale_quota=%d (margin=%d)",
					inv.Name, inv.CostQuota, inv.SaleQuota, inv.MarginQuota,
				))
			}
			return report, nil
		}
		report.Passed = false
		first := report.Inversions[0]
		return report, fmt.Errorf(
			"%w: scenario %s has cost_quota=%d > sale_quota=%d (margin=%d, total_inverted=%d)",
			ErrPriceInversion, first.Name, first.CostQuota, first.SaleQuota, first.MarginQuota, len(report.Inversions),
		)
	}

	return report, nil
}

// CheckCostExposure enforces the per-operation cost exposure guard:
// incurred + pending + proposed <= maxCostPerOperation, rejecting negative inputs and int64 overflow.
func (s *PricingService) CheckCostExposure(incurredCostQuota, pendingReservedCostQuota, proposedAttemptWorstCostQuota, maxCostPerOperation int64) error {
	if incurredCostQuota < 0 || pendingReservedCostQuota < 0 || proposedAttemptWorstCostQuota < 0 || maxCostPerOperation < 0 {
		return fmt.Errorf("%w: cost exposure arguments must be non-negative", ErrInvalidInput)
	}
	if incurredCostQuota > math.MaxInt64-pendingReservedCostQuota {
		return fmt.Errorf("%w: cost exposure sum overflows int64", ErrCostExposureExceeded)
	}
	accumulated := incurredCostQuota + pendingReservedCostQuota
	if accumulated > math.MaxInt64-proposedAttemptWorstCostQuota {
		return fmt.Errorf("%w: cost exposure sum overflows int64", ErrCostExposureExceeded)
	}
	projected := accumulated + proposedAttemptWorstCostQuota
	if projected > maxCostPerOperation {
		return fmt.Errorf(
			"%w: projected cost %d (incurred=%d + pending=%d + proposed=%d) exceeds max_cost_per_operation=%d",
			ErrCostExposureExceeded, projected, incurredCostQuota, pendingReservedCostQuota, proposedAttemptWorstCostQuota, maxCostPerOperation,
		)
	}
	return nil
}

// EstimateOperation resolves the target model revision and its published sale PriceRevision,
// bounds prompt and output token counts against maxTokensLimit and the revision's capability schema,
// and returns both the expected quota estimate and worst-case MaxChargeQuota upper bound.
func (s *PricingService) EstimateOperation(ctx context.Context, in EstimateInput) (*OperationEstimate, error) {
	if s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	if in.EstimatedPromptTokens < 0 || in.ExpectedCompletionTokens < 0 || in.CacheReadTokens < 0 {
		return nil, fmt.Errorf("%w: token counts must be non-negative", ErrInvalidInput)
	}
	if in.EstimatedPromptTokens > maxEstimateTokensLimit {
		return nil, fmt.Errorf("%w: estimated_prompt_tokens %d exceeds limit %d", ErrInvalidInput, in.EstimatedPromptTokens, maxEstimateTokensLimit)
	}
	if in.CacheReadTokens > maxEstimateTokensLimit {
		return nil, fmt.Errorf("%w: cache_read_tokens %d exceeds limit %d", ErrInvalidInput, in.CacheReadTokens, maxEstimateTokensLimit)
	}
	if in.ExpectedCompletionTokens > maxEstimateTokensLimit {
		return nil, fmt.Errorf("%w: expected_completion_tokens %d exceeds limit %d", ErrInvalidInput, in.ExpectedCompletionTokens, maxEstimateTokensLimit)
	}

	catalogModel, modelRev, err := s.resolveEstimateModelRevision(ctx, in)
	if err != nil {
		return nil, err
	}
	if modelRev.SalePriceRevisionID <= 0 {
		return nil, fmt.Errorf("%w: model revision %s has no sale price revision", ErrPricingNotReady, modelRev.PublicID)
	}

	var saleRev PriceRevision
	if err := s.db.WithContext(ctx).Where("id = ?", modelRev.SalePriceRevisionID).First(&saleRev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: sale price revision %d not found", ErrPricingNotReady, modelRev.SalePriceRevisionID)
		}
		return nil, err
	}
	if saleRev.Kind != PriceKindSale || saleRev.Status != PriceStatusPublished {
		return nil, fmt.Errorf("%w: sale price revision %s is not published", ErrPricingNotReady, saleRev.PublicID)
	}

	assumptions := make([]string, 0, 4)
	schemaMaxTokens := extractMaxTokensFromCapabilitySchema(modelRev.CapabilitySchema, in.Operation, in.Scenario)
	tokenCeiling := maxEstimateTokensLimit
	if schemaMaxTokens > 0 && schemaMaxTokens < tokenCeiling {
		tokenCeiling = schemaMaxTokens
	}

	var maxOutTokens int64
	if in.MaxTokens != nil {
		if *in.MaxTokens < 0 || *in.MaxTokens > tokenCeiling {
			return nil, fmt.Errorf("%w: max_tokens %d must be between 0 and %d", ErrInvalidInput, *in.MaxTokens, tokenCeiling)
		}
		maxOutTokens = *in.MaxTokens
	} else if schemaMaxTokens > 0 {
		maxOutTokens = schemaMaxTokens
		assumptions = append(assumptions, fmt.Sprintf("max_tokens defaulted to %d from capability_schema", schemaMaxTokens))
	} else {
		maxOutTokens = defaultEstimateMaxOutputTokens
		assumptions = append(assumptions, fmt.Sprintf("max_tokens defaulted to %d", defaultEstimateMaxOutputTokens))
	}

	expectedOutTokens := in.ExpectedCompletionTokens
	if expectedOutTokens > tokenCeiling {
		return nil, fmt.Errorf("%w: expected_completion_tokens %d exceeds limit %d", ErrInvalidInput, expectedOutTokens, tokenCeiling)
	}
	if expectedOutTokens > maxOutTokens {
		if in.MaxTokens != nil {
			return nil, fmt.Errorf("%w: expected_completion_tokens %d exceeds max_tokens %d", ErrInvalidInput, expectedOutTokens, maxOutTokens)
		}
		maxOutTokens = expectedOutTokens
		assumptions = append(assumptions, fmt.Sprintf("max_tokens raised to match expected_completion_tokens=%d", expectedOutTokens))
	}
	if expectedOutTokens == 0 {
		assumptions = append(assumptions, "expected_completion_tokens=0 (prompt-only expected estimate)")
	}

	qpu := effectiveQuotaPerUnit(saleRev.QuotaPerUnit)
	isTaskExpr := isTaskUsageExpression(saleRev.Unit, saleRev.Expression)

	baseUsage := UsageEstimateInput{
		PromptTokens:     in.EstimatedPromptTokens,
		CacheReadTokens:  in.CacheReadTokens,
		ContextLength:    in.EstimatedPromptTokens,
		ImageCount:       in.ImageCount,
		Headers:          in.Headers,
		Body:             in.Body,
		TaskUsage:        in.TaskUsage,
		TaskUsageBilling: isTaskExpr,
		QuotaPerUnit:     qpu,
		RoundingMode:     saleRev.RoundingMode,
		MinChargeQuota:   saleRev.MinChargeQuota,
	}

	expectedUsage := baseUsage
	expectedUsage.CompletionTokens = expectedOutTokens
	expectedRes, err := s.EvaluateExpressionQuota(saleRev.Expression, expectedUsage)
	if err != nil {
		return nil, err
	}

	worstUsage := baseUsage
	worstUsage.CompletionTokens = maxOutTokens
	worstRes, err := s.EvaluateExpressionQuota(saleRev.Expression, worstUsage)
	if err != nil {
		return nil, err
	}
	if expectedRes.Clamped || worstRes.Clamped {
		return nil, fmt.Errorf("%w: estimated quota saturated int32 safety boundary", ErrInvalidInput)
	}

	maxChargeQuota := max(worstRes.Quota, expectedRes.Quota)

	return &OperationEstimate{
		ModelPublicID:            catalogModel.PublicModelID,
		RevisionPublicID:         modelRev.PublicID,
		SalePriceRevisionID:      saleRev.ID,
		SalePriceRevisionPubID:   saleRev.PublicID,
		ExpressionVersion:        saleRev.ExpressionVersion,
		Currency:                 saleRev.Currency,
		QuotaPerUnit:             qpu,
		EstimatedQuota:           expectedRes.Quota,
		MaxChargeQuota:           maxChargeQuota,
		EstimatedTier:            expectedRes.TierName,
		MaxChargeTier:            worstRes.TierName,
		BoundedPromptTokens:      in.EstimatedPromptTokens,
		BoundedExpectedOutTokens: expectedOutTokens,
		BoundedMaxOutTokens:      maxOutTokens,
		Clamped:                  false,
		Assumptions:              assumptions,
	}, nil
}

// GenerateMarginSummary aggregates maas_charge_records (sale vs cost) over [fromUnix, toUnix)
// per organization and catalog model, computing gross margin (sale - cost) and flagging
// negative-margin models/bindings for commercial watchdog inspection.
func (s *PricingService) GenerateMarginSummary(ctx context.Context, fromUnix, toUnix int64) (*MarginSummaryReport, error) {
	if s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	if fromUnix >= toUnix {
		return nil, fmt.Errorf("%w: from_unix (%d) must be less than to_unix (%d)", ErrInvalidInput, fromUnix, toUnix)
	}

	var records []ChargeRecord
	if err := s.db.WithContext(ctx).
		Where("created_at >= ? AND created_at < ?", fromUnix, toUnix).
		Order("id ASC").
		Limit(maxMarginSummaryRows).
		Find(&records).Error; err != nil {
		return nil, err
	}

	opIDSet := make(map[int64]struct{})
	attemptIDSet := make(map[int64]struct{})
	for _, rec := range records {
		if rec.OperationID > 0 {
			opIDSet[rec.OperationID] = struct{}{}
		}
		if rec.AttemptID > 0 {
			attemptIDSet[rec.AttemptID] = struct{}{}
		}
	}

	opsByID, err := s.loadOperationsByIDs(ctx, opIDSet)
	if err != nil {
		return nil, err
	}
	attemptsByID, err := s.loadAttemptsByIDs(ctx, attemptIDSet)
	if err != nil {
		return nil, err
	}

	type bucketKey struct {
		orgID          int64
		catalogModelID int64
		requestedModel string
	}
	type bucketAgg struct {
		item       MarginSummaryItem
		bindingSet map[int64]struct{}
	}

	buckets := make(map[bucketKey]*bucketAgg)
	report := &MarginSummaryReport{
		FromUnix:            fromUnix,
		ToUnix:              toUnix,
		Items:               make([]MarginSummaryItem, 0),
		NegativeMarginItems: make([]MarginSummaryItem, 0),
	}

	for _, rec := range records {
		var (
			catalogModelID int64
			requestedModel string
		)
		if op, ok := opsByID[rec.OperationID]; ok {
			catalogModelID = op.CatalogModelID
			requestedModel = op.RequestedModel
		}
		key := bucketKey{
			orgID:          rec.OrganizationID,
			catalogModelID: catalogModelID,
			requestedModel: requestedModel,
		}
		agg, ok := buckets[key]
		if !ok {
			agg = &bucketAgg{
				item: MarginSummaryItem{
					OrganizationID: rec.OrganizationID,
					CatalogModelID: catalogModelID,
					RequestedModel: requestedModel,
				},
				bindingSet: make(map[int64]struct{}),
			}
			buckets[key] = agg
		}
		agg.item.RecordCount++
		if attempt, ok := attemptsByID[rec.AttemptID]; ok && attempt.BindingID > 0 {
			agg.bindingSet[attempt.BindingID] = struct{}{}
		}

		switch rec.RecordType {
		case ChargeTypeSale:
			agg.item.SaleQuota += rec.AmountQuota
			report.TotalSaleQuota += rec.AmountQuota
		case ChargeTypeCost:
			agg.item.CostQuota += rec.AmountQuota
			report.TotalCostQuota += rec.AmountQuota
		case ChargeTypeAdjustment:
			agg.item.AdjustmentQuota += rec.AmountQuota
			report.TotalAdjustmentQuota += rec.AmountQuota
		}
	}

	report.TotalMarginQuota = report.TotalSaleQuota - report.TotalCostQuota - report.TotalAdjustmentQuota

	for _, agg := range buckets {
		if len(agg.bindingSet) > 0 {
			bindingIDs := make([]int64, 0, len(agg.bindingSet))
			for bid := range agg.bindingSet {
				bindingIDs = append(bindingIDs, bid)
			}
			slices.Sort(bindingIDs)
			agg.item.BindingIDs = bindingIDs
		}
		agg.item.GrossMarginQuota = agg.item.SaleQuota - agg.item.CostQuota - agg.item.AdjustmentQuota
		switch {
		case agg.item.SaleQuota > 0:
			agg.item.MarginRate = float64(agg.item.GrossMarginQuota) / float64(agg.item.SaleQuota)
		case agg.item.GrossMarginQuota < 0:
			agg.item.MarginRate = -1.0
		default:
			agg.item.MarginRate = 0
		}
		agg.item.NegativeMargin = agg.item.GrossMarginQuota < 0
		report.Items = append(report.Items, agg.item)
		if agg.item.NegativeMargin {
			report.NegativeMarginItems = append(report.NegativeMarginItems, agg.item)
		}
	}

	sortMarginItems := func(a, b MarginSummaryItem) int {
		if c := cmp.Compare(a.OrganizationID, b.OrganizationID); c != 0 {
			return c
		}
		if c := cmp.Compare(a.CatalogModelID, b.CatalogModelID); c != 0 {
			return c
		}
		return cmp.Compare(a.RequestedModel, b.RequestedModel)
	}
	slices.SortFunc(report.Items, sortMarginItems)
	slices.SortFunc(report.NegativeMarginItems, sortMarginItems)

	return report, nil
}

func (s *PricingService) validateExpressionForRevision(exprStr, unit string, quotaPerUnit int64, roundingMode string, minChargeQuota int64) error {
	if minChargeQuota < 0 || minChargeQuota > int64(common.MaxWalletQuota) {
		return fmt.Errorf("%w: min_charge_quota must be between 0 and %d", ErrInvalidInput, int64(common.MaxWalletQuota))
	}
	if _, err := billingexpr.CompileFromCache(exprStr); err != nil {
		return fmt.Errorf("%w: invalid billing expression: %v", ErrInvalidInput, err)
	}

	usedUsageKeys := billingexpr.UsedUsageKeys(exprStr)
	isTaskExpr := isTaskUsageExpression(unit, exprStr)
	if len(usedUsageKeys) > 0 && billingexpr.UsesChatQuantities(exprStr) {
		return fmt.Errorf("%w: billing expression cannot mix task usage u() with chat token quantities", ErrInvalidInput)
	}
	if isTaskExpr {
		if billingexpr.UsesFixedPricing(exprStr) {
			return fmt.Errorf("%w: fixed() is not supported for task usage expressions", ErrInvalidInput)
		}
		return nil
	}

	maxReasonableQuotaFloat := maxReasonableUSDPerMillionTokens * float64(quotaPerUnit)
	magnitudeProbes := []pricingProbeScenario{
		{name: "small_smoke", promptTokens: 1_000, completionTokens: 1_000, contextLength: 1_000},
		{name: "one_million_prompt", promptTokens: 1_000_000, completionTokens: 0, contextLength: 1_000_000},
		{name: "one_million_completion", promptTokens: 0, completionTokens: 1_000_000, contextLength: 1_000_000},
	}
	usedVars := billingexpr.UsedVars(exprStr)
	if usedVars["ai"] {
		magnitudeProbes = append(magnitudeProbes, pricingProbeScenario{
			name:             "one_million_audio_input",
			audioInputTokens: 1_000_000,
			contextLength:    1_000_000,
		})
	}
	if usedVars["ao"] {
		magnitudeProbes = append(magnitudeProbes, pricingProbeScenario{
			name:              "one_million_audio_output",
			audioOutputTokens: 1_000_000,
			contextLength:     1_000_000,
		})
	}
	for _, probe := range magnitudeProbes {
		res, err := s.EvaluateExpressionQuota(exprStr, UsageEstimateInput{
			PromptTokens:           probe.promptTokens,
			CompletionTokens:       probe.completionTokens,
			AudioInputTokens:       probe.audioInputTokens,
			AudioOutputTokens:      probe.audioOutputTokens,
			ContextLength:          probe.contextLength,
			ExclusiveSubcategories: probe.audioInputTokens > 0 || probe.audioOutputTokens > 0,
			QuotaPerUnit:           quotaPerUnit,
			RoundingMode:           roundingMode,
			MinChargeQuota:         minChargeQuota,
		})
		if err != nil {
			return fmt.Errorf("expression smoke test failed on %s: %w", probe.name, err)
		}
		if res.Clamped || res.RawQuota > maxReasonableQuotaFloat {
			return fmt.Errorf(
				"%w: price magnitude anomaly on %s (raw_quota=%.2f exceeds ceiling %.2f; check $/1M-token vs $/token unit)",
				ErrInvalidInput, probe.name, res.RawQuota, maxReasonableQuotaFloat,
			)
		}
	}
	return nil
}

func (s *PricingService) resolveEstimateModelRevision(ctx context.Context, in EstimateInput) (*CatalogModel, *ModelRevision, error) {
	if revPubID := strings.TrimSpace(in.RevisionPublicID); revPubID != "" {
		if !in.AllowUnpublished {
			return nil, nil, fmt.Errorf("%w: arbitrary revision_id estimation requires authorized access", ErrForbidden)
		}
		var rev ModelRevision
		if err := s.db.WithContext(ctx).Where("public_id = ?", revPubID).First(&rev).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil, ErrNotFound
			}
			return nil, nil, err
		}
		var mdl CatalogModel
		if err := s.db.WithContext(ctx).Where("id = ? AND status = ?", rev.CatalogModelID, CatalogStatusActive).First(&mdl).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil, ErrNotFound
			}
			return nil, nil, err
		}
		return &mdl, &rev, nil
	}

	modelKey := strings.TrimSpace(in.ModelPublicID)
	if modelKey == "" {
		return nil, nil, fmt.Errorf("%w: model_id or revision_id is required", ErrInvalidInput)
	}

	var mdl CatalogModel
	err := s.db.WithContext(ctx).
		Where("(public_id = ? OR model_key_hash = ?) AND status = ?", modelKey, SHA256Hex(modelKey), CatalogStatusActive).
		First(&mdl).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}

	var revID int64
	if in.UsePreview {
		if !in.AllowUnpublished {
			return nil, nil, fmt.Errorf("%w: preview revision estimation requires authorized access", ErrForbidden)
		}
		if mdl.PreviewRevisionID <= 0 {
			return nil, nil, ErrPreviewNotReady
		}
		revID = mdl.PreviewRevisionID
	} else {
		if mdl.ActiveRevisionID <= 0 {
			return nil, nil, ErrPricingNotReady
		}
		revID = mdl.ActiveRevisionID
	}

	var rev ModelRevision
	if err := s.db.WithContext(ctx).Where("id = ?", revID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	if !in.AllowUnpublished && rev.Lifecycle != RevisionLifecyclePublished {
		return nil, nil, fmt.Errorf("%w: model revision %s is not published", ErrPricingNotReady, rev.PublicID)
	}
	return &mdl, &rev, nil
}

func (s *PricingService) loadOperationsByIDs(ctx context.Context, idSet map[int64]struct{}) (map[int64]Operation, error) {
	result := make(map[int64]Operation, len(idSet))
	if len(idSet) == 0 {
		return result, nil
	}
	ids := make([]int64, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for start := 0; start < len(ids); start += maxSQLInChunkSize {
		end := min(start+maxSQLInChunkSize, len(ids))
		var chunk []Operation
		if err := s.db.WithContext(ctx).Where("id IN ?", ids[start:end]).Find(&chunk).Error; err != nil {
			return nil, err
		}
		for _, op := range chunk {
			result[op.ID] = op
		}
	}
	return result, nil
}

func (s *PricingService) loadAttemptsByIDs(ctx context.Context, idSet map[int64]struct{}) (map[int64]OperationAttempt, error) {
	result := make(map[int64]OperationAttempt, len(idSet))
	if len(idSet) == 0 {
		return result, nil
	}
	ids := make([]int64, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for start := 0; start < len(ids); start += maxSQLInChunkSize {
		end := min(start+maxSQLInChunkSize, len(ids))
		var chunk []OperationAttempt
		if err := s.db.WithContext(ctx).Where("id IN ?", ids[start:end]).Find(&chunk).Error; err != nil {
			return nil, err
		}
		for _, att := range chunk {
			result[att.ID] = att
		}
	}
	return result, nil
}

func validateUsageEstimateInput(u UsageEstimateInput) error {
	if u.PromptTokens < 0 ||
		u.CompletionTokens < 0 ||
		u.ContextLength < 0 ||
		u.CacheReadTokens < 0 ||
		u.CacheCreationTokens < 0 ||
		u.CacheCreation1h < 0 ||
		u.CacheCreation12h < 0 ||
		u.ImageInputTokens < 0 ||
		u.ImageCacheTokens < 0 ||
		u.ImageOutputTokens < 0 ||
		u.AudioInputTokens < 0 ||
		u.AudioOutputTokens < 0 {
		return fmt.Errorf("%w: token counts must be non-negative", ErrInvalidInput)
	}
	if u.QuotaPerUnit < 0 {
		return fmt.Errorf("%w: quota_per_unit must be positive", ErrInvalidInput)
	}
	if u.MinChargeQuota < 0 || u.MinChargeQuota > int64(common.MaxWalletQuota) {
		return fmt.Errorf("%w: min_charge_quota must be between 0 and %d", ErrInvalidInput, int64(common.MaxWalletQuota))
	}
	return nil
}

func effectiveQuotaPerUnit(qpu int64) int64 {
	if qpu <= 0 {
		return DefaultQuotaPerUnit
	}
	return qpu
}

func isTaskUsageUnit(unit string) bool {
	return unit == PriceUnitTask || unit == PriceUnitVideo
}

// isTaskUsageExpression determines whether a price revision evaluates on direct USD task-usage
// scale (TaskUsageBilling = true) versus $/1M-token scale (TaskUsageBilling = false).
// PriceUnitAudio supports both modes: expressions referencing u(...) use task-usage scale,
// while token-variable expressions (p/c/ai/ao) use $/1M-token scale.
func isTaskUsageExpression(unit, exprStr string) bool {
	return isTaskUsageUnit(NormalizeASCIIKey(unit)) || len(billingexpr.UsedUsageKeys(exprStr)) > 0
}

func extractMaxTokensFromCapabilitySchema(rawSchema, operation, scenario string) int64 {
	if strings.TrimSpace(rawSchema) == "" {
		return 0
	}
	var doc map[string]any
	if err := common.UnmarshalJsonStr(rawSchema, &doc); err != nil {
		return 0
	}

	if ops, ok := doc["operations"].([]any); ok {
		for _, rawOp := range ops {
			opMap, ok := rawOp.(map[string]any)
			if !ok {
				continue
			}
			opName, _ := opMap["operation"].(string)
			scName, _ := opMap["scenario"].(string)
			if operation != "" && opName != operation {
				continue
			}
			if scenario != "" && scName != scenario {
				continue
			}
			if params, ok := opMap["parameters"].(map[string]any); ok {
				for _, paramName := range []string{"max_completion_tokens", "max_tokens", "max_output_tokens"} {
					if paramSpec, ok := params[paramName].(map[string]any); ok {
						if maxVal, ok := parseBoundedPositiveInt64(paramSpec["max"]); ok {
							return maxVal
						}
					}
				}
			}
		}
	}

	if constraints, ok := doc["constraints"].(map[string]any); ok {
		for _, key := range []string{"max_output_tokens", "max_completion_tokens", "max_tokens"} {
			if maxVal, ok := parseBoundedPositiveInt64(constraints[key]); ok {
				return maxVal
			}
		}
	}
	return 0
}

func parseBoundedPositiveInt64(v any) (int64, bool) {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return 0, false
	}
	rounded, clamp := common.QuotaRoundChecked(f)
	if clamp != nil || rounded <= 0 {
		return 0, false
	}
	return int64(rounded), true
}
