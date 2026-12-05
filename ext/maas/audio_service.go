package maas

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	// MaxTTSInputCharacters strictly bounds billable TTS input length (in UTF-8 runes).
	MaxTTSInputCharacters int64 = 100_000
	// MaxASRAudioBytes strictly bounds uploaded ASR audio payload size (25 MiB).
	MaxASRAudioBytes int64 = 25 * 1024 * 1024
	// MaxASRAudioDurationSeconds strictly bounds billable ASR audio duration (2 hours).
	MaxASRAudioDurationSeconds int64 = 7200

	defaultAudioReservationTTL    = 15 * time.Minute
	defaultASREstimateBytesPerSec = int64(16_000)
	defaultAudioJobMaxTries       = 5
	maxAsyncAudioJobBodyBytes     = 56 * 1024
)

// ValidateAudioHeaderSanity verifies that an audio payload is non-empty, does not carry
// obvious non-audio content (HTML, JSON, XML, PNG, JPEG, GIF, PDF, ZIP, ELF, WEBP, AVI, HEIC/AVIF),
// and matches the audio container/codec implied by declaredMime (or carries a recognized audio
// magic signature when declaredMime is empty or generic).
func ValidateAudioHeaderSanity(declaredMime string, headerBytes []byte) error {
	if len(headerBytes) == 0 {
		return fmt.Errorf("%w: audio payload must not be empty", ErrInvalidInput)
	}

	normMime := normalizeAudioMime(declaredMime)

	// Reject binary non-audio containers/images/executables for all MIME types.
	if nonAudioKind := detectBinaryNonAudioMagic(headerBytes); nonAudioKind != "" {
		return fmt.Errorf("%w: audio payload appears to be non-audio content (%s)", ErrInvalidInput, nonAudioKind)
	}

	// Raw uncompressed PCM (audio/pcm, audio/l16) has no container header and sample bytes
	// can legitimately start with '{' or '[', so allow it before text/JSON inspection.
	if isRawPCMMime(normMime) {
		return nil
	}

	if nonAudioKind := detectTextNonAudioMagic(headerBytes); nonAudioKind != "" {
		return fmt.Errorf("%w: audio payload appears to be non-audio content (%s)", ErrInvalidInput, nonAudioKind)
	}

	detectedFormat := detectAudioMagicFormat(headerBytes)

	if normMime == "" || normMime == "application/octet-stream" || normMime == "binary/octet-stream" || normMime == "audio/*" {
		if detectedFormat == "" {
			return fmt.Errorf("%w: audio payload must carry a recognized audio header when mime type is generic or unspecified", ErrInvalidInput)
		}
		return nil
	}

	declaredFamily, allowedMime := declaredAudioFormatFamily(normMime)
	if !allowedMime {
		return fmt.Errorf("%w: unsupported declared audio mime type %q", ErrInvalidInput, declaredMime)
	}
	if declaredFamily == "" {
		// Unstructured or raw audio MIME with no container magic header.
		return nil
	}
	if detectedFormat == "" {
		return fmt.Errorf("%w: audio header does not match declared mime %q", ErrInvalidInput, declaredMime)
	}
	if !audioFormatMatchesDeclared(declaredFamily, detectedFormat) {
		return fmt.Errorf("%w: declared audio mime %q (%s) does not match detected format %q", ErrInvalidInput, declaredMime, declaredFamily, detectedFormat)
	}
	return nil
}

func isRawPCMMime(normMime string) bool {
	return normMime == "audio/pcm" || normMime == "audio/l16"
}

func audioFormatMatchesDeclared(declaredFamily, detectedFormat string) bool {
	if declaredFamily == detectedFormat {
		return true
	}
	// AAC may be carried as raw ADTS/ADIF or wrapped inside an MP4/M4A ftyp container.
	if declaredFamily == "aac" && detectedFormat == "mp4" {
		return true
	}
	return false
}

func normalizeAudioMime(raw string) string {
	mimeType, _, _ := strings.Cut(raw, ";")
	return strings.ToLower(strings.TrimSpace(mimeType))
}

func declaredAudioFormatFamily(normMime string) (family string, allowed bool) {
	switch normMime {
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/vnd.wave":
		return "wav", true
	case "audio/mpeg", "audio/mp3", "audio/x-mp3", "audio/mpeg3":
		return "mp3", true
	case "audio/aac", "audio/x-aac":
		return "aac", true
	case "audio/ogg", "application/ogg", "audio/opus", "audio/vorbis":
		return "ogg", true
	case "audio/flac", "audio/x-flac":
		return "flac", true
	case "audio/webm", "video/webm", "audio/x-matroska", "video/x-matroska":
		return "webm", true
	case "audio/mp4", "audio/m4a", "audio/x-m4a", "video/mp4", "audio/3gpp":
		return "mp4", true
	default:
		if strings.HasPrefix(normMime, "audio/") {
			return "", true
		}
		return "", false
	}
}

func isNonAudioFtypBrand(brand []byte) bool {
	if len(brand) < 4 {
		return false
	}
	switch strings.ToLower(string(brand[0:4])) {
	case "heic", "heix", "avif", "avis", "mif1":
		return true
	default:
		return false
	}
}

func detectAudioMagicFormat(header []byte) string {
	if len(header) >= 12 && bytes.Equal(header[0:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WAVE")) {
		return "wav"
	}
	if len(header) >= 4 && bytes.Equal(header[0:4], []byte("OggS")) {
		return "ogg"
	}
	if len(header) >= 4 && bytes.Equal(header[0:4], []byte("fLaC")) {
		return "flac"
	}
	if len(header) >= 4 && header[0] == 0x1A && header[1] == 0x45 && header[2] == 0xDF && header[3] == 0xA3 {
		return "webm"
	}
	if len(header) >= 8 && bytes.Equal(header[4:8], []byte("ftyp")) {
		if len(header) >= 12 && isNonAudioFtypBrand(header[8:12]) {
			return ""
		}
		return "mp4"
	}
	if len(header) >= 4 && bytes.Equal(header[0:4], []byte("ADIF")) {
		return "aac"
	}
	if len(header) >= 2 && header[0] == 0xFF && (header[1] == 0xF1 || header[1] == 0xF9 || header[1] == 0xF0 || header[1] == 0xF8) {
		return "aac"
	}
	// Allow leading zero-padding for MP3 frames / ID3 tags and require valid MPEG audio sync
	// (rejecting reserved version bits 0b01 and reserved layer bits 0b00 such as 0xFF 0xE0).
	trimmedZero := bytes.TrimLeft(header, "\x00")
	if len(trimmedZero) >= 3 && bytes.Equal(trimmedZero[0:3], []byte("ID3")) {
		return "mp3"
	}
	if len(trimmedZero) >= 2 && trimmedZero[0] == 0xFF &&
		(trimmedZero[1]&0xE0) == 0xE0 &&
		(trimmedZero[1]&0x18) != 0x08 &&
		(trimmedZero[1]&0x06) != 0x00 {
		return "mp3"
	}
	return ""
}

func detectBinaryNonAudioMagic(header []byte) string {
	// Binary non-audio container/image/document signatures.
	if len(header) >= 4 && header[0] == 0x89 && header[1] == 'P' && header[2] == 'N' && header[3] == 'G' {
		return "png"
	}
	if len(header) >= 3 && header[0] == 0xFF && header[1] == 0xD8 && header[2] == 0xFF {
		return "jpeg"
	}
	if len(header) >= 6 && (bytes.Equal(header[0:6], []byte("GIF87a")) || bytes.Equal(header[0:6], []byte("GIF89a"))) {
		return "gif"
	}
	if len(header) >= 5 && bytes.Equal(header[0:5], []byte("%PDF-")) {
		return "pdf"
	}
	if len(header) >= 4 && header[0] == 'P' && header[1] == 'K' && header[2] == 0x03 && header[3] == 0x04 {
		return "zip"
	}
	if len(header) >= 4 && header[0] == 0x7F && header[1] == 'E' && header[2] == 'L' && header[3] == 'F' {
		return "elf"
	}
	if len(header) >= 12 && bytes.Equal(header[0:4], []byte("RIFF")) && !bytes.Equal(header[8:12], []byte("WAVE")) {
		if bytes.Equal(header[8:12], []byte("WEBP")) {
			return "webp"
		}
		if bytes.Equal(header[8:12], []byte("AVI ")) {
			return "avi"
		}
	}
	if len(header) >= 12 && bytes.Equal(header[4:8], []byte("ftyp")) && isNonAudioFtypBrand(header[8:12]) {
		return strings.ToLower(string(header[8:12]))
	}
	return ""
}

func detectTextNonAudioMagic(header []byte) string {
	// Text-based non-audio payloads (HTML, XML, JSON) ignoring leading UTF-8 BOM and whitespace.
	trimmed := bytes.TrimPrefix(header, []byte{0xEF, 0xBB, 0xBF})
	trimmed = bytes.TrimLeft(trimmed, " \t\r\n")
	if len(trimmed) == 0 {
		return ""
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		return "json"
	}
	lowerPrefix := strings.ToLower(string(trimmed[:min(len(trimmed), 16)]))
	for _, prefix := range []string{"<html", "<!doc", "<head", "<body", "<script", "<?xml", "<svg"} {
		if strings.HasPrefix(lowerPrefix, prefix) {
			return "html_or_xml"
		}
	}
	return ""
}

// AdmitAudioInput defines parameters for admitting a P5 audio synthesis (TTS) or transcription (ASR) operation.
type AdmitAudioInput struct {
	Principal            MaaSPrincipal
	ModelID              string
	Operation            string
	Scenario             string
	RequestID            string
	RootRequestID        string
	ParentRequestID      string
	PayloadHash          string
	IdempotencyKey       string
	InputCharacters      int64
	AudioDurationSeconds int64
	AudioBytes           int64
	Voice                string
	Format               string
	InputAssetIDs        []string
	Headers              map[string]string
	Body                 []byte
	Async                bool
}

// SettleAudioInput defines parameters for settling a completed P5 audio operation.
type SettleAudioInput struct {
	OrganizationID        int64
	OperationID           int64
	AttemptID             int64
	ExpectedVersion       int
	ProviderRequestID     string
	HTTPStatus            int
	LatencyMs             int64
	ActualCharacters      int64
	ActualDurationSeconds int64
	PromptTokens          int64
	CompletionTokens      int64
	AudioInputTokens      int64
	AudioOutputTokens     int64
	OutputAudioBytes      int64
	PartialOutput         bool
	Headers               map[string]string
	Body                  []byte
}

// AdmitAudioOperation validates principal/policy/key-scope authorization, enforces TTS character
// or ASR byte/duration bounds, verifies and locks input assets (when provided) with lockForUpdate,
// evaluates audio pricing, reserves funds, and persists Operation + Attempt #1 + OperationAsset links.
func (s *JobService) AdmitAudioOperation(ctx context.Context, input AdmitAudioInput) (*AdmittedLanguageOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	if err := verifyImageInvokePrincipal(ctx, db, input.Principal); err != nil {
		return nil, err
	}

	opName := strings.TrimSpace(input.Operation)
	if !isAudioOperation(opName) {
		return nil, fmt.Errorf("%w: operation %q is not ready for P5 audio admission", ErrInvocationNotReady, opName)
	}
	scenario := strings.TrimSpace(input.Scenario)
	if scenario == "" {
		scenario = DefaultScenario
	}
	if !IsValidScenario(scenario) {
		return nil, fmt.Errorf("%w: invalid scenario %q", ErrInvalidInput, scenario)
	}
	modelKey := strings.TrimSpace(input.ModelID)
	if modelKey == "" {
		return nil, fmt.Errorf("%w: model_id is required", ErrInvalidInput)
	}
	payloadHash := strings.TrimSpace(input.PayloadHash)
	if payloadHash == "" {
		return nil, fmt.Errorf("%w: payload_hash is required", ErrInvalidInput)
	}
	idemKey := strings.TrimSpace(input.IdempotencyKey)
	if input.Async && idemKey == "" {
		return nil, fmt.Errorf("%w: idempotency_key is required for async audio jobs", ErrInvalidInput)
	}
	if input.Async && len(input.Body) > maxAsyncAudioJobBodyBytes {
		return nil, fmt.Errorf("%w: async audio job request body exceeds %d bytes", ErrInvalidInput, maxAsyncAudioJobBodyBytes)
	}

	nowUnix := s.currentTime().UTC().Unix()
	orderedInputAssetIDs, err := normalizeInputAssetIDs(input.InputAssetIDs)
	if err != nil {
		return nil, err
	}
	var preloadedAssets []Asset
	if len(orderedInputAssetIDs) > 0 {
		preloadedAssets, err = loadAndValidateInputAssets(db, input.Principal.OrganizationID, input.Principal.ProjectID, orderedInputAssetIDs, nowUnix, false)
		if err != nil {
			return nil, err
		}
	}

	var (
		reservedChars    int64
		reservedDuration int64
		promptTokens     int64
		taskUsage        map[string]any
		assumption       string
	)
	switch opName {
	case OperationAudioSynthesize:
		if input.InputCharacters < 1 || input.InputCharacters > MaxTTSInputCharacters {
			return nil, fmt.Errorf("%w: input_characters %d must be between 1 and %d", ErrInvalidInput, input.InputCharacters, MaxTTSInputCharacters)
		}
		reservedChars = input.InputCharacters
		promptTokens = reservedChars
		taskUsage = map[string]any{
			"characters":     float64(reservedChars),
			"tts_characters": float64(reservedChars),
			"seconds":        float64(0),
			"audio_seconds":  float64(0),
			"minutes":        float64(0),
		}
		assumption = fmt.Sprintf("reserved_characters=%d", reservedChars)

	case OperationAudioTranscribe:
		if input.AudioBytes < 0 || input.AudioBytes > MaxASRAudioBytes {
			return nil, fmt.Errorf("%w: audio_bytes %d must be between 0 and %d", ErrInvalidInput, input.AudioBytes, MaxASRAudioBytes)
		}
		if input.AudioDurationSeconds < 0 {
			return nil, fmt.Errorf("%w: audio_duration_seconds %d must be non-negative", ErrInvalidInput, input.AudioDurationSeconds)
		}
		if input.AudioDurationSeconds > MaxASRAudioDurationSeconds {
			return nil, fmt.Errorf("%w: audio_duration_seconds %d exceeds limit %d", ErrInvalidInput, input.AudioDurationSeconds, MaxASRAudioDurationSeconds)
		}
		if input.AudioDurationSeconds > 0 {
			reservedDuration = input.AudioDurationSeconds
		} else {
			reservedDuration = estimateASRDurationSeconds(input.AudioBytes, preloadedAssets)
		}
		taskUsage = map[string]any{
			"characters":     float64(0),
			"tts_characters": float64(0),
			"seconds":        float64(reservedDuration),
			"audio_seconds":  float64(reservedDuration),
			"minutes":        float64(reservedDuration) / 60.0,
		}
		assumption = fmt.Sprintf("reserved_duration_seconds=%d", reservedDuration)
	}

	var model CatalogModel
	if err := db.Where("(public_id = ? OR model_key_hash = ?) AND status = ?", modelKey, SHA256Hex(modelKey), CatalogStatusActive).
		First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
	}
	var prod ModelProduct
	if err := db.Where("id = ? AND status = ?", model.ProductID, CatalogStatusActive).First(&prod).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load model product: %v", ErrMaaSUnavailable, err)
	}

	policy, err := findProjectModelPolicy(ctx, db, input.Principal.OrganizationID, input.Principal.ProjectID, model.ID)
	if err != nil {
		return nil, err
	}
	if policy == nil || policy.Status != PolicyStatusActive {
		return nil, fmt.Errorf("%w: model %q is not enabled for project", ErrForbidden, model.PublicModelID)
	}
	target := OperationScenario{Operation: opName, Scenario: scenario}
	if input.Principal.IsProjectKey() {
		allowedSet, allowed := intersectPolicyWithKeyScope(policy, input.Principal, model.PublicID)
		if !allowed {
			return nil, fmt.Errorf("%w: project key scope does not authorize model %q", ErrForbidden, model.PublicModelID)
		}
		if _, ok := allowedSet[target]; !ok {
			return nil, fmt.Errorf("%w: operation scenario (%s, %s) is not permitted by policy and key scope", ErrForbidden, opName, scenario)
		}
	} else {
		policyScenarios, parseErr := policy.ParseOperationScenarios()
		if parseErr != nil || !slices.Contains(policyScenarios, target) {
			return nil, fmt.Errorf("%w: operation scenario (%s, %s) is not permitted by project policy", ErrForbidden, opName, scenario)
		}
	}

	if model.ActiveRevisionID <= 0 {
		return nil, fmt.Errorf("%w: model %q has no active published revision", ErrInvocationNotReady, model.PublicModelID)
	}
	var rev ModelRevision
	if err := db.Where("id = ? AND catalog_model_id = ?", model.ActiveRevisionID, model.ID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: active revision not found", ErrInvocationNotReady)
		}
		return nil, fmt.Errorf("%w: load active revision: %v", ErrMaaSUnavailable, err)
	}
	if rev.Lifecycle != RevisionLifecyclePublished {
		return nil, fmt.Errorf("%w: active revision %s is in lifecycle %q", ErrInvocationNotReady, rev.PublicID, rev.Lifecycle)
	}
	validatedSchema, err := ValidateCapabilitySchema(rev.SchemaVersion, rev.CapabilitySchema)
	if err != nil || rev.SchemaHash != validatedSchema.SchemaHash {
		return nil, fmt.Errorf("%w: active revision %s capability schema is invalid", ErrInvocationNotReady, rev.PublicID)
	}
	if !slices.Contains(validatedSchema.OperationScenarios, target) {
		return nil, fmt.Errorf("%w: revision %s does not declare (%s, %s)", ErrInvocationNotReady, rev.PublicID, opName, scenario)
	}

	if rev.SalePriceRevisionID <= 0 {
		return nil, fmt.Errorf("%w: revision %s has no sale price revision", ErrPricingNotReady, rev.PublicID)
	}
	var saleRev PriceRevision
	if err := db.Where("id = ?", rev.SalePriceRevisionID).First(&saleRev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: sale price revision %d not found", ErrPricingNotReady, rev.SalePriceRevisionID)
		}
		return nil, fmt.Errorf("%w: load sale price revision: %v", ErrMaaSUnavailable, err)
	}
	if saleRev.Kind != PriceKindSale || saleRev.Status != PriceStatusPublished {
		return nil, fmt.Errorf("%w: sale price revision %s is not published", ErrPricingNotReady, saleRev.PublicID)
	}

	bindings, verifByBinding, err := loadRevisionBindingsAndVerifications(ctx, db, rev.ID)
	if err != nil {
		return nil, err
	}

	var (
		selectedBinding  *EndpointBinding
		selectedCostRev  *PriceRevision
		hadVerifiedRoute bool
	)
	for i := range bindings {
		b := bindings[i]
		if b.Status != BindingStatusActive {
			continue
		}
		declared, parseErr := UnmarshalOperationScenarios(b.OperationScenarios)
		if parseErr != nil || !slices.Contains(declared, target) {
			continue
		}
		if !hasValidTrustedEvidence(b, rev.SchemaHash, target, verifByBinding[b.ID], nowUnix) {
			continue
		}
		hadVerifiedRoute = true
		if b.CostPriceRevisionID <= 0 {
			continue
		}
		var costRev PriceRevision
		if err := db.Where("id = ?", b.CostPriceRevisionID).First(&costRev).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return nil, fmt.Errorf("%w: load cost price revision: %v", ErrMaaSUnavailable, err)
		}
		if costRev.Kind != PriceKindCost || costRev.Status != PriceStatusPublished {
			continue
		}
		selectedBinding = &b
		selectedCostRev = &costRev
		break
	}
	if selectedBinding == nil || selectedCostRev == nil {
		if hadVerifiedRoute {
			return nil, fmt.Errorf("%w: no active verified binding has a published cost price revision", ErrPricingNotReady)
		}
		return nil, fmt.Errorf("%w: no active binding with valid contract_test evidence for (%s, %s)", ErrInvocationNotReady, opName, scenario)
	}

	saleIsTaskExpr := isTaskUsageExpression(saleRev.Unit, saleRev.Expression)
	saleEval, err := s.pricingSvc.EvaluateExpressionQuota(saleRev.Expression, UsageEstimateInput{
		PromptTokens:     promptTokens,
		ContextLength:    promptTokens,
		Headers:          input.Headers,
		Body:             input.Body,
		TaskUsage:        taskUsage,
		TaskUsageBilling: saleIsTaskExpr,
		QuotaPerUnit:     effectiveQuotaPerUnit(saleRev.QuotaPerUnit),
		RoundingMode:     saleRev.RoundingMode,
		MinChargeQuota:   saleRev.MinChargeQuota,
	})
	if err != nil {
		return nil, err
	}
	if saleEval.Clamped {
		return nil, fmt.Errorf("%w: estimated audio quota saturated int32 safety boundary", ErrInvalidInput)
	}
	if saleEval.Quota <= 0 {
		return nil, fmt.Errorf("%w: computed max_charge_quota must be positive", ErrInvalidInput)
	}
	estimate := &OperationEstimate{
		ModelPublicID:          model.PublicModelID,
		RevisionPublicID:       rev.PublicID,
		SalePriceRevisionID:    saleRev.ID,
		SalePriceRevisionPubID: saleRev.PublicID,
		ExpressionVersion:      saleRev.ExpressionVersion,
		Currency:               saleRev.Currency,
		QuotaPerUnit:           effectiveQuotaPerUnit(saleRev.QuotaPerUnit),
		EstimatedQuota:         saleEval.Quota,
		MaxChargeQuota:         saleEval.Quota,
		EstimatedTier:          saleEval.TierName,
		MaxChargeTier:          saleEval.TierName,
		BoundedPromptTokens:    promptTokens,
		Assumptions:            []string{assumption},
	}

	costIsTaskExpr := isTaskUsageExpression(selectedCostRev.Unit, selectedCostRev.Expression)
	worstCostRes, err := s.pricingSvc.EvaluateExpressionQuota(selectedCostRev.Expression, UsageEstimateInput{
		PromptTokens:     promptTokens,
		ContextLength:    promptTokens,
		Headers:          input.Headers,
		Body:             input.Body,
		TaskUsage:        taskUsage,
		TaskUsageBilling: costIsTaskExpr,
		QuotaPerUnit:     effectiveQuotaPerUnit(selectedCostRev.QuotaPerUnit),
		RoundingMode:     selectedCostRev.RoundingMode,
		MinChargeQuota:   selectedCostRev.MinChargeQuota,
	})
	if err != nil {
		return nil, err
	}
	if worstCostRes.Clamped {
		return nil, fmt.Errorf("%w: worst-case cost estimate saturated safety boundary", ErrCostExposureExceeded)
	}

	maxCostPerOp := selectedBinding.MaxCostPerOperation
	if maxCostPerOp == 0 && selectedCostRev.MaxCostPerOperation > 0 {
		maxCostPerOp = selectedCostRev.MaxCostPerOperation
	}
	if maxCostPerOp > 0 {
		if err := s.pricingSvc.CheckCostExposure(0, 0, worstCostRes.Quota, maxCostPerOp); err != nil {
			return nil, err
		}
	}

	admissionSnapshotBytes, err := common.Marshal(map[string]any{
		"model_public_id":           model.PublicModelID,
		"revision_public_id":        rev.PublicID,
		"sale_price_revision_id":    saleRev.ID,
		"max_charge_quota":          estimate.MaxChargeQuota,
		"estimated_quota":           estimate.EstimatedQuota,
		"reserved_characters":       reservedChars,
		"reserved_duration_seconds": reservedDuration,
		"audio_bytes":               input.AudioBytes,
		"voice":                     strings.TrimSpace(input.Voice),
		"format":                    strings.TrimSpace(input.Format),
		"input_asset_ids":           orderedInputAssetIDs,
		"async":                     input.Async,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal admission snapshot: %v", ErrMaaSUnavailable, err)
	}

	op, replayed, err := s.opSvc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID:     input.Principal.OrganizationID,
		ProjectID:          input.Principal.ProjectID,
		ProjectKeyID:       input.Principal.ProjectKeyID,
		ActorUserID:        input.Principal.ActorUserID,
		RootRequestID:      input.RootRequestID,
		RequestID:          input.RequestID,
		ParentRequestID:    input.ParentRequestID,
		OperationType:      opName,
		Scenario:           scenario,
		RequestedModel:     model.PublicModelID,
		CatalogModelID:     model.ID,
		ResolvedRevisionID: rev.ID,
		SalePriceRevID:     saleRev.ID,
		PayloadHash:        payloadHash,
		MaxChargeQuota:     estimate.MaxChargeQuota,
		AdmissionSnapshot:  string(admissionSnapshotBytes),
		IdempotencyKey:     idemKey,
	})
	if err != nil {
		return nil, err
	}

	if replayed {
		return s.loadReplayedAdmission(ctx, db, op, *estimate, *selectedBinding)
	}

	reserveBizKey := fmt.Sprintf("reserve:op:%d", op.ID)
	reservation, _, err := s.ledgerSvc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    reserveBizKey,
		OrganizationID: op.OrganizationID,
		OperationID:    op.ID,
		AmountQuota:    estimate.MaxChargeQuota,
		ExpiresAt:      nowUnix + int64(defaultAudioReservationTTL.Seconds()),
	})
	if err != nil {
		_ = s.compensateFailedAdmission(ctx, db, op, ErrorCode(err), "", "")
		return nil, err
	}

	costSnapshotBytes, err := common.Marshal(map[string]any{
		"cost_price_revision_id":        selectedCostRev.ID,
		"cost_price_revision_public_id": selectedCostRev.PublicID,
		"expression":                    selectedCostRev.Expression,
		"currency":                      selectedCostRev.Currency,
		"quota_per_unit":                effectiveQuotaPerUnit(selectedCostRev.QuotaPerUnit),
		"estimated_cost_quota":          worstCostRes.Quota,
		"reserved_characters":           reservedChars,
		"reserved_duration_seconds":     reservedDuration,
	})
	if err != nil {
		if compErr := s.compensateFailedAdmission(
			ctx,
			db,
			op,
			ErrorCode(ErrMaaSUnavailable),
			fmt.Sprintf("release:op:%d:admit_abort", op.ID),
			"cost_snapshot_marshal_failed",
		); compErr != nil {
			return nil, compErr
		}
		return nil, fmt.Errorf("%w: marshal cost snapshot: %v", ErrMaaSUnavailable, err)
	}

	attempt, err := s.opSvc.CreateAttemptBeforeDispatch(ctx, CreateAttemptInput{
		OperationID:        op.ID,
		RetryNo:            0,
		FallbackNo:         0,
		BindingID:          selectedBinding.ID,
		ChannelID:          selectedBinding.ChannelID,
		CostPriceRevID:     selectedCostRev.ID,
		EstimatedCostQuota: worstCostRes.Quota,
		CostSnapshot:       string(costSnapshotBytes),
		NextRunAt:          nowUnix,
	})
	if err != nil {
		if compErr := s.compensateFailedAdmission(
			ctx,
			db,
			op,
			ErrorCode(err),
			fmt.Sprintf("release:op:%d:attempt_failed", op.ID),
			"create_attempt_failed",
		); compErr != nil {
			return nil, compErr
		}
		return nil, err
	}

	if len(orderedInputAssetIDs) > 0 || input.Async {
		if finalizeErr := db.Transaction(func(tx *gorm.DB) error {
			if len(orderedInputAssetIDs) > 0 {
				lockedAssets, err := loadAndValidateInputAssets(tx, input.Principal.OrganizationID, input.Principal.ProjectID, orderedInputAssetIDs, nowUnix, true)
				if err != nil {
					return err
				}
				for pos, asset := range lockedAssets {
					if err := s.assetSvc.AttachOperationAssetTx(tx, op.ID, asset.ID, OperationAssetRoleInput, pos, attempt.ID); err != nil {
						return err
					}
				}
			}
			if input.Async {
				execPayloadBytes, err := common.Marshal(AudioJobExecutionRequest{
					OperationID:          op.ID,
					AttemptID:            attempt.ID,
					OrganizationID:       op.OrganizationID,
					ProjectID:            op.ProjectID,
					BindingID:            selectedBinding.ID,
					ChannelID:            selectedBinding.ChannelID,
					UpstreamModel:        selectedBinding.UpstreamModel,
					Operation:            opName,
					Scenario:             scenario,
					InputCharacters:      reservedChars,
					AudioDurationSeconds: reservedDuration,
					Voice:                strings.TrimSpace(input.Voice),
					Format:               strings.TrimSpace(input.Format),
					InputAssetIDs:        orderedInputAssetIDs,
					RequestBody:          string(input.Body),
				})
				if err != nil {
					return fmt.Errorf("%w: marshal audio job execute outbox payload: %v", ErrMaaSUnavailable, err)
				}
				if len(execPayloadBytes) > maxOperationTextBytes {
					return fmt.Errorf("%w: async audio job outbox payload exceeds %d bytes", ErrInvalidInput, maxOperationTextBytes)
				}
				outboxEvt := OutboxEvent{
					EventKey:      fmt.Sprintf("maas.job.audio.execute:op:%d:attempt:%d", op.ID, attempt.ID),
					AggregateType: "operation",
					AggregateID:   op.ID,
					EventType:     OutboxEventTypeAudioJobExecute,
					Destination:   outboxDestinationInternal,
					Payload:       string(execPayloadBytes),
					State:         OutboxStatePending,
					MaxAttempts:   defaultAudioJobMaxTries,
					NextRunAt:     nowUnix,
					LeaseVersion:  1,
					CreatedAt:     nowUnix,
					UpdatedAt:     nowUnix,
				}
				if err := tx.Create(&outboxEvt).Error; err != nil {
					return fmt.Errorf("%w: enqueue audio job execute outbox event: %w", ErrMaaSUnavailable, err)
				}
			}
			return nil
		}); finalizeErr != nil {
			if compErr := s.compensateFailedAdmission(
				ctx,
				db,
				op,
				ErrorCode(finalizeErr),
				fmt.Sprintf("release:op:%d:finalize_admit_failed", op.ID),
				"finalize_audio_admission_failed",
			); compErr != nil {
				return nil, compErr
			}
			return nil, finalizeErr
		}
	}

	var refreshedOp Operation
	if err := db.Where("id = ?", op.ID).First(&refreshedOp).Error; err == nil {
		op = &refreshedOp
	}

	return &AdmittedLanguageOperation{
		Operation:   *op,
		Attempt:     *attempt,
		Binding:     *selectedBinding,
		Reservation: *reservation,
		Estimate:    *estimate,
		Replayed:    false,
	}, nil
}

// SettleAudioOperation atomically settles a completed audio operation in a single DB transaction
// (following global lock order: BillingAccount -> FundReservation -> BudgetPeriod -> Operation -> OperationAttempt),
// bounding ActualCharacters / ActualDurationSeconds (with fallback to reserved quantities when
// upstream omits usage <= 0 or reports out-of-range values), recording PartialOutput and normalized
// usage in UsageEvent, supporting expired-reservation shortfall fallback, and invalidating the job status cache.
func (s *JobService) SettleAudioOperation(ctx context.Context, input SettleAudioInput) (*SettledLanguageOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.OrganizationID <= 0 || input.OperationID <= 0 || input.AttemptID <= 0 {
		return nil, fmt.Errorf("%w: organization_id, operation_id, and attempt_id are required", ErrInvalidInput)
	}
	if input.LatencyMs < 0 ||
		input.PromptTokens < 0 ||
		input.CompletionTokens < 0 ||
		input.AudioInputTokens < 0 ||
		input.AudioOutputTokens < 0 ||
		input.OutputAudioBytes < 0 {
		return nil, fmt.Errorf("%w: latency, token counts, and output_audio_bytes must be non-negative", ErrInvalidInput)
	}

	var op Operation
	if err := db.Where("id = ? AND organization_id = ?", input.OperationID, input.OrganizationID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load operation: %v", ErrMaaSUnavailable, err)
	}
	if !isAudioOperation(op.OperationType) {
		return nil, fmt.Errorf("%w: operation %d (%s) is not an audio operation", ErrConflict, op.ID, op.OperationType)
	}
	alreadySettled := op.ExecutionState == ExecStateSucceeded &&
		(op.FundingState == FundingStateSettled || op.FundingState == FundingStateReconciliationRequired)
	if !alreadySettled {
		if slices.Contains(validTerminalExecStates, op.ExecutionState) {
			return nil, fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, op.ID, op.ExecutionState)
		}
		if input.ExpectedVersion > 0 && op.Version != int64(input.ExpectedVersion) {
			return nil, ErrVersionConflict
		}
	}

	var attempt OperationAttempt
	if err := db.Where("id = ? AND operation_id = ?", input.AttemptID, op.ID).First(&attempt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load attempt: %v", ErrMaaSUnavailable, err)
	}

	var saleRev PriceRevision
	if err := db.Where("id = ?", op.SalePriceRevID).First(&saleRev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPricingNotReady
		}
		return nil, fmt.Errorf("%w: load sale price revision: %v", ErrMaaSUnavailable, err)
	}
	var costRev PriceRevision
	if err := db.Where("id = ?", attempt.CostPriceRevID).First(&costRev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPricingNotReady
		}
		return nil, fmt.Errorf("%w: load cost price revision: %v", ErrMaaSUnavailable, err)
	}

	var (
		billableChars    int64
		billableDuration int64
		promptTokens     = input.PromptTokens
		taskUsage        map[string]any
		usageSource      = UsageSourceUpstream
		usageMap         map[string]any
	)
	switch op.OperationType {
	case OperationAudioSynthesize:
		reservedChars := extractReservedAudioChars(op.AdmissionSnapshot)
		billableChars = input.ActualCharacters
		if billableChars <= 0 || billableChars > MaxTTSInputCharacters {
			billableChars = reservedChars
			if input.ActualCharacters <= 0 {
				usageSource = UsageSourceEstimated
			}
		}
		if promptTokens == 0 {
			promptTokens = billableChars
		}
		taskUsage = map[string]any{
			"characters":     float64(billableChars),
			"tts_characters": float64(billableChars),
			"seconds":        float64(0),
			"audio_seconds":  float64(0),
			"minutes":        float64(0),
		}
		usageMap = map[string]any{
			"operation":           op.OperationType,
			"characters":          billableChars,
			"tts_characters":      billableChars,
			"reserved_characters": reservedChars,
			"prompt_tokens":       promptTokens,
			"completion_tokens":   input.CompletionTokens,
			"audio_input_tokens":  input.AudioInputTokens,
			"audio_output_tokens": input.AudioOutputTokens,
			"output_audio_bytes":  input.OutputAudioBytes,
			"partial_output":      input.PartialOutput,
		}

	case OperationAudioTranscribe:
		reservedDuration := extractReservedAudioDuration(op.AdmissionSnapshot)
		billableDuration = input.ActualDurationSeconds
		if billableDuration <= 0 || billableDuration > MaxASRAudioDurationSeconds {
			billableDuration = reservedDuration
			if input.ActualDurationSeconds <= 0 {
				usageSource = UsageSourceEstimated
			}
		}
		taskUsage = map[string]any{
			"characters":     float64(0),
			"tts_characters": float64(0),
			"seconds":        float64(billableDuration),
			"audio_seconds":  float64(billableDuration),
			"minutes":        float64(billableDuration) / 60.0,
		}
		usageMap = map[string]any{
			"operation":                 op.OperationType,
			"seconds":                   billableDuration,
			"audio_seconds":             billableDuration,
			"minutes":                   float64(billableDuration) / 60.0,
			"reserved_duration_seconds": reservedDuration,
			"prompt_tokens":             promptTokens,
			"completion_tokens":         input.CompletionTokens,
			"audio_input_tokens":        input.AudioInputTokens,
			"audio_output_tokens":       input.AudioOutputTokens,
			"output_audio_bytes":        input.OutputAudioBytes,
			"partial_output":            input.PartialOutput,
		}
	}

	usagePayloadBytes, err := common.Marshal(usageMap)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal usage snapshot: %v", ErrMaaSUnavailable, err)
	}
	usageSnapshot := string(usagePayloadBytes)

	costIsTaskExpr := isTaskUsageExpression(costRev.Unit, costRev.Expression)
	costEval, err := s.pricingSvc.EvaluateExpressionQuota(costRev.Expression, UsageEstimateInput{
		PromptTokens:      promptTokens,
		CompletionTokens:  input.CompletionTokens,
		ContextLength:     promptTokens,
		AudioInputTokens:  input.AudioInputTokens,
		AudioOutputTokens: input.AudioOutputTokens,
		Headers:           input.Headers,
		Body:              input.Body,
		TaskUsage:         taskUsage,
		TaskUsageBilling:  costIsTaskExpr,
		QuotaPerUnit:      effectiveQuotaPerUnit(costRev.QuotaPerUnit),
		RoundingMode:      costRev.RoundingMode,
		MinChargeQuota:    costRev.MinChargeQuota,
	})
	if err != nil {
		return nil, err
	}

	saleIsTaskExpr := isTaskUsageExpression(saleRev.Unit, saleRev.Expression)
	saleEval, err := s.pricingSvc.EvaluateExpressionQuota(saleRev.Expression, UsageEstimateInput{
		PromptTokens:      promptTokens,
		CompletionTokens:  input.CompletionTokens,
		ContextLength:     promptTokens,
		AudioInputTokens:  input.AudioInputTokens,
		AudioOutputTokens: input.AudioOutputTokens,
		Headers:           input.Headers,
		Body:              input.Body,
		TaskUsage:         taskUsage,
		TaskUsageBilling:  saleIsTaskExpr,
		QuotaPerUnit:      effectiveQuotaPerUnit(saleRev.QuotaPerUnit),
		RoundingMode:      saleRev.RoundingMode,
		MinChargeQuota:    saleRev.MinChargeQuota,
	})
	if err != nil {
		return nil, err
	}

	captureQuota := max(min(saleEval.Quota, op.MaxChargeQuota), int64(0))

	costPriceSnapshotBytes, err := common.Marshal(map[string]any{
		"price_revision_id":        costRev.ID,
		"price_revision_public_id": costRev.PublicID,
		"expression":               costRev.Expression,
		"currency":                 costRev.Currency,
		"quota_per_unit":           effectiveQuotaPerUnit(costRev.QuotaPerUnit),
		"tier_name":                costEval.TierName,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal cost price snapshot: %v", ErrMaaSUnavailable, err)
	}
	salePriceSnapshotBytes, err := common.Marshal(map[string]any{
		"price_revision_id":        saleRev.ID,
		"price_revision_public_id": saleRev.PublicID,
		"expression":               saleRev.Expression,
		"currency":                 saleRev.Currency,
		"quota_per_unit":           effectiveQuotaPerUnit(saleRev.QuotaPerUnit),
		"tier_name":                saleEval.TierName,
		"raw_sale_quota":           saleEval.Quota,
		"capped_to_max_charge":     saleEval.Quota > op.MaxChargeQuota,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal sale price snapshot: %v", ErrMaaSUnavailable, err)
	}

	httpStatus := input.HTTPStatus
	if httpStatus == 0 {
		httpStatus = 200
	}
	confidence := ChargeConfidenceConfirmed
	if usageSource == UsageSourceEstimated {
		confidence = ChargeConfidenceEstimated
	}
	completeAttemptIn := CompleteAttemptInput{
		AttemptID:         attempt.ID,
		SubmitState:       AttemptSubmitSucceeded,
		ProviderRequestID: input.ProviderRequestID,
		ProviderTaskID:    attempt.ProviderTaskID,
		ActualCostQuota:   costEval.Quota,
		HTTPStatus:        httpStatus,
		Billable:          true,
		UsageSnapshot:     usageSnapshot,
		PriceSnapshot:     string(costPriceSnapshotBytes),
		Currency:          costRev.Currency,
		Confidence:        confidence,
	}

	completeness := UsageCompletenessComplete
	if input.PartialOutput {
		completeness = UsageCompletenessPartial
	}
	usageEvt, err := validateUsageEventInput(RecordUsageEventInput{
		OperationID:     op.ID,
		AttemptID:       attempt.ID,
		Source:          usageSource,
		EventKey:        fmt.Sprintf("usage:op:%d:attempt:%d", op.ID, attempt.ID),
		NormalizedUsage: usageSnapshot,
		Completeness:    completeness,
	})
	if err != nil {
		return nil, err
	}

	settleBizKey := fmt.Sprintf("settle:op:%d", op.ID)
	outboxEventKey := "maas.billing.settled:" + settleBizKey
	settleIn := SettleReservationInput{
		BusinessKey:     settleBizKey,
		OrganizationID:  op.OrganizationID,
		ProjectID:       op.ProjectID,
		OperationID:     op.ID,
		AttemptID:       attempt.ID,
		PriceRevisionID: saleRev.ID,
		CaptureQuota:    captureQuota,
		UsageSnapshot:   usageSnapshot,
		PriceSnapshot:   string(salePriceSnapshotBytes),
		Confidence:      confidence,
		EmitOutboxEvent: true,
		OutboxEventKey:  outboxEventKey,
	}
	preparedSettle, err := prepareSettleReservationInput(settleIn)
	if err != nil {
		return nil, err
	}

	nowUnix := s.currentTime().UTC().Unix()
	var settledResult SettledLanguageOperation
	for txAttempt := range 2 {
		err = db.Transaction(func(tx *gorm.DB) error {
			// 1. Settle reservation (locks BillingAccount -> FundReservation -> BudgetPeriod).
			// Handles active reservations and expired-reservation shortfall fallback atomically.
			res, billingOp, saleCharge, outboxEvt, txErr := s.ledgerSvc.settleReservationTx(tx, settleIn, preparedSettle, nowUnix)
			if txErr != nil {
				return txErr
			}

			// 2. Lock Operation and transition to terminal state (strictly after BudgetPeriod).
			var lockedOp Operation
			if err := lockForUpdate(tx).Where("id = ? AND organization_id = ?", op.ID, input.OrganizationID).First(&lockedOp).Error; err != nil {
				return fmt.Errorf("%w: load operation for settled transition: %v", ErrMaaSUnavailable, err)
			}
			if !isAudioOperation(lockedOp.OperationType) {
				return fmt.Errorf("%w: operation %d (%s) is not an audio operation", ErrConflict, lockedOp.ID, lockedOp.OperationType)
			}
			opAlreadySettled := lockedOp.ExecutionState == ExecStateSucceeded &&
				(lockedOp.FundingState == FundingStateSettled || lockedOp.FundingState == FundingStateReconciliationRequired)
			if !opAlreadySettled {
				if slices.Contains(validTerminalExecStates, lockedOp.ExecutionState) {
					return fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, lockedOp.ID, lockedOp.ExecutionState)
				}
				if input.ExpectedVersion > 0 && lockedOp.Version != int64(input.ExpectedVersion) {
					return ErrVersionConflict
				}
				fundingState := FundingStateSettled
				if billingOp.UncoveredQuota > 0 {
					fundingState = FundingStateReconciliationRequired
				}
				updateRes := tx.Model(&Operation{}).
					Where("id = ? AND version = ?", lockedOp.ID, lockedOp.Version).
					Updates(map[string]any{
						"execution_state": ExecStateSucceeded,
						"delivery_state":  DeliveryStateReady,
						"funding_state":   fundingState,
						"latency_ms":      input.LatencyMs,
						"error_code":      "",
						"version":         lockedOp.Version + 1,
						"updated_at":      nowUnix,
					})
				if updateRes.Error != nil {
					return fmt.Errorf("%w: mark operation settled: %v", ErrMaaSUnavailable, updateRes.Error)
				}
				if updateRes.RowsAffected == 0 {
					return ErrVersionConflict
				}
				lockedOp.ExecutionState = ExecStateSucceeded
				lockedOp.DeliveryState = DeliveryStateReady
				lockedOp.FundingState = fundingState
				lockedOp.LatencyMs = input.LatencyMs
				lockedOp.ErrorCode = ""
				lockedOp.Version++
				lockedOp.UpdatedAt = nowUnix
			}

			// 3. Complete OperationAttempt and append cost ChargeRecord on the same tx.
			completedAttempt, costCharge, txErr := completeAttemptTx(tx, &lockedOp, completeAttemptIn, nowUnix)
			if txErr != nil {
				return txErr
			}

			// 4. Append UsageEvent idempotently on the same tx.
			usageEvent, txErr := recordUsageEventTx(tx, usageEvt, nowUnix)
			if txErr != nil {
				return txErr
			}

			var outboxVal OutboxEvent
			if outboxEvt != nil {
				outboxVal = *outboxEvt
			}
			settledResult = SettledLanguageOperation{
				Operation:       lockedOp,
				Attempt:         *completedAttempt,
				UsageEvent:      *usageEvent,
				Reservation:     *res,
				SaleCharge:      *saleCharge,
				CostCharge:      costCharge,
				BillingOp:       *billingOp,
				OutboxEvent:     outboxVal,
				CapturedQuota:   billingOp.AppliedQuota,
				ReleasedQuota:   res.ReleasedQuota,
				ActualCostQuota: costEval.Quota,
			}
			return nil
		})
		if err == nil {
			InvalidateJobStatusCache(ctx, settledResult.Operation.OrganizationID, settledResult.Operation.ProjectID, settledResult.Operation.PublicID)
			return &settledResult, nil
		}
		if txAttempt == 0 && isUniqueConstraintError(err) {
			continue
		}
		return nil, err
	}
	InvalidateJobStatusCache(ctx, settledResult.Operation.OrganizationID, settledResult.Operation.ProjectID, settledResult.Operation.PublicID)
	return &settledResult, nil
}

// estimateASRDurationSeconds derives a bounded duration estimate (in seconds) from audio byte size
// or preloaded input asset metadata, saturating header-derived values at MaxASRAudioDurationSeconds
// per .agents/rules/billing.md.
func estimateASRDurationSeconds(audioBytes int64, preloadedAssets []Asset) int64 {
	if audioBytes > 0 {
		estimated := max(audioBytes/defaultASREstimateBytesPerSec, int64(1))
		return min(estimated, MaxASRAudioDurationSeconds)
	}
	var totalSec int64
	for _, asset := range preloadedAssets {
		if asset.DurationMs > 0 {
			sec := (asset.DurationMs + 999) / 1000
			if sec > MaxASRAudioDurationSeconds-totalSec {
				return MaxASRAudioDurationSeconds
			}
			totalSec += sec
			continue
		}
		if asset.SizeBytes > 0 {
			sec := max(asset.SizeBytes/defaultASREstimateBytesPerSec, int64(1))
			if sec > MaxASRAudioDurationSeconds-totalSec {
				return MaxASRAudioDurationSeconds
			}
			totalSec += sec
		}
	}
	if totalSec <= 0 {
		return 1
	}
	return min(totalSec, MaxASRAudioDurationSeconds)
}

func extractReservedAudioChars(admissionSnapshot string) int64 {
	if strings.TrimSpace(admissionSnapshot) == "" {
		return 1
	}
	var snap struct {
		ReservedCharacters int64 `json:"reserved_characters"`
	}
	if err := common.UnmarshalJsonStr(admissionSnapshot, &snap); err != nil {
		return 1
	}
	if snap.ReservedCharacters < 1 || snap.ReservedCharacters > MaxTTSInputCharacters {
		return 1
	}
	return snap.ReservedCharacters
}

func extractReservedAudioDuration(admissionSnapshot string) int64 {
	if strings.TrimSpace(admissionSnapshot) == "" {
		return 1
	}
	var snap struct {
		ReservedDurationSeconds int64 `json:"reserved_duration_seconds"`
	}
	if err := common.UnmarshalJsonStr(admissionSnapshot, &snap); err != nil {
		return 1
	}
	if snap.ReservedDurationSeconds < 1 || snap.ReservedDurationSeconds > MaxASRAudioDurationSeconds {
		return 1
	}
	return snap.ReservedDurationSeconds
}
