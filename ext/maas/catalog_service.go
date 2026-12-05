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
	"gorm.io/gorm"
)

// Canonical sentinel error aliases for the MaaS catalog and capability governance service.
var (
	ErrCatalogNotFound         = ErrNotFound
	ErrCatalogConflict         = ErrConflict
	ErrCatalogInvalidInput     = ErrInvalidInput
	ErrCatalogVersionConflict  = ErrVersionConflict
	ErrCatalogForbidden        = ErrForbidden
	ErrPreviewRevisionNotReady = ErrPreviewNotReady
	ErrPublishPricingNotReady  = ErrPricingNotReady
	ErrRevisionImmutable       = fmt.Errorf("revision is immutable: %w", ErrConflict)
)

// Canonical readiness reason codes defined by MaaS v5.0.
const (
	ReasonPreviewRevisionNotReady = "preview_revision_not_ready"
	ReasonSchemaNotValidated      = "schema_not_validated"
	ReasonRouteNotReady           = "route_not_ready"
	ReasonEvidenceNotReady        = "evidence_not_ready"
	ReasonPricingNotReady         = "pricing_not_ready"
	ReasonPriceInversion          = "price_inversion"
	ReasonFundingNotReady         = "funding_not_ready"
	ReasonDeliveryNotReady        = "delivery_not_ready"
)

func isLanguageOperation(operation string) bool {
	return operation == OperationChat || operation == OperationResponses
}

func isImageOperation(operation string) bool {
	return operation == OperationImageGenerate || operation == OperationImageEdit
}

func isVideoOperation(operation string) bool {
	return operation == OperationVideoGenerate
}

func isAudioOperation(operation string) bool {
	return operation == OperationAudioSynthesize || operation == OperationAudioTranscribe
}

func isDeliverySupportedOperation(operation string) bool {
	return isLanguageOperation(operation) || isImageOperation(operation) || isVideoOperation(operation) || isAudioOperation(operation)
}

// Readiness check statuses.
const (
	ReadinessStatusReady    = "ready"
	ReadinessStatusNotReady = "not_ready"
)

const (
	defaultPageSize                 = 20
	maxPageSize                     = 100
	maxCapabilitySchemaBytes        = 64*1024 - 1
	maxSQLInChunkSize               = 500
	defaultManualAttestationTTLSecs = 30 * 24 * 60 * 60
)

var (
	allowedSchemaTopLevelKeys = []string{
		"modalities",
		"operations",
		"constraints",
		"media_limits",
	}
	allowedOperationKeys = []string{
		"operation",
		"scenario",
		"input_modalities",
		"output_modalities",
		"parameters",
		"media_limits",
	}
	allowedParameterKeys = []string{
		"type",
		"required",
		"enum",
		"min",
		"max",
		"min_length",
		"max_length",
		"default",
		"depends_on",
		"mutually_exclusive_with",
		"description",
	}
	allowedParameterTypes = []string{
		"string",
		"integer",
		"number",
		"boolean",
		"array",
		"object",
	}
	forbiddenSchemaKeywords = []string{
		"$ref",
		"$dynamicRef",
		"$remoteRef",
		"$schema",
		"$defs",
		"definitions",
		"allOf",
		"anyOf",
		"oneOf",
		"not",
	}
)

// ValidatedCapabilitySchema holds the normalized, hashed result of ValidateCapabilitySchema.
type ValidatedCapabilitySchema struct {
	SchemaVersion      int
	CanonicalJSON      string
	SchemaHash         string
	OperationScenarios []OperationScenario
	Modalities         []string
}

// ValidateCapabilitySchema validates a capability-v1 JSON schema, rejects unsupported JSON Schema
// keywords (including remote $ref), validates atomic modalities and operation_scenarios, and returns
// a deterministic canonical JSON representation and SHA-256 hash that incorporates schemaVersion.
func ValidateCapabilitySchema(schemaVersion int, rawSchema string) (*ValidatedCapabilitySchema, error) {
	if schemaVersion <= 0 {
		return nil, fmt.Errorf("%w: schema_version must be >= 1", ErrCatalogInvalidInput)
	}
	if len(rawSchema) > maxCapabilitySchemaBytes {
		return nil, fmt.Errorf("%w: capability_schema exceeds %d bytes", ErrCatalogInvalidInput, maxCapabilitySchemaBytes)
	}
	trimmed := strings.TrimSpace(rawSchema)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: capability_schema must not be empty", ErrCatalogInvalidInput)
	}

	var root map[string]any
	if err := common.UnmarshalJsonStr(trimmed, &root); err != nil {
		return nil, fmt.Errorf("%w: invalid capability_schema JSON: %v", ErrCatalogInvalidInput, err)
	}
	if root == nil {
		return nil, fmt.Errorf("%w: capability_schema must be a JSON object", ErrCatalogInvalidInput)
	}
	if err := rejectForbiddenSchemaKeywords(root); err != nil {
		return nil, err
	}
	for key := range root {
		if !slices.Contains(allowedSchemaTopLevelKeys, key) {
			return nil, fmt.Errorf("%w: unsupported top-level schema keyword %q", ErrCatalogInvalidInput, key)
		}
	}
	if rawConstraints, exists := root["constraints"]; exists {
		if _, ok := rawConstraints.(map[string]any); !ok {
			return nil, fmt.Errorf("%w: constraints must be a JSON object", ErrCatalogInvalidInput)
		}
	}
	if rawMediaLimits, exists := root["media_limits"]; exists {
		if _, ok := rawMediaLimits.(map[string]any); !ok {
			return nil, fmt.Errorf("%w: media_limits must be a JSON object", ErrCatalogInvalidInput)
		}
	}

	modalitySet := make(map[string]struct{})
	if rawModalities, exists := root["modalities"]; exists {
		mods, err := validateModalitySlice(rawModalities, "modalities")
		if err != nil {
			return nil, err
		}
		if len(mods) == 0 {
			return nil, fmt.Errorf("%w: modalities must not be empty when specified", ErrCatalogInvalidInput)
		}
		for _, m := range mods {
			modalitySet[m] = struct{}{}
		}
	}

	rawOps, exists := root["operations"]
	if !exists {
		return nil, fmt.Errorf("%w: capability_schema requires operations array", ErrCatalogInvalidInput)
	}
	opsSlice, ok := rawOps.([]any)
	if !ok || len(opsSlice) == 0 {
		return nil, fmt.Errorf("%w: capability_schema operations must be a non-empty array", ErrCatalogInvalidInput)
	}

	scenarios := make([]OperationScenario, 0, len(opsSlice))
	opObjects := make([]map[string]any, 0, len(opsSlice))
	for i, rawOp := range opsSlice {
		opObj, ok := rawOp.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: operations[%d] must be an object", ErrCatalogInvalidInput, i)
		}
		for key := range opObj {
			if !slices.Contains(allowedOperationKeys, key) {
				return nil, fmt.Errorf("%w: operations[%d] has unsupported keyword %q", ErrCatalogInvalidInput, i, key)
			}
		}
		opName, ok := opObj["operation"].(string)
		if !ok || !IsValidOperation(opName) {
			return nil, fmt.Errorf("%w: operations[%d] has invalid operation %v", ErrCatalogInvalidInput, i, opObj["operation"])
		}
		scName, ok := opObj["scenario"].(string)
		if !ok || !IsValidScenario(scName) {
			return nil, fmt.Errorf("%w: operations[%d] has invalid scenario %v", ErrCatalogInvalidInput, i, opObj["scenario"])
		}
		if inMods, hasIn := opObj["input_modalities"]; hasIn {
			mods, err := validateModalitySlice(inMods, fmt.Sprintf("operations[%d].input_modalities", i))
			if err != nil {
				return nil, err
			}
			sortedIn := make([]any, len(mods))
			for j, m := range mods {
				sortedIn[j] = m
				modalitySet[m] = struct{}{}
			}
			opObj["input_modalities"] = sortedIn
		}
		if outMods, hasOut := opObj["output_modalities"]; hasOut {
			mods, err := validateModalitySlice(outMods, fmt.Sprintf("operations[%d].output_modalities", i))
			if err != nil {
				return nil, err
			}
			sortedOut := make([]any, len(mods))
			for j, m := range mods {
				sortedOut[j] = m
				modalitySet[m] = struct{}{}
			}
			opObj["output_modalities"] = sortedOut
		}
		if rawMediaLimits, hasMediaLimits := opObj["media_limits"]; hasMediaLimits {
			if _, ok := rawMediaLimits.(map[string]any); !ok {
				return nil, fmt.Errorf("%w: operations[%d].media_limits must be a JSON object", ErrCatalogInvalidInput, i)
			}
		}
		if rawParams, hasParams := opObj["parameters"]; hasParams {
			if err := validateSchemaParameters(rawParams, i); err != nil {
				return nil, err
			}
		}
		scenarios = append(scenarios, OperationScenario{
			Operation: opName,
			Scenario:  scName,
		})
		opObjects = append(opObjects, opObj)
	}

	normalizedScenarios, err := NormalizeOperationScenarios(scenarios)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCatalogInvalidInput, err)
	}

	slices.SortFunc(opObjects, func(a, b map[string]any) int {
		aOp, _ := a["operation"].(string)
		bOp, _ := b["operation"].(string)
		if c := cmp.Compare(aOp, bOp); c != 0 {
			return c
		}
		aSc, _ := a["scenario"].(string)
		bSc, _ := b["scenario"].(string)
		return cmp.Compare(aSc, bSc)
	})
	canonicalOps := make([]any, len(opObjects))
	for i := range opObjects {
		canonicalOps[i] = opObjects[i]
	}

	canonicalRoot := make(map[string]any, len(root))
	for k, v := range root {
		canonicalRoot[k] = v
	}
	canonicalRoot["operations"] = canonicalOps

	modalities := make([]string, 0, len(modalitySet))
	for m := range modalitySet {
		modalities = append(modalities, m)
	}
	slices.Sort(modalities)
	if _, hasTopModalities := canonicalRoot["modalities"]; hasTopModalities {
		sortedTop := make([]any, len(modalities))
		for i, m := range modalities {
			sortedTop[i] = m
		}
		canonicalRoot["modalities"] = sortedTop
	}

	canonicalJSON, err := marshalCanonicalJSON(canonicalRoot)
	if err != nil {
		return nil, fmt.Errorf("%w: canonicalize capability_schema: %v", ErrCatalogInvalidInput, err)
	}
	if len(canonicalJSON) > maxCapabilitySchemaBytes {
		return nil, fmt.Errorf("%w: capability_schema exceeds %d bytes", ErrCatalogInvalidInput, maxCapabilitySchemaBytes)
	}
	schemaHash := SHA256Hex(fmt.Sprintf("v%d:%s", schemaVersion, canonicalJSON))

	return &ValidatedCapabilitySchema{
		SchemaVersion:      schemaVersion,
		CanonicalJSON:      canonicalJSON,
		SchemaHash:         schemaHash,
		OperationScenarios: normalizedScenarios,
		Modalities:         modalities,
	}, nil
}

func rejectForbiddenSchemaKeywords(v any) error {
	switch node := v.(type) {
	case map[string]any:
		for k, child := range node {
			if slices.Contains(forbiddenSchemaKeywords, k) {
				return fmt.Errorf("%w: forbidden schema keyword %q", ErrCatalogInvalidInput, k)
			}
			if err := rejectForbiddenSchemaKeywords(child); err != nil {
				return err
			}
		}
	case []any:
		for _, elem := range node {
			if err := rejectForbiddenSchemaKeywords(elem); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateModalitySlice(raw any, fieldPath string) ([]string, error) {
	arr, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: %s must be an array", ErrCatalogInvalidInput, fieldPath)
	}
	seen := make(map[string]struct{}, len(arr))
	result := make([]string, 0, len(arr))
	for _, elem := range arr {
		s, ok := elem.(string)
		if !ok || !IsValidModality(s) {
			return nil, fmt.Errorf("%w: %s contains invalid modality %v", ErrCatalogInvalidInput, fieldPath, elem)
		}
		if _, dup := seen[s]; dup {
			return nil, fmt.Errorf("%w: %s contains duplicate modality %q", ErrCatalogInvalidInput, fieldPath, s)
		}
		seen[s] = struct{}{}
		result = append(result, s)
	}
	slices.Sort(result)
	return result, nil
}

func validateSchemaParameters(raw any, opIdx int) error {
	params, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("%w: operations[%d].parameters must be an object", ErrCatalogInvalidInput, opIdx)
	}
	for paramName, rawSpec := range params {
		if strings.TrimSpace(paramName) == "" {
			return fmt.Errorf("%w: operations[%d].parameters has empty parameter name", ErrCatalogInvalidInput, opIdx)
		}
		spec, ok := rawSpec.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: operations[%d].parameters.%s must be an object", ErrCatalogInvalidInput, opIdx, paramName)
		}
		for key := range spec {
			if !slices.Contains(allowedParameterKeys, key) {
				return fmt.Errorf("%w: operations[%d].parameters.%s has unsupported keyword %q", ErrCatalogInvalidInput, opIdx, paramName, key)
			}
		}
		paramType, ok := spec["type"].(string)
		if !ok || !slices.Contains(allowedParameterTypes, paramType) {
			return fmt.Errorf("%w: operations[%d].parameters.%s has invalid type %v", ErrCatalogInvalidInput, opIdx, paramName, spec["type"])
		}
		if reqVal, hasReq := spec["required"]; hasReq {
			if _, ok := reqVal.(bool); !ok {
				return fmt.Errorf("%w: operations[%d].parameters.%s.required must be boolean", ErrCatalogInvalidInput, opIdx, paramName)
			}
		}
		minVal, hasMin := spec["min"]
		maxVal, hasMax := spec["max"]
		if hasMin || hasMax {
			if paramType != "integer" && paramType != "number" {
				return fmt.Errorf("%w: operations[%d].parameters.%s min/max only allowed for integer or number types", ErrCatalogInvalidInput, opIdx, paramName)
			}
		}
		if hasMin {
			if _, ok := toFiniteFloat(minVal); !ok {
				return fmt.Errorf("%w: operations[%d].parameters.%s.min must be a finite number", ErrCatalogInvalidInput, opIdx, paramName)
			}
		}
		if hasMax {
			if _, ok := toFiniteFloat(maxVal); !ok {
				return fmt.Errorf("%w: operations[%d].parameters.%s.max must be a finite number", ErrCatalogInvalidInput, opIdx, paramName)
			}
		}
		if hasMin && hasMax {
			minF, _ := toFiniteFloat(minVal)
			maxF, _ := toFiniteFloat(maxVal)
			if minF > maxF {
				return fmt.Errorf("%w: operations[%d].parameters.%s min (%v) > max (%v)", ErrCatalogInvalidInput, opIdx, paramName, minF, maxF)
			}
		}
		minLenVal, hasMinLen := spec["min_length"]
		maxLenVal, hasMaxLen := spec["max_length"]
		var minLen, maxLen int64
		if hasMinLen {
			var ok bool
			minLen, ok = toNonNegativeInt(minLenVal)
			if !ok {
				return fmt.Errorf("%w: operations[%d].parameters.%s.min_length must be a non-negative integer", ErrCatalogInvalidInput, opIdx, paramName)
			}
		}
		if hasMaxLen {
			var ok bool
			maxLen, ok = toNonNegativeInt(maxLenVal)
			if !ok {
				return fmt.Errorf("%w: operations[%d].parameters.%s.max_length must be a non-negative integer", ErrCatalogInvalidInput, opIdx, paramName)
			}
		}
		if hasMinLen && hasMaxLen && minLen > maxLen {
			return fmt.Errorf("%w: operations[%d].parameters.%s min_length (%d) > max_length (%d)", ErrCatalogInvalidInput, opIdx, paramName, minLen, maxLen)
		}
		if enumVal, hasEnum := spec["enum"]; hasEnum {
			enumArr, ok := enumVal.([]any)
			if !ok || len(enumArr) == 0 {
				return fmt.Errorf("%w: operations[%d].parameters.%s.enum must be a non-empty array", ErrCatalogInvalidInput, opIdx, paramName)
			}
		}
		for _, relKey := range []string{"depends_on", "mutually_exclusive_with"} {
			if relVal, hasRel := spec[relKey]; hasRel {
				relArr, ok := relVal.([]any)
				if !ok || len(relArr) == 0 {
					return fmt.Errorf("%w: operations[%d].parameters.%s.%s must be a non-empty string array", ErrCatalogInvalidInput, opIdx, paramName, relKey)
				}
				for _, elem := range relArr {
					s, ok := elem.(string)
					if !ok || strings.TrimSpace(s) == "" {
						return fmt.Errorf("%w: operations[%d].parameters.%s.%s must contain non-empty strings", ErrCatalogInvalidInput, opIdx, paramName, relKey)
					}
				}
			}
		}
		if descVal, hasDesc := spec["description"]; hasDesc {
			if _, ok := descVal.(string); !ok {
				return fmt.Errorf("%w: operations[%d].parameters.%s.description must be a string", ErrCatalogInvalidInput, opIdx, paramName)
			}
		}
	}
	return nil
}

func toFiniteFloat(v any) (float64, bool) {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func toNonNegativeInt(v any) (int64, bool) {
	f, ok := toFiniteFloat(v)
	if !ok || f < 0 || math.Trunc(f) != f || f > float64(math.MaxInt64) {
		return 0, false
	}
	return int64(f), true
}

func marshalCanonicalJSON(v any) (string, error) {
	var b strings.Builder
	if err := writeCanonicalJSON(&b, v); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeCanonicalJSON(b *strings.Builder, v any) error {
	switch node := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(node))
		for k := range node {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			encodedKey, err := common.Marshal(k)
			if err != nil {
				return err
			}
			b.Write(encodedKey)
			b.WriteByte(':')
			if err := writeCanonicalJSON(b, node[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
		return nil
	case []any:
		b.WriteByte('[')
		for i, elem := range node {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanonicalJSON(b, elem); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	default:
		encoded, err := common.Marshal(node)
		if err != nil {
			return err
		}
		b.Write(encoded)
		return nil
	}
}

// BindingFingerprintInput holds the execution-relevant configuration fields used to compute
// an EndpointBinding's ConfigFingerprint. Display metadata or channel priority must NOT be included.
type BindingFingerprintInput struct {
	ChannelID             int
	UpstreamModel         string
	Protocol              string
	PluginVersionID       int64
	ProviderNamespaceHash string
	OperationScenarios    []OperationScenario
	ExecutionConfig       map[string]any
}

// ComputeBindingFingerprint produces a deterministic SHA-256 hex digest of an endpoint binding's
// execution-relevant configuration.
func ComputeBindingFingerprint(in BindingFingerprintInput) (string, error) {
	if in.ChannelID <= 0 {
		return "", fmt.Errorf("%w: channel_id must be > 0", ErrCatalogInvalidInput)
	}
	if strings.TrimSpace(in.UpstreamModel) == "" {
		return "", fmt.Errorf("%w: upstream_model must not be empty", ErrCatalogInvalidInput)
	}
	if strings.TrimSpace(in.Protocol) == "" {
		return "", fmt.Errorf("%w: protocol must not be empty", ErrCatalogInvalidInput)
	}
	if in.PluginVersionID < 0 {
		return "", fmt.Errorf("%w: plugin_version_id must be >= 0", ErrCatalogInvalidInput)
	}
	normalizedScenarios, err := NormalizeOperationScenarios(in.OperationScenarios)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrCatalogInvalidInput, err)
	}

	scenarioList := make([]any, len(normalizedScenarios))
	for i, sc := range normalizedScenarios {
		scenarioList[i] = map[string]any{
			"operation": sc.Operation,
			"scenario":  sc.Scenario,
		}
	}

	payload := map[string]any{
		"channel_id":              in.ChannelID,
		"upstream_model":          in.UpstreamModel,
		"protocol":                in.Protocol,
		"plugin_version_id":       in.PluginVersionID,
		"provider_namespace_hash": in.ProviderNamespaceHash,
		"operation_scenarios":     scenarioList,
	}
	if len(in.ExecutionConfig) > 0 {
		payload["execution_config"] = in.ExecutionConfig
	}

	canonical, err := marshalCanonicalJSON(payload)
	if err != nil {
		return "", fmt.Errorf("%w: canonicalize binding fingerprint: %v", ErrCatalogInvalidInput, err)
	}
	return SHA256Hex("binding-v1:" + canonical), nil
}

// CatalogService implements MaaS A01-A07 admin catalog & capability governance and C01-C04 catalog views.
type CatalogService struct {
	db  *gorm.DB
	now func() int64
}

// NewCatalogService constructs a CatalogService backed by db.
func NewCatalogService(db *gorm.DB) *CatalogService {
	return &CatalogService{
		db:  db,
		now: func() int64 { return time.Now().Unix() },
	}
}

func (s *CatalogService) currentTime() int64 {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now().Unix()
}

func (s *CatalogService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// --- A01: Model Products ---

// ListProductsFilter filters admin product listings.
type ListProductsFilter struct {
	DeveloperKey string
	Status       string
	Page         int
	Size         int
}

// ProductListResult holds a paginated list of ModelProduct records.
type ProductListResult struct {
	Items []ModelProduct `json:"items"`
	Total int64          `json:"total"`
	Page  int            `json:"page"`
	Size  int            `json:"size"`
}

// CreateProductInput defines inputs for creating a ModelProduct (A01).
type CreateProductInput struct {
	ProductKey   string
	Name         string
	DeveloperKey string
	Description  string
	Status       string
}

// UpdateProductInput defines CAS partial updates for a ModelProduct (A01).
type UpdateProductInput struct {
	Name                     *string
	DeveloperKey             *string
	Description              *string
	RecommendedModelID       *int64
	RecommendedModelPublicID *string
	Status                   *string
	ExpectedVersion          int64
}

// ListProducts returns a paginated list of model products for admin management (A01).
func (s *CatalogService) ListProducts(ctx context.Context, filter ListProductsFilter) (*ProductListResult, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	page, size := normalizePagination(filter.Page, filter.Size)
	q := db.Model(&ModelProduct{})
	if dev := NormalizeASCIIKey(filter.DeveloperKey); dev != "" {
		q = q.Where("developer_key = ?", dev)
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		if !IsValidCatalogStatus(status) {
			return nil, fmt.Errorf("%w: invalid status %q", ErrCatalogInvalidInput, status)
		}
		q = q.Where("status = ?", status)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("%w: count products: %v", ErrMaaSUnavailable, err)
	}
	var items []ModelProduct
	if err := q.Order("id ASC").Offset((page - 1) * size).Limit(size).Find(&items).Error; err != nil {
		return nil, fmt.Errorf("%w: list products: %v", ErrMaaSUnavailable, err)
	}
	if items == nil {
		items = []ModelProduct{}
	}
	return &ProductListResult{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	}, nil
}

// CreateProduct creates a new ModelProduct with normalized product_key and developer_key (A01).
func (s *CatalogService) CreateProduct(ctx context.Context, input CreateProductInput) (*ModelProduct, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	productKey := NormalizeASCIIKey(input.ProductKey)
	if productKey == "" || len(productKey) > 64 {
		return nil, fmt.Errorf("%w: product_key must be 1..64 ASCII characters", ErrCatalogInvalidInput)
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 128 {
		return nil, fmt.Errorf("%w: name must be 1..128 characters", ErrCatalogInvalidInput)
	}
	devKey := NormalizeASCIIKey(input.DeveloperKey)
	if devKey == "" || len(devKey) > 64 {
		return nil, fmt.Errorf("%w: developer_key must be 1..64 ASCII characters", ErrCatalogInvalidInput)
	}
	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = CatalogStatusActive
	}
	if !IsValidCatalogStatus(status) {
		return nil, fmt.Errorf("%w: invalid status %q", ErrCatalogInvalidInput, status)
	}

	pubID, err := NewPublicID(PrefixModelProduct)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMaaSUnavailable, err)
	}
	now := s.currentTime()
	product := ModelProduct{
		PublicID:           pubID,
		ProductKey:         productKey,
		Name:               name,
		DeveloperKey:       devKey,
		Description:        input.Description,
		RecommendedModelID: 0,
		Status:             status,
		Version:            1,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := db.Create(&product).Error; err != nil {
		if isUniqueConstraintError(err) {
			return nil, fmt.Errorf("%w: product_key %q already exists", ErrCatalogConflict, productKey)
		}
		return nil, fmt.Errorf("%w: create product: %v", ErrMaaSUnavailable, err)
	}
	return &product, nil
}

// UpdateProduct updates a ModelProduct with expected_version CAS and verifies recommended_model_id
// ownership (A01).
func (s *CatalogService) UpdateProduct(ctx context.Context, productPublicID string, input UpdateProductInput) (*ModelProduct, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be > 0", ErrCatalogInvalidInput)
	}
	if input.RecommendedModelID != nil && input.RecommendedModelPublicID != nil {
		return nil, fmt.Errorf("%w: specify either recommended_model_id or recommended_model_public_id, not both", ErrCatalogInvalidInput)
	}

	var updated ModelProduct
	err = db.Transaction(func(tx *gorm.DB) error {
		var existing ModelProduct
		if err := tx.Where("public_id = ?", productPublicID).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCatalogNotFound
			}
			return fmt.Errorf("%w: load product: %v", ErrMaaSUnavailable, err)
		}

		updates := map[string]any{
			"version":    gorm.Expr("version + 1"),
			"updated_at": s.currentTime(),
		}
		if input.Name != nil {
			name := strings.TrimSpace(*input.Name)
			if name == "" || len(name) > 128 {
				return fmt.Errorf("%w: name must be 1..128 characters", ErrCatalogInvalidInput)
			}
			updates["name"] = name
		}
		if input.DeveloperKey != nil {
			dev := NormalizeASCIIKey(*input.DeveloperKey)
			if dev == "" || len(dev) > 64 {
				return fmt.Errorf("%w: developer_key must be 1..64 ASCII characters", ErrCatalogInvalidInput)
			}
			updates["developer_key"] = dev
		}
		if input.Description != nil {
			updates["description"] = *input.Description
		}
		if input.Status != nil {
			if !IsValidCatalogStatus(*input.Status) {
				return fmt.Errorf("%w: invalid status %q", ErrCatalogInvalidInput, *input.Status)
			}
			updates["status"] = *input.Status
		}
		if input.RecommendedModelID != nil {
			recID := *input.RecommendedModelID
			if recID < 0 {
				return fmt.Errorf("%w: recommended_model_id must be >= 0", ErrCatalogInvalidInput)
			}
			if recID > 0 {
				var recModel CatalogModel
				if err := tx.Where("id = ?", recID).First(&recModel).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: recommended model not found", ErrCatalogInvalidInput)
					}
					return fmt.Errorf("%w: load recommended model: %v", ErrMaaSUnavailable, err)
				}
				if recModel.ProductID != existing.ID {
					return fmt.Errorf("%w: recommended model does not belong to product", ErrCatalogInvalidInput)
				}
			}
			updates["recommended_model_id"] = recID
		}
		if input.RecommendedModelPublicID != nil {
			recPubID := strings.TrimSpace(*input.RecommendedModelPublicID)
			if recPubID == "" {
				updates["recommended_model_id"] = int64(0)
			} else {
				var recModel CatalogModel
				if err := tx.Where("public_id = ?", recPubID).First(&recModel).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: recommended model %q not found", ErrCatalogInvalidInput, recPubID)
					}
					return fmt.Errorf("%w: load recommended model: %v", ErrMaaSUnavailable, err)
				}
				if recModel.ProductID != existing.ID {
					return fmt.Errorf("%w: recommended model %q does not belong to product", ErrCatalogInvalidInput, recPubID)
				}
				updates["recommended_model_id"] = recModel.ID
			}
		}

		res := tx.Model(&ModelProduct{}).
			Where("id = ? AND version = ?", existing.ID, input.ExpectedVersion).
			Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("%w: update product: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrCatalogVersionConflict
		}
		if err := tx.Where("id = ?", existing.ID).First(&updated).Error; err != nil {
			return fmt.Errorf("%w: reload product: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// --- A02: Catalog Models ---

// ListCatalogModelsFilter filters admin catalog model listings.
type ListCatalogModelsFilter struct {
	ProductID       int64
	ProductPublicID string
	Visibility      string
	Status          string
	Page            int
	Size            int
}

// CatalogModelListResult holds a paginated list of CatalogModel records.
type CatalogModelListResult struct {
	Items []CatalogModel `json:"items"`
	Total int64          `json:"total"`
	Page  int            `json:"page"`
	Size  int            `json:"size"`
}

// CreateCatalogModelInput defines inputs for creating a strict CatalogModel (A02).
type CreateCatalogModelInput struct {
	PublicModelID    string
	ProductID        int64
	ProductPublicID  string
	Visibility       string
	Status           string
	LegacyMetadataID int64
}

// UpdateCatalogModelInput defines CAS partial updates for a CatalogModel (A02).
// Setting PreviewRevisionID=0 or PreviewRevisionPublicID="" clears the preview pointer.
type UpdateCatalogModelInput struct {
	Visibility              *string
	Status                  *string
	LegacyMetadataID        *int64
	PreviewRevisionID       *int64
	PreviewRevisionPublicID *string
	ExpectedVersion         int64
}

// ListCatalogModels returns a paginated list of catalog models for admin management (A02).
func (s *CatalogService) ListCatalogModels(ctx context.Context, filter ListCatalogModelsFilter) (*CatalogModelListResult, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	page, size := normalizePagination(filter.Page, filter.Size)
	q := db.Model(&CatalogModel{})

	productID := filter.ProductID
	if productID == 0 && strings.TrimSpace(filter.ProductPublicID) != "" {
		var prod ModelProduct
		if err := db.Where("public_id = ?", strings.TrimSpace(filter.ProductPublicID)).First(&prod).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return &CatalogModelListResult{Items: []CatalogModel{}, Total: 0, Page: page, Size: size}, nil
			}
			return nil, fmt.Errorf("%w: load product: %v", ErrMaaSUnavailable, err)
		}
		productID = prod.ID
	}
	if productID > 0 {
		q = q.Where("product_id = ?", productID)
	}
	if vis := strings.TrimSpace(filter.Visibility); vis != "" {
		if !IsValidVisibility(vis) {
			return nil, fmt.Errorf("%w: invalid visibility %q", ErrCatalogInvalidInput, vis)
		}
		q = q.Where("visibility = ?", vis)
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		if !IsValidCatalogStatus(status) {
			return nil, fmt.Errorf("%w: invalid status %q", ErrCatalogInvalidInput, status)
		}
		q = q.Where("status = ?", status)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("%w: count catalog models: %v", ErrMaaSUnavailable, err)
	}
	var items []CatalogModel
	if err := q.Order("id ASC").Offset((page - 1) * size).Limit(size).Find(&items).Error; err != nil {
		return nil, fmt.Errorf("%w: list catalog models: %v", ErrMaaSUnavailable, err)
	}
	if items == nil {
		items = []CatalogModel{}
	}
	return &CatalogModelListResult{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	}, nil
}

// GetCatalogModel retrieves a single CatalogModel by public ID for admin management (A02).
func (s *CatalogService) GetCatalogModel(ctx context.Context, modelPublicID string) (*CatalogModel, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(modelPublicID)
	if id == "" {
		return nil, ErrCatalogNotFound
	}
	var model CatalogModel
	if err := db.Where("public_id = ?", id).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
	}
	return &model, nil
}

// CreateCatalogModel creates a strict CatalogModel with exact-case SHA-256 model_key_hash (A02).
func (s *CatalogService) CreateCatalogModel(ctx context.Context, input CreateCatalogModelInput) (*CatalogModel, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	publicModelID := strings.TrimSpace(input.PublicModelID)
	if publicModelID == "" || len(publicModelID) > 128 {
		return nil, fmt.Errorf("%w: public_model_id must be 1..128 characters", ErrCatalogInvalidInput)
	}
	visibility := strings.TrimSpace(input.Visibility)
	if visibility == "" {
		visibility = VisibilityPrivate
	}
	if !IsValidVisibility(visibility) {
		return nil, fmt.Errorf("%w: invalid visibility %q", ErrCatalogInvalidInput, visibility)
	}
	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = CatalogStatusActive
	}
	if !IsValidCatalogStatus(status) {
		return nil, fmt.Errorf("%w: invalid status %q", ErrCatalogInvalidInput, status)
	}

	productID := input.ProductID
	if productID <= 0 {
		prodPubID := strings.TrimSpace(input.ProductPublicID)
		if prodPubID == "" {
			return nil, fmt.Errorf("%w: product_id or product_public_id is required", ErrCatalogInvalidInput)
		}
		var prod ModelProduct
		if err := db.Where("public_id = ?", prodPubID).First(&prod).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: product %q not found", ErrCatalogNotFound, prodPubID)
			}
			return nil, fmt.Errorf("%w: load product: %v", ErrMaaSUnavailable, err)
		}
		productID = prod.ID
	} else {
		var prod ModelProduct
		if err := db.Where("id = ?", productID).First(&prod).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: product %d not found", ErrCatalogNotFound, productID)
			}
			return nil, fmt.Errorf("%w: load product: %v", ErrMaaSUnavailable, err)
		}
	}

	pubID, err := NewPublicID(PrefixCatalogModel)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMaaSUnavailable, err)
	}
	now := s.currentTime()
	model := CatalogModel{
		PublicID:          pubID,
		PublicModelID:     publicModelID,
		ModelKeyHash:      SHA256Hex(publicModelID),
		ProductID:         productID,
		PreviewRevisionID: 0,
		ActiveRevisionID:  0,
		Visibility:        visibility,
		Status:            status,
		LegacyMetadataID:  input.LegacyMetadataID,
		Version:           1,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := db.Create(&model).Error; err != nil {
		if isUniqueConstraintError(err) {
			return nil, fmt.Errorf("%w: public_model_id %q already exists", ErrCatalogConflict, publicModelID)
		}
		return nil, fmt.Errorf("%w: create catalog model: %v", ErrMaaSUnavailable, err)
	}
	return &model, nil
}

// UpdateCatalogModel updates a CatalogModel with expected_version CAS (A02).
// Setting preview_revision_id accepts only a validated revision belonging to the same model.
// It never touches active_revision_id, project policies, or project keys, and never uses preview_generation.
func (s *CatalogService) UpdateCatalogModel(ctx context.Context, modelPublicID string, input UpdateCatalogModelInput) (*CatalogModel, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be > 0", ErrCatalogInvalidInput)
	}
	if input.PreviewRevisionID != nil && input.PreviewRevisionPublicID != nil {
		return nil, fmt.Errorf("%w: specify either preview_revision_id or preview_revision_public_id, not both", ErrCatalogInvalidInput)
	}

	var updated CatalogModel
	err = db.Transaction(func(tx *gorm.DB) error {
		var existing CatalogModel
		if err := tx.Where("public_id = ?", modelPublicID).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCatalogNotFound
			}
			return fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
		}

		updates := map[string]any{
			"version":    gorm.Expr("version + 1"),
			"updated_at": s.currentTime(),
		}
		if input.Visibility != nil {
			if !IsValidVisibility(*input.Visibility) {
				return fmt.Errorf("%w: invalid visibility %q", ErrCatalogInvalidInput, *input.Visibility)
			}
			updates["visibility"] = *input.Visibility
		}
		if input.Status != nil {
			if !IsValidCatalogStatus(*input.Status) {
				return fmt.Errorf("%w: invalid status %q", ErrCatalogInvalidInput, *input.Status)
			}
			updates["status"] = *input.Status
		}
		if input.LegacyMetadataID != nil {
			if *input.LegacyMetadataID < 0 {
				return fmt.Errorf("%w: legacy_metadata_id must be >= 0", ErrCatalogInvalidInput)
			}
			updates["legacy_metadata_id"] = *input.LegacyMetadataID
		}
		if input.PreviewRevisionID != nil {
			revID := *input.PreviewRevisionID
			if revID < 0 {
				return fmt.Errorf("%w: preview_revision_id must be >= 0", ErrCatalogInvalidInput)
			}
			if revID > 0 {
				var rev ModelRevision
				if err := tx.Where("id = ?", revID).First(&rev).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: preview revision not found", ErrCatalogNotFound)
					}
					return fmt.Errorf("%w: load preview revision: %v", ErrMaaSUnavailable, err)
				}
				if rev.CatalogModelID != existing.ID {
					return fmt.Errorf("%w: preview revision does not belong to model", ErrCatalogInvalidInput)
				}
				if rev.Lifecycle != RevisionLifecycleValidated {
					return fmt.Errorf("%w: preview revision must be in validated lifecycle, got %q", ErrCatalogConflict, rev.Lifecycle)
				}
			}
			updates["preview_revision_id"] = revID
		}
		if input.PreviewRevisionPublicID != nil {
			revPubID := strings.TrimSpace(*input.PreviewRevisionPublicID)
			if revPubID == "" {
				updates["preview_revision_id"] = int64(0)
			} else {
				var rev ModelRevision
				if err := tx.Where("public_id = ?", revPubID).First(&rev).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: preview revision %q not found", ErrCatalogNotFound, revPubID)
					}
					return fmt.Errorf("%w: load preview revision: %v", ErrMaaSUnavailable, err)
				}
				if rev.CatalogModelID != existing.ID {
					return fmt.Errorf("%w: preview revision %q does not belong to model", ErrCatalogInvalidInput, revPubID)
				}
				if rev.Lifecycle != RevisionLifecycleValidated {
					return fmt.Errorf("%w: preview revision %q must be in validated lifecycle, got %q", ErrCatalogConflict, revPubID, rev.Lifecycle)
				}
				updates["preview_revision_id"] = rev.ID
			}
		}

		res := tx.Model(&CatalogModel{}).
			Where("id = ? AND version = ?", existing.ID, input.ExpectedVersion).
			Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("%w: update catalog model: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrCatalogVersionConflict
		}
		if err := tx.Where("id = ?", existing.ID).First(&updated).Error; err != nil {
			return fmt.Errorf("%w: reload catalog model: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// --- A03: Model Revisions ---

// CreateRevisionInput defines inputs for creating a draft ModelRevision (A03).
type CreateRevisionInput struct {
	Revision         string
	CapabilitySchema string
	SchemaVersion    int
}

// UpdateRevisionInput defines CAS draft edits, optional sale price binding, and/or static validation for a ModelRevision (A03).
type UpdateRevisionInput struct {
	CapabilitySchema    *string
	SchemaVersion       *int
	SalePriceRevisionID *int64
	Validate            bool
	ExpectedVersion     int64
}

// ListRevisions lists all revisions for a catalog model (A03).
func (s *CatalogService) ListRevisions(ctx context.Context, modelPublicID string) ([]ModelRevision, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	var model CatalogModel
	if err := db.Where("public_id = ?", modelPublicID).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
	}
	var revisions []ModelRevision
	if err := db.Where("catalog_model_id = ?", model.ID).Order("id ASC").Find(&revisions).Error; err != nil {
		return nil, fmt.Errorf("%w: list revisions: %v", ErrMaaSUnavailable, err)
	}
	if revisions == nil {
		revisions = []ModelRevision{}
	}
	return revisions, nil
}

// CreateRevision creates a new draft ModelRevision for modelPublicID (A03).
func (s *CatalogService) CreateRevision(ctx context.Context, modelPublicID string, input CreateRevisionInput) (*ModelRevision, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	revName := NormalizeASCIIKey(input.Revision)
	if revName == "" || len(revName) > 40 {
		return nil, fmt.Errorf("%w: revision must be 1..40 lowercase ASCII characters", ErrCatalogInvalidInput)
	}
	schemaVersion := input.SchemaVersion
	if schemaVersion == 0 {
		schemaVersion = 1
	}
	if schemaVersion < 1 {
		return nil, fmt.Errorf("%w: schema_version must be >= 1", ErrCatalogInvalidInput)
	}
	if len(input.CapabilitySchema) > maxCapabilitySchemaBytes {
		return nil, fmt.Errorf("%w: capability_schema exceeds %d bytes", ErrCatalogInvalidInput, maxCapabilitySchemaBytes)
	}

	var model CatalogModel
	if err := db.Where("public_id = ?", modelPublicID).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
	}

	pubID, err := NewPublicID(PrefixModelRevision)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMaaSUnavailable, err)
	}
	now := s.currentTime()
	rev := ModelRevision{
		PublicID:         pubID,
		CatalogModelID:   model.ID,
		Revision:         revName,
		CapabilitySchema: input.CapabilitySchema,
		SchemaVersion:    schemaVersion,
		SchemaHash:       "",
		Lifecycle:        RevisionLifecycleDraft,
		Version:          1,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if err := db.Create(&rev).Error; err != nil {
		if isUniqueConstraintError(err) {
			return nil, fmt.Errorf("%w: revision %q already exists for model", ErrCatalogConflict, revName)
		}
		return nil, fmt.Errorf("%w: create revision: %v", ErrMaaSUnavailable, err)
	}
	return &rev, nil
}

// GetRevision retrieves a ModelRevision by public ID (A03).
func (s *CatalogService) GetRevision(ctx context.Context, revisionPublicID string) (*ModelRevision, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	var rev ModelRevision
	if err := db.Where("public_id = ?", revisionPublicID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
	}
	return &rev, nil
}

// UpdateOrValidateRevision edits a draft revision and optionally runs static contract validation,
// computing the canonical SchemaHash and transitioning the revision to immutable validated state (A03).
func (s *CatalogService) UpdateOrValidateRevision(ctx context.Context, revisionPublicID string, input UpdateRevisionInput) (*ModelRevision, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be > 0", ErrCatalogInvalidInput)
	}
	if input.CapabilitySchema != nil && len(*input.CapabilitySchema) > maxCapabilitySchemaBytes {
		return nil, fmt.Errorf("%w: capability_schema exceeds %d bytes", ErrCatalogInvalidInput, maxCapabilitySchemaBytes)
	}

	var updated ModelRevision
	err = db.Transaction(func(tx *gorm.DB) error {
		var existing ModelRevision
		if err := tx.Where("public_id = ?", revisionPublicID).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCatalogNotFound
			}
			return fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
		}
		if existing.Lifecycle != RevisionLifecycleDraft {
			pricingOnlyOnValidated := existing.Lifecycle == RevisionLifecycleValidated &&
				input.SalePriceRevisionID != nil &&
				input.CapabilitySchema == nil &&
				input.SchemaVersion == nil &&
				!input.Validate
			if !pricingOnlyOnValidated {
				return fmt.Errorf("%w: revision %q is in %q lifecycle", ErrRevisionImmutable, existing.PublicID, existing.Lifecycle)
			}
		}

		updates := map[string]any{
			"version":    gorm.Expr("version + 1"),
			"updated_at": s.currentTime(),
		}

		if input.SalePriceRevisionID != nil {
			saleRevID := *input.SalePriceRevisionID
			if saleRevID < 0 {
				return fmt.Errorf("%w: sale_price_revision_id must be >= 0", ErrCatalogInvalidInput)
			}
			if saleRevID > 0 {
				var saleRev PriceRevision
				if err := tx.Where("id = ?", saleRevID).First(&saleRev).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: sale price revision %d not found", ErrCatalogNotFound, saleRevID)
					}
					return fmt.Errorf("%w: load sale price revision: %v", ErrMaaSUnavailable, err)
				}
				if saleRev.Kind != PriceKindSale {
					return fmt.Errorf("%w: price revision %d must have kind=%s, got %q", ErrCatalogInvalidInput, saleRevID, PriceKindSale, saleRev.Kind)
				}
				if saleRev.TargetType != PriceTargetModelRevision || saleRev.TargetID != existing.ID {
					return fmt.Errorf("%w: sale price revision %d does not target model revision %d", ErrCatalogInvalidInput, saleRevID, existing.ID)
				}
			}
			updates["sale_price_revision_id"] = saleRevID
		}

		if existing.Lifecycle == RevisionLifecycleDraft {
			nextSchema := existing.CapabilitySchema
			if input.CapabilitySchema != nil {
				nextSchema = *input.CapabilitySchema
			}
			if len(nextSchema) > maxCapabilitySchemaBytes {
				return fmt.Errorf("%w: capability_schema exceeds %d bytes", ErrCatalogInvalidInput, maxCapabilitySchemaBytes)
			}
			nextVersion := existing.SchemaVersion
			if input.SchemaVersion != nil {
				if *input.SchemaVersion < 1 {
					return fmt.Errorf("%w: schema_version must be >= 1", ErrCatalogInvalidInput)
				}
				nextVersion = *input.SchemaVersion
			}

			updates["capability_schema"] = nextSchema
			updates["schema_version"] = nextVersion

			if input.Validate {
				validated, err := ValidateCapabilitySchema(nextVersion, nextSchema)
				if err != nil {
					return err
				}
				updates["capability_schema"] = validated.CanonicalJSON
				updates["schema_hash"] = validated.SchemaHash
				updates["lifecycle"] = RevisionLifecycleValidated
			}
		}

		res := tx.Model(&ModelRevision{}).
			Where("id = ? AND version = ? AND lifecycle = ?", existing.ID, input.ExpectedVersion, existing.Lifecycle).
			Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("%w: update revision: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrCatalogVersionConflict
		}
		if err := tx.Where("id = ?", existing.ID).First(&updated).Error; err != nil {
			return fmt.Errorf("%w: reload revision: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// --- A04: Endpoint Bindings ---

// CreateBindingInput defines inputs for creating an EndpointBinding on a revision (A04).
type CreateBindingInput struct {
	OperationScenarios    []OperationScenario
	ChannelID             int
	UpstreamModel         string
	Protocol              string
	PluginVersionID       int64
	ProviderNamespaceHash string
	ExecutionConfig       map[string]any
	CostPriceRevisionID   int64
	SubsidyApproved       int
	MaxCostPerOperation   int64
	Status                string
}

// UpdateBindingInput defines CAS partial updates for an EndpointBinding (A04).
type UpdateBindingInput struct {
	OperationScenarios    *[]OperationScenario
	ChannelID             *int
	UpstreamModel         *string
	Protocol              *string
	PluginVersionID       *int64
	ProviderNamespaceHash *string
	ExecutionConfig       map[string]any
	CostPriceRevisionID   *int64
	SubsidyApproved       *int
	MaxCostPerOperation   *int64
	Status                *string
	ExpectedVersion       int64
}

// ListBindings lists all endpoint bindings for revisionPublicID (A04).
func (s *CatalogService) ListBindings(ctx context.Context, revisionPublicID string) ([]EndpointBinding, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	var rev ModelRevision
	if err := db.Where("public_id = ?", revisionPublicID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
	}
	var bindings []EndpointBinding
	if err := db.Where("revision_id = ?", rev.ID).Order("id ASC").Find(&bindings).Error; err != nil {
		return nil, fmt.Errorf("%w: list bindings: %v", ErrMaaSUnavailable, err)
	}
	if bindings == nil {
		bindings = []EndpointBinding{}
	}
	return bindings, nil
}

// CreateBinding creates an EndpointBinding after verifying its declared operation_scenarios are a
// subset of the parent revision's declared scenarios and computing its ConfigFingerprint (A04).
func (s *CatalogService) CreateBinding(ctx context.Context, revisionPublicID string, input CreateBindingInput) (*EndpointBinding, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	var rev ModelRevision
	if err := db.Where("public_id = ?", revisionPublicID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
	}
	if rev.Lifecycle == RevisionLifecycleDeprecated {
		return nil, fmt.Errorf("%w: cannot create binding on deprecated revision %q", ErrCatalogConflict, rev.PublicID)
	}
	validatedSchema, err := ValidateCapabilitySchema(rev.SchemaVersion, rev.CapabilitySchema)
	if err != nil {
		return nil, fmt.Errorf("%w: revision capability_schema is not valid: %v", ErrCatalogInvalidInput, err)
	}
	normalizedScenarios, err := NormalizeOperationScenarios(input.OperationScenarios)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCatalogInvalidInput, err)
	}
	if !IsOperationScenarioSubset(normalizedScenarios, validatedSchema.OperationScenarios) {
		return nil, fmt.Errorf("%w: binding operation_scenarios must be a subset of revision declared scenarios", ErrCatalogInvalidInput)
	}
	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = BindingStatusActive
	}
	if !IsValidBindingStatus(status) {
		return nil, fmt.Errorf("%w: invalid binding status %q", ErrCatalogInvalidInput, status)
	}
	if len(input.UpstreamModel) > 191 {
		return nil, fmt.Errorf("%w: upstream_model exceeds 191 characters", ErrCatalogInvalidInput)
	}
	if len(input.Protocol) > 48 {
		return nil, fmt.Errorf("%w: protocol exceeds 48 characters", ErrCatalogInvalidInput)
	}
	if len(input.ProviderNamespaceHash) > 64 {
		return nil, fmt.Errorf("%w: provider_namespace_hash exceeds 64 characters", ErrCatalogInvalidInput)
	}
	if input.CostPriceRevisionID < 0 {
		return nil, fmt.Errorf("%w: cost_price_revision_id must be >= 0", ErrCatalogInvalidInput)
	}
	if input.SubsidyApproved != 0 && input.SubsidyApproved != 1 {
		return nil, fmt.Errorf("%w: subsidy_approved must be 0 or 1", ErrCatalogInvalidInput)
	}
	if input.MaxCostPerOperation < 0 {
		return nil, fmt.Errorf("%w: max_cost_per_operation must be >= 0", ErrCatalogInvalidInput)
	}

	var costRev *PriceRevision
	if input.CostPriceRevisionID > 0 {
		var loadedCost PriceRevision
		if err := db.Where("id = ?", input.CostPriceRevisionID).First(&loadedCost).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: cost price revision %d not found", ErrCatalogNotFound, input.CostPriceRevisionID)
			}
			return nil, fmt.Errorf("%w: load cost price revision: %v", ErrMaaSUnavailable, err)
		}
		if loadedCost.Kind != PriceKindCost {
			return nil, fmt.Errorf("%w: price revision %d must have kind=%s, got %q", ErrCatalogInvalidInput, input.CostPriceRevisionID, PriceKindCost, loadedCost.Kind)
		}
		if loadedCost.TargetType != PriceTargetModelRevision || loadedCost.TargetID != rev.ID {
			return nil, fmt.Errorf("%w: cost price revision %d does not target model revision %d", ErrCatalogInvalidInput, input.CostPriceRevisionID, rev.ID)
		}
		costRev = &loadedCost
	}

	if rev.Lifecycle == RevisionLifecyclePublished {
		if costRev == nil || costRev.Status != PriceStatusPublished {
			return nil, fmt.Errorf("%w: published revision %q requires a published cost_price_revision_id", ErrPublishPricingNotReady, rev.PublicID)
		}
		if rev.SalePriceRevisionID <= 0 {
			return nil, fmt.Errorf("%w: published revision %q has no sale price revision", ErrPublishPricingNotReady, rev.PublicID)
		}
		var saleRev PriceRevision
		if err := db.Where("id = ?", rev.SalePriceRevisionID).First(&saleRev).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: sale price revision %d not found", ErrPublishPricingNotReady, rev.SalePriceRevisionID)
			}
			return nil, fmt.Errorf("%w: load sale price revision: %v", ErrMaaSUnavailable, err)
		}
		if saleRev.Kind != PriceKindSale || saleRev.Status != PriceStatusPublished {
			return nil, fmt.Errorf("%w: sale price revision %s is not published", ErrPublishPricingNotReady, saleRev.PublicID)
		}
		pricingSvc := NewPricingService(db, func() time.Time { return time.Unix(s.currentTime(), 0).UTC() })
		candidate := EndpointBinding{SubsidyApproved: input.SubsidyApproved}
		if _, err := pricingSvc.ValidateAntiInversion(ctx, &saleRev, costRev, &candidate); err != nil {
			return nil, err
		}
	}

	var encodedExecConfig string
	if len(input.ExecutionConfig) > 0 {
		encodedExecConfig, err = marshalCanonicalJSON(input.ExecutionConfig)
		if err != nil {
			return nil, fmt.Errorf("%w: canonicalize execution_config: %v", ErrCatalogInvalidInput, err)
		}
	}

	fingerprint, err := ComputeBindingFingerprint(BindingFingerprintInput{
		ChannelID:             input.ChannelID,
		UpstreamModel:         input.UpstreamModel,
		Protocol:              input.Protocol,
		PluginVersionID:       input.PluginVersionID,
		ProviderNamespaceHash: input.ProviderNamespaceHash,
		OperationScenarios:    normalizedScenarios,
		ExecutionConfig:       input.ExecutionConfig,
	})
	if err != nil {
		return nil, err
	}
	encodedScenarios, err := MarshalOperationScenarios(normalizedScenarios)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCatalogInvalidInput, err)
	}
	pubID, err := NewPublicID(PrefixEndpointBinding)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMaaSUnavailable, err)
	}
	now := s.currentTime()
	binding := EndpointBinding{
		PublicID:              pubID,
		RevisionID:            rev.ID,
		OperationScenarios:    encodedScenarios,
		ChannelID:             input.ChannelID,
		UpstreamModel:         input.UpstreamModel,
		Protocol:              input.Protocol,
		PluginVersionID:       input.PluginVersionID,
		ProviderNamespaceHash: input.ProviderNamespaceHash,
		ExecutionConfig:       encodedExecConfig,
		ConfigFingerprint:     fingerprint,
		CostPriceRevisionID:   input.CostPriceRevisionID,
		SubsidyApproved:       input.SubsidyApproved,
		MaxCostPerOperation:   input.MaxCostPerOperation,
		Status:                status,
		Version:               1,
		CreatedAt:             now,
		UpdatedAt:             now,
	}
	if err := db.Create(&binding).Error; err != nil {
		return nil, fmt.Errorf("%w: create binding: %v", ErrMaaSUnavailable, err)
	}
	return &binding, nil
}

// UpdateBinding updates an EndpointBinding with expected_version CAS, re-checking the revision
// scenario subset and recomputing ConfigFingerprint (A04).
func (s *CatalogService) UpdateBinding(ctx context.Context, bindingPublicID string, input UpdateBindingInput) (*EndpointBinding, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be > 0", ErrCatalogInvalidInput)
	}

	var updated EndpointBinding
	err = db.Transaction(func(tx *gorm.DB) error {
		var existing EndpointBinding
		if err := tx.Where("public_id = ?", bindingPublicID).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCatalogNotFound
			}
			return fmt.Errorf("%w: load binding: %v", ErrMaaSUnavailable, err)
		}
		var rev ModelRevision
		if err := lockForUpdate(tx).Where("id = ?", existing.RevisionID).First(&rev).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCatalogNotFound
			}
			return fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
		}
		if rev.Lifecycle == RevisionLifecycleDeprecated {
			return fmt.Errorf("%w: cannot update binding on deprecated revision %q", ErrCatalogConflict, rev.PublicID)
		}
		validatedSchema, err := ValidateCapabilitySchema(rev.SchemaVersion, rev.CapabilitySchema)
		if err != nil {
			return fmt.Errorf("%w: revision capability_schema is not valid: %v", ErrCatalogInvalidInput, err)
		}

		nextScenarios, err := UnmarshalOperationScenarios(existing.OperationScenarios)
		if err != nil {
			return fmt.Errorf("%w: decode binding scenarios: %v", ErrMaaSUnavailable, err)
		}
		if input.OperationScenarios != nil {
			nextScenarios, err = NormalizeOperationScenarios(*input.OperationScenarios)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrCatalogInvalidInput, err)
			}
		}
		if !IsOperationScenarioSubset(nextScenarios, validatedSchema.OperationScenarios) {
			return fmt.Errorf("%w: binding operation_scenarios must be a subset of revision declared scenarios", ErrCatalogInvalidInput)
		}

		nextChannelID := existing.ChannelID
		if input.ChannelID != nil {
			nextChannelID = *input.ChannelID
		}
		nextUpstream := existing.UpstreamModel
		if input.UpstreamModel != nil {
			if len(*input.UpstreamModel) > 191 {
				return fmt.Errorf("%w: upstream_model exceeds 191 characters", ErrCatalogInvalidInput)
			}
			nextUpstream = *input.UpstreamModel
		}
		nextProtocol := existing.Protocol
		if input.Protocol != nil {
			if len(*input.Protocol) > 48 {
				return fmt.Errorf("%w: protocol exceeds 48 characters", ErrCatalogInvalidInput)
			}
			nextProtocol = *input.Protocol
		}
		nextPluginVersionID := existing.PluginVersionID
		if input.PluginVersionID != nil {
			nextPluginVersionID = *input.PluginVersionID
		}
		nextNamespaceHash := existing.ProviderNamespaceHash
		if input.ProviderNamespaceHash != nil {
			if len(*input.ProviderNamespaceHash) > 64 {
				return fmt.Errorf("%w: provider_namespace_hash exceeds 64 characters", ErrCatalogInvalidInput)
			}
			nextNamespaceHash = *input.ProviderNamespaceHash
		}
		nextStatus := existing.Status
		if input.Status != nil {
			if !IsValidBindingStatus(*input.Status) {
				return fmt.Errorf("%w: invalid binding status %q", ErrCatalogInvalidInput, *input.Status)
			}
			nextStatus = *input.Status
		}
		nextCostPriceRevID := existing.CostPriceRevisionID
		var loadedCostRev *PriceRevision
		if input.CostPriceRevisionID != nil {
			costRevID := *input.CostPriceRevisionID
			if costRevID < 0 {
				return fmt.Errorf("%w: cost_price_revision_id must be >= 0", ErrCatalogInvalidInput)
			}
			if costRevID > 0 {
				var costRev PriceRevision
				if err := tx.Where("id = ?", costRevID).First(&costRev).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: cost price revision %d not found", ErrCatalogNotFound, costRevID)
					}
					return fmt.Errorf("%w: load cost price revision: %v", ErrMaaSUnavailable, err)
				}
				if costRev.Kind != PriceKindCost {
					return fmt.Errorf("%w: price revision %d must have kind=%s, got %q", ErrCatalogInvalidInput, costRevID, PriceKindCost, costRev.Kind)
				}
				validTarget := (costRev.TargetType == PriceTargetEndpointBinding && costRev.TargetID == existing.ID) ||
					(costRev.TargetType == PriceTargetModelRevision && costRev.TargetID == rev.ID)
				if !validTarget {
					return fmt.Errorf("%w: cost price revision %d does not target binding %d or revision %d", ErrCatalogInvalidInput, costRevID, existing.ID, rev.ID)
				}
				loadedCostRev = &costRev
			}
			nextCostPriceRevID = costRevID
		}
		nextSubsidyApproved := existing.SubsidyApproved
		if input.SubsidyApproved != nil {
			if *input.SubsidyApproved != 0 && *input.SubsidyApproved != 1 {
				return fmt.Errorf("%w: subsidy_approved must be 0 or 1", ErrCatalogInvalidInput)
			}
			nextSubsidyApproved = *input.SubsidyApproved
		}
		if rev.Lifecycle == RevisionLifecyclePublished {
			if nextChannelID != existing.ChannelID {
				return fmt.Errorf("%w: cannot mutate channel_id on published revision %q", ErrCatalogConflict, rev.PublicID)
			}
			if nextUpstream != existing.UpstreamModel {
				return fmt.Errorf("%w: cannot mutate upstream_model on published revision %q", ErrCatalogConflict, rev.PublicID)
			}
			if existing.Status == BindingStatusActive && nextStatus != BindingStatusActive {
				var otherActiveCount int64
				if err := tx.Model(&EndpointBinding{}).
					Where("revision_id = ? AND id <> ? AND status = ?", rev.ID, existing.ID, BindingStatusActive).
					Count(&otherActiveCount).Error; err != nil {
					return fmt.Errorf("%w: count active bindings: %v", ErrMaaSUnavailable, err)
				}
				if otherActiveCount == 0 {
					return fmt.Errorf("%w: cannot disable the last active binding on published revision %q", ErrCatalogConflict, rev.PublicID)
				}
			}
			if nextCostPriceRevID <= 0 {
				return fmt.Errorf("%w: published revision %q requires a published cost_price_revision_id", ErrPublishPricingNotReady, rev.PublicID)
			}
			if loadedCostRev == nil {
				var existingCost PriceRevision
				if err := tx.Where("id = ?", nextCostPriceRevID).First(&existingCost).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: cost price revision %d not found", ErrPublishPricingNotReady, nextCostPriceRevID)
					}
					return fmt.Errorf("%w: load cost price revision: %v", ErrMaaSUnavailable, err)
				}
				loadedCostRev = &existingCost
			}
			if loadedCostRev.Kind != PriceKindCost || loadedCostRev.Status != PriceStatusPublished {
				return fmt.Errorf("%w: cost price revision %s must be published on a published model revision", ErrPublishPricingNotReady, loadedCostRev.PublicID)
			}
			if rev.SalePriceRevisionID <= 0 {
				return fmt.Errorf("%w: published revision %q has no sale price revision", ErrPublishPricingNotReady, rev.PublicID)
			}
			var saleRev PriceRevision
			if err := tx.Where("id = ?", rev.SalePriceRevisionID).First(&saleRev).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return fmt.Errorf("%w: sale price revision %d not found", ErrPublishPricingNotReady, rev.SalePriceRevisionID)
				}
				return fmt.Errorf("%w: load sale price revision: %v", ErrMaaSUnavailable, err)
			}
			if saleRev.Kind != PriceKindSale || saleRev.Status != PriceStatusPublished {
				return fmt.Errorf("%w: sale price revision %s is not published", ErrPublishPricingNotReady, saleRev.PublicID)
			}
			pricingSvc := NewPricingService(tx, func() time.Time { return time.Unix(s.currentTime(), 0).UTC() })
			candidate := existing
			candidate.CostPriceRevisionID = nextCostPriceRevID
			candidate.SubsidyApproved = nextSubsidyApproved
			if _, err := pricingSvc.ValidateAntiInversion(ctx, &saleRev, loadedCostRev, &candidate); err != nil {
				return err
			}
		}
		nextMaxCostPerOp := existing.MaxCostPerOperation
		if input.MaxCostPerOperation != nil {
			if *input.MaxCostPerOperation < 0 {
				return fmt.Errorf("%w: max_cost_per_operation must be >= 0", ErrCatalogInvalidInput)
			}
			nextMaxCostPerOp = *input.MaxCostPerOperation
		}

		var nextExecConfig map[string]any
		encodedExecConfig := existing.ExecutionConfig
		if input.ExecutionConfig != nil {
			nextExecConfig = input.ExecutionConfig
			if len(nextExecConfig) > 0 {
				encodedExecConfig, err = marshalCanonicalJSON(nextExecConfig)
				if err != nil {
					return fmt.Errorf("%w: canonicalize execution_config: %v", ErrCatalogInvalidInput, err)
				}
			} else {
				encodedExecConfig = ""
			}
		} else if strings.TrimSpace(existing.ExecutionConfig) != "" {
			if err := common.UnmarshalJsonStr(existing.ExecutionConfig, &nextExecConfig); err != nil {
				return fmt.Errorf("%w: decode binding execution_config: %v", ErrMaaSUnavailable, err)
			}
		}
		if rev.Lifecycle == RevisionLifecyclePublished && encodedExecConfig != existing.ExecutionConfig {
			return fmt.Errorf("%w: cannot mutate execution_config on published revision %q", ErrCatalogConflict, rev.PublicID)
		}

		fingerprint, err := ComputeBindingFingerprint(BindingFingerprintInput{
			ChannelID:             nextChannelID,
			UpstreamModel:         nextUpstream,
			Protocol:              nextProtocol,
			PluginVersionID:       nextPluginVersionID,
			ProviderNamespaceHash: nextNamespaceHash,
			OperationScenarios:    nextScenarios,
			ExecutionConfig:       nextExecConfig,
		})
		if err != nil {
			return err
		}
		encodedScenarios, err := MarshalOperationScenarios(nextScenarios)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrCatalogInvalidInput, err)
		}

		res := tx.Model(&EndpointBinding{}).
			Where("id = ? AND version = ?", existing.ID, input.ExpectedVersion).
			Updates(map[string]any{
				"operation_scenarios":     encodedScenarios,
				"channel_id":              nextChannelID,
				"upstream_model":          nextUpstream,
				"protocol":                nextProtocol,
				"plugin_version_id":       nextPluginVersionID,
				"provider_namespace_hash": nextNamespaceHash,
				"execution_config":        encodedExecConfig,
				"config_fingerprint":      fingerprint,
				"cost_price_revision_id":  nextCostPriceRevID,
				"subsidy_approved":        nextSubsidyApproved,
				"max_cost_per_operation":  nextMaxCostPerOp,
				"status":                  nextStatus,
				"version":                 gorm.Expr("version + 1"),
				"updated_at":              s.currentTime(),
			})
		if res.Error != nil {
			return fmt.Errorf("%w: update binding: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrCatalogVersionConflict
		}
		if err := tx.Where("id = ?", existing.ID).First(&updated).Error; err != nil {
			return fmt.Errorf("%w: reload binding: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// --- A05: Manual Attestation Evidence ---

// AppendManualAttestationInput defines inputs for appending manual attestation evidence (A05).
// Clients may never write EvidenceKindContractTest through this endpoint.
type AppendManualAttestationInput struct {
	Operation    string
	Scenario     string
	EvidenceKind string
	EvidenceRef  string
	Result       string
	ExpiresAt    int64
	ActorUserID  int
}

// ListVerifications lists verification evidence records for bindingPublicID (A05).
func (s *CatalogService) ListVerifications(ctx context.Context, bindingPublicID string) ([]CapabilityVerification, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	var binding EndpointBinding
	if err := db.Where("public_id = ?", bindingPublicID).First(&binding).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load binding: %v", ErrMaaSUnavailable, err)
	}
	var items []CapabilityVerification
	if err := db.
		Where("binding_id = ?", binding.ID).
		Order("verified_at DESC, id DESC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("%w: list verifications: %v", ErrMaaSUnavailable, err)
	}
	if items == nil {
		items = []CapabilityVerification{}
	}
	return items, nil
}

// AppendManualAttestation appends a manual_attestation verification record to bindingPublicID (A05).
// Any attempt to supply contract_test or another non-manual evidence kind is rejected.
func (s *CatalogService) AppendManualAttestation(ctx context.Context, bindingPublicID string, input AppendManualAttestationInput) (*CapabilityVerification, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if trimmedKind := strings.TrimSpace(input.EvidenceKind); trimmedKind != "" && trimmedKind != EvidenceKindManualAttestation {
		return nil, fmt.Errorf("%w: client may only record %q evidence, got %q", ErrCatalogInvalidInput, EvidenceKindManualAttestation, trimmedKind)
	}
	if !IsValidOperation(input.Operation) {
		return nil, fmt.Errorf("%w: invalid operation %q", ErrCatalogInvalidInput, input.Operation)
	}
	if !IsValidScenario(input.Scenario) {
		return nil, fmt.Errorf("%w: invalid scenario %q", ErrCatalogInvalidInput, input.Scenario)
	}
	if !IsValidVerificationResult(input.Result) {
		return nil, fmt.Errorf("%w: invalid verification result %q", ErrCatalogInvalidInput, input.Result)
	}
	if input.ActorUserID <= 0 {
		return nil, fmt.Errorf("%w: actor_user_id must be > 0", ErrCatalogInvalidInput)
	}

	var binding EndpointBinding
	if err := db.Where("public_id = ?", bindingPublicID).First(&binding).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load binding: %v", ErrMaaSUnavailable, err)
	}
	bindingScenarios, err := UnmarshalOperationScenarios(binding.OperationScenarios)
	if err != nil {
		return nil, fmt.Errorf("%w: decode binding scenarios: %v", ErrMaaSUnavailable, err)
	}
	target := OperationScenario{Operation: input.Operation, Scenario: input.Scenario}
	if !slices.Contains(bindingScenarios, target) {
		return nil, fmt.Errorf("%w: operation_scenario (%s, %s) is not declared on binding", ErrCatalogInvalidInput, input.Operation, input.Scenario)
	}

	var rev ModelRevision
	if err := db.Where("id = ?", binding.RevisionID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
	}

	now := s.currentTime()
	expiresAt := input.ExpiresAt
	if expiresAt == 0 {
		expiresAt = now + defaultManualAttestationTTLSecs
	}
	if expiresAt <= now {
		return nil, fmt.Errorf("%w: expires_at must be in the future", ErrCatalogInvalidInput)
	}

	verif := CapabilityVerification{
		BindingID:         binding.ID,
		Operation:         input.Operation,
		Scenario:          input.Scenario,
		ContractHash:      rev.SchemaHash,
		ConfigFingerprint: binding.ConfigFingerprint,
		EvidenceKind:      EvidenceKindManualAttestation,
		EvidenceRef:       input.EvidenceRef,
		Result:            input.Result,
		VerifiedAt:        now,
		ExpiresAt:         expiresAt,
		ActorUserID:       input.ActorUserID,
		CreatedAt:         now,
	}
	if err := db.Create(&verif).Error; err != nil {
		return nil, fmt.Errorf("%w: create verification: %v", ErrMaaSUnavailable, err)
	}
	return &verif, nil
}

// --- A06: Revision Readiness ---

// ReadinessCheckItem represents the readiness status of one governance dimension.
type ReadinessCheckItem struct {
	Status  string   `json:"status"`
	Reasons []string `json:"reasons"`
}

// ScenarioReadinessCheck reports route and trusted evidence readiness for one (operation, scenario).
type ScenarioReadinessCheck struct {
	Operation       string   `json:"operation"`
	Scenario        string   `json:"scenario"`
	RouteReady      bool     `json:"route_ready"`
	EvidenceReady   bool     `json:"evidence_ready"`
	NotReadyReasons []string `json:"not_ready_reasons"`
}

// RevisionReadinessResult is the full A06 readiness evaluation for a ModelRevision.
type RevisionReadinessResult struct {
	RevisionID      string                        `json:"revision_id"`
	Lifecycle       string                        `json:"lifecycle"`
	Checks          map[string]ReadinessCheckItem `json:"checks"`
	Scenarios       []ScenarioReadinessCheck      `json:"scenarios"`
	Callable        bool                          `json:"callable"`
	NotReadyReasons []string                      `json:"not_ready_reasons"`
}

// GetRevisionReadiness evaluates schema, route, evidence, pricing (with static anti-inversion),
// funding, and delivery readiness for revisionPublicID at timestamp now (A06).
func (s *CatalogService) GetRevisionReadiness(ctx context.Context, revisionPublicID string, now int64) (*RevisionReadinessResult, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if now <= 0 {
		now = s.currentTime()
	}

	var rev ModelRevision
	if err := db.Where("public_id = ?", revisionPublicID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
	}

	return s.evaluateRevisionReadinessTx(ctx, db, &rev, now)
}

func (s *CatalogService) evaluateRevisionReadinessTx(ctx context.Context, tx *gorm.DB, rev *ModelRevision, now int64) (*RevisionReadinessResult, error) {
	bindings, verifByBinding, err := loadRevisionBindingsAndVerifications(ctx, tx, rev.ID)
	if err != nil {
		return nil, err
	}

	reasonSet := make(map[string]struct{})

	validated, schemaErr := ValidateCapabilitySchema(rev.SchemaVersion, rev.CapabilitySchema)
	schemaReady := schemaErr == nil &&
		(rev.Lifecycle == RevisionLifecycleValidated || rev.Lifecycle == RevisionLifecyclePublished) &&
		isValidSHA256Hex(rev.SchemaHash) &&
		rev.SchemaHash == validated.SchemaHash

	schemaCheck := ReadinessCheckItem{Status: ReadinessStatusReady, Reasons: []string{}}
	if !schemaReady {
		schemaCheck = ReadinessCheckItem{
			Status:  ReadinessStatusNotReady,
			Reasons: []string{ReasonSchemaNotValidated},
		}
		reasonSet[ReasonSchemaNotValidated] = struct{}{}
	}

	var declaredScenarios []OperationScenario
	if validated != nil {
		declaredScenarios = validated.OperationScenarios
	}

	// Evaluate pricing gate: published sale PriceRevision + published cost PriceRevision
	// on every active binding + static anti-inversion gate.
	pricingReasonSet := make(map[string]struct{})
	activeBindings := make([]EndpointBinding, 0, len(bindings))
	for _, b := range bindings {
		if b.Status == BindingStatusActive {
			activeBindings = append(activeBindings, b)
		}
	}

	var saleRev PriceRevision
	saleReady := false
	if rev.SalePriceRevisionID > 0 {
		if err := tx.WithContext(ctx).Where("id = ?", rev.SalePriceRevisionID).First(&saleRev).Error; err == nil {
			if saleRev.Kind == PriceKindSale && saleRev.Status == PriceStatusPublished {
				saleReady = true
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: load sale price revision: %v", ErrMaaSUnavailable, err)
		}
	}

	if !saleReady || len(activeBindings) == 0 {
		pricingReasonSet[ReasonPricingNotReady] = struct{}{}
	} else {
		costIDs := make([]int64, 0, len(activeBindings))
		missingCostID := false
		for _, b := range activeBindings {
			if b.CostPriceRevisionID <= 0 {
				missingCostID = true
				continue
			}
			costIDs = append(costIDs, b.CostPriceRevisionID)
		}
		if missingCostID {
			pricingReasonSet[ReasonPricingNotReady] = struct{}{}
		}
		costIDs = dedupeSortedInt64s(costIDs)
		costRevByID := make(map[int64]PriceRevision, len(costIDs))
		for chunk := range slices.Chunk(costIDs, maxSQLInChunkSize) {
			var batch []PriceRevision
			if err := tx.WithContext(ctx).Where("id IN ?", chunk).Find(&batch).Error; err != nil {
				return nil, fmt.Errorf("%w: load cost price revisions: %v", ErrMaaSUnavailable, err)
			}
			for _, pr := range batch {
				costRevByID[pr.ID] = pr
			}
		}

		pricingSvc := NewPricingService(tx, func() time.Time { return time.Unix(now, 0).UTC() })
		for i := range activeBindings {
			b := activeBindings[i]
			if b.CostPriceRevisionID <= 0 {
				continue
			}
			costRev, ok := costRevByID[b.CostPriceRevisionID]
			if !ok || costRev.Kind != PriceKindCost || costRev.Status != PriceStatusPublished {
				pricingReasonSet[ReasonPricingNotReady] = struct{}{}
				continue
			}
			if _, invErr := pricingSvc.ValidateAntiInversion(ctx, &saleRev, &costRev, &b); invErr != nil {
				if errors.Is(invErr, ErrPriceInversion) {
					pricingReasonSet[ReasonPriceInversion] = struct{}{}
				} else {
					pricingReasonSet[ReasonPricingNotReady] = struct{}{}
				}
			}
		}
	}

	pricingReasons := make([]string, 0, len(pricingReasonSet))
	for r := range pricingReasonSet {
		pricingReasons = append(pricingReasons, r)
		reasonSet[r] = struct{}{}
	}
	slices.Sort(pricingReasons)

	pricingCheck := ReadinessCheckItem{Status: ReadinessStatusReady, Reasons: []string{}}
	if len(pricingReasons) > 0 {
		pricingCheck = ReadinessCheckItem{Status: ReadinessStatusNotReady, Reasons: pricingReasons}
	}

	// Funding authority is active in P2.
	fundingCheck := ReadinessCheckItem{Status: ReadinessStatusReady, Reasons: []string{}}

	bindingInputs := buildEffectiveBindingInputs(bindings, verifByBinding)
	scenarioChecks := make([]ScenarioReadinessCheck, 0, len(declaredScenarios))
	allRoutesReady := len(declaredScenarios) > 0
	allEvidenceReady := len(declaredScenarios) > 0 && schemaReady
	allDeliverySupported := len(declaredScenarios) > 0

	for _, sc := range declaredScenarios {
		routeReady := false
		evidenceReady := false
		for _, bi := range bindingInputs {
			if bi.Binding.Status != BindingStatusActive {
				continue
			}
			if !slices.Contains(bi.DeclaredScenarios, sc) {
				continue
			}
			routeReady = true
			if schemaReady && hasValidTrustedEvidence(bi.Binding, rev.SchemaHash, sc, bi.Verifications, now) {
				evidenceReady = true
				break
			}
		}

		scReasons := make([]string, 0, len(pricingReasons)+3)
		scReasons = append(scReasons, pricingReasons...)
		if !routeReady {
			allRoutesReady = false
			scReasons = append(scReasons, ReasonRouteNotReady)
		}
		if !evidenceReady {
			allEvidenceReady = false
			scReasons = append(scReasons, ReasonEvidenceNotReady)
		}
		if !isDeliverySupportedOperation(sc.Operation) {
			allDeliverySupported = false
			scReasons = append(scReasons, ReasonDeliveryNotReady)
		} else if !schemaReady || !routeReady {
			scReasons = append(scReasons, ReasonDeliveryNotReady)
		}
		slices.Sort(scReasons)
		scenarioChecks = append(scenarioChecks, ScenarioReadinessCheck{
			Operation:       sc.Operation,
			Scenario:        sc.Scenario,
			RouteReady:      routeReady,
			EvidenceReady:   evidenceReady,
			NotReadyReasons: scReasons,
		})
	}

	routeCheck := ReadinessCheckItem{Status: ReadinessStatusReady, Reasons: []string{}}
	if !allRoutesReady {
		routeCheck = ReadinessCheckItem{Status: ReadinessStatusNotReady, Reasons: []string{ReasonRouteNotReady}}
		reasonSet[ReasonRouteNotReady] = struct{}{}
	}

	evidenceCheck := ReadinessCheckItem{Status: ReadinessStatusReady, Reasons: []string{}}
	if !allEvidenceReady {
		evidenceCheck = ReadinessCheckItem{Status: ReadinessStatusNotReady, Reasons: []string{ReasonEvidenceNotReady}}
		reasonSet[ReasonEvidenceNotReady] = struct{}{}
	}

	deliveryCheck := ReadinessCheckItem{Status: ReadinessStatusReady, Reasons: []string{}}
	if !schemaReady || !allRoutesReady || !allDeliverySupported {
		deliveryCheck = ReadinessCheckItem{Status: ReadinessStatusNotReady, Reasons: []string{ReasonDeliveryNotReady}}
		reasonSet[ReasonDeliveryNotReady] = struct{}{}
	}

	checks := map[string]ReadinessCheckItem{
		"schema":   schemaCheck,
		"route":    routeCheck,
		"evidence": evidenceCheck,
		"pricing":  pricingCheck,
		"funding":  fundingCheck,
		"delivery": deliveryCheck,
	}

	reasons := make([]string, 0, len(reasonSet))
	for r := range reasonSet {
		reasons = append(reasons, r)
	}
	slices.Sort(reasons)

	callable := len(reasons) == 0 && rev.Lifecycle == RevisionLifecyclePublished

	return &RevisionReadinessResult{
		RevisionID:      rev.PublicID,
		Lifecycle:       rev.Lifecycle,
		Checks:          checks,
		Scenarios:       scenarioChecks,
		Callable:        callable,
		NotReadyReasons: reasons,
	}, nil
}

// --- A07: Publish Revision (P2 Unlock) ---

// PublishRevision publishes a validated ModelRevision after verifying full readiness
// (schema, route, evidence, published sale/cost pricing, static anti-inversion, funding, and delivery).
// An optional expectedVersion may be supplied for optimistic version CAS.
func (s *CatalogService) PublishRevision(ctx context.Context, revisionPublicID string, expectedVersion ...int64) error {
	if len(expectedVersion) > 1 {
		return fmt.Errorf("%w: at most one expected_version may be specified", ErrCatalogInvalidInput)
	}
	var expVer int64
	requireCAS := false
	if len(expectedVersion) == 1 {
		expVer = expectedVersion[0]
		requireCAS = true
	}
	_, err := s.publishRevisionInternal(ctx, revisionPublicID, expVer, requireCAS)
	return err
}

// ValidateRevisionPublishPreconditions performs read-only precondition checks (revision existence,
// expected_version match, validated lifecycle, active CatalogModel, and active ModelProduct) before
// Step-Up MFA proof consumption.
func (s *CatalogService) ValidateRevisionPublishPreconditions(ctx context.Context, revisionPublicID string, expectedVersion int64) (*ModelRevision, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	pubID := strings.TrimSpace(revisionPublicID)
	if pubID == "" {
		return nil, fmt.Errorf("%w: revision public_id is required", ErrCatalogInvalidInput)
	}
	if expectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be > 0", ErrCatalogInvalidInput)
	}
	var rev ModelRevision
	if err := db.Where("public_id = ?", pubID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
	}
	if rev.Version != expectedVersion {
		return nil, ErrCatalogVersionConflict
	}
	if rev.Lifecycle != RevisionLifecycleValidated {
		return nil, fmt.Errorf("%w: revision %q must be in validated lifecycle, got %q", ErrCatalogConflict, rev.PublicID, rev.Lifecycle)
	}
	var model CatalogModel
	if err := db.Where("id = ?", rev.CatalogModelID).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
	}
	if model.Status != CatalogStatusActive {
		return nil, fmt.Errorf("%w: catalog model %q is in status %q, must be active to publish", ErrCatalogConflict, model.PublicID, model.Status)
	}
	var product ModelProduct
	if err := db.Where("id = ?", model.ProductID).First(&product).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load model product: %v", ErrMaaSUnavailable, err)
	}
	if product.Status != CatalogStatusActive {
		return nil, fmt.Errorf("%w: model product %q is in status %q, must be active to publish", ErrCatalogConflict, product.PublicID, product.Status)
	}
	return &rev, nil
}

// PublishRevisionWithCAS publishes a validated ModelRevision with mandatory expected_version CAS,
// atomically transitioning the revision to published and advancing CatalogModel.ActiveRevisionID.
func (s *CatalogService) PublishRevisionWithCAS(ctx context.Context, revisionPublicID string, expectedVersion int64) (*ModelRevision, error) {
	return s.publishRevisionInternal(ctx, revisionPublicID, expectedVersion, true)
}

func (s *CatalogService) publishRevisionInternal(ctx context.Context, revisionPublicID string, expectedVersion int64, requireCAS bool) (*ModelRevision, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	pubID := strings.TrimSpace(revisionPublicID)
	if pubID == "" {
		return nil, fmt.Errorf("%w: revision public_id is required", ErrCatalogInvalidInput)
	}
	if requireCAS && expectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be > 0", ErrCatalogInvalidInput)
	}

	now := s.currentTime()
	var published ModelRevision
	err = db.Transaction(func(tx *gorm.DB) error {
		var revMeta ModelRevision
		if err := tx.Select("id", "catalog_model_id").Where("public_id = ?", pubID).First(&revMeta).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCatalogNotFound
			}
			return fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
		}

		// Lock parent CatalogModel before child ModelRevision to keep lock order deterministic.
		var model CatalogModel
		if err := lockForUpdate(tx).Where("id = ?", revMeta.CatalogModelID).First(&model).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCatalogNotFound
			}
			return fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
		}
		if model.Status != CatalogStatusActive {
			return fmt.Errorf("%w: catalog model %q is in status %q, must be active to publish", ErrCatalogConflict, model.PublicID, model.Status)
		}

		var product ModelProduct
		if err := tx.Where("id = ?", model.ProductID).First(&product).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCatalogNotFound
			}
			return fmt.Errorf("%w: load model product: %v", ErrMaaSUnavailable, err)
		}
		if product.Status != CatalogStatusActive {
			return fmt.Errorf("%w: model product %q is in status %q, must be active to publish", ErrCatalogConflict, product.PublicID, product.Status)
		}

		var rev ModelRevision
		if err := lockForUpdate(tx).Where("id = ?", revMeta.ID).First(&rev).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCatalogNotFound
			}
			return fmt.Errorf("%w: load revision: %v", ErrMaaSUnavailable, err)
		}

		if requireCAS && rev.Version != expectedVersion {
			return ErrCatalogVersionConflict
		}
		if rev.Lifecycle != RevisionLifecycleValidated {
			return fmt.Errorf("%w: revision %q must be in validated lifecycle, got %q", ErrCatalogConflict, rev.PublicID, rev.Lifecycle)
		}

		readiness, err := s.evaluateRevisionReadinessTx(ctx, tx, &rev, now)
		if err != nil {
			return err
		}
		if slices.Contains(readiness.NotReadyReasons, ReasonPricingNotReady) {
			return ErrPublishPricingNotReady
		}
		if slices.Contains(readiness.NotReadyReasons, ReasonPriceInversion) {
			return ErrPriceInversion
		}
		if len(readiness.NotReadyReasons) > 0 {
			return fmt.Errorf("%w: revision %s not ready for publication (%s)", ErrCatalogConflict, rev.PublicID, strings.Join(readiness.NotReadyReasons, ", "))
		}

		nextRevVersion := rev.Version + 1
		revRes := tx.Model(&ModelRevision{}).
			Where("id = ? AND version = ? AND lifecycle = ?", rev.ID, rev.Version, RevisionLifecycleValidated).
			Updates(map[string]any{
				"lifecycle":  RevisionLifecyclePublished,
				"version":    nextRevVersion,
				"updated_at": now,
			})
		if revRes.Error != nil {
			return fmt.Errorf("%w: publish revision: %v", ErrMaaSUnavailable, revRes.Error)
		}
		if revRes.RowsAffected == 0 {
			return ErrCatalogVersionConflict
		}

		nextModelVersion := model.Version + 1
		modelRes := tx.Model(&CatalogModel{}).
			Where("id = ? AND version = ?", model.ID, model.Version).
			Updates(map[string]any{
				"active_revision_id": rev.ID,
				"version":            nextModelVersion,
				"updated_at":         now,
			})
		if modelRes.Error != nil {
			return fmt.Errorf("%w: update catalog model active_revision_id: %v", ErrMaaSUnavailable, modelRes.Error)
		}
		if modelRes.RowsAffected == 0 {
			return ErrCatalogVersionConflict
		}

		rev.Lifecycle = RevisionLifecyclePublished
		rev.Version = nextRevVersion
		rev.UpdatedAt = now
		published = rev
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &published, nil
}

// --- C01-C04: Public & Project Catalog Views ---

// PublicProductFilter filters C01 product listings.
type PublicProductFilter struct {
	DeveloperKey string
	Page         int
	Size         int
}

// PublicProductView is the safe C01 product representation (no internal IDs or procurement data).
type PublicProductView struct {
	ProductID          string `json:"product_id"`
	ProductKey         string `json:"product_key"`
	Name               string `json:"name"`
	DeveloperKey       string `json:"developer_key"`
	Description        string `json:"description"`
	RecommendedModelID string `json:"recommended_model_id,omitempty"`
	Status             string `json:"status"`
}

// PublicProductListResult holds a paginated list of safe C01 public product views.
type PublicProductListResult struct {
	Items []PublicProductView `json:"items"`
	Total int64               `json:"total"`
	Page  int                 `json:"page"`
	Size  int                 `json:"size"`
}

// PublicModelFilter filters C02 catalog model listings.
type PublicModelFilter struct {
	Operation       string
	Modality        string
	DeveloperKey    string
	ProductPublicID string
	Page            int
	Size            int
}

// PublicModelView is the safe C02 model representation (no internal upstream or procurement fields).
type PublicModelView struct {
	ModelID       string   `json:"model_id"`
	PublicModelID string   `json:"public_model_id"`
	ProductID     string   `json:"product_id"`
	DeveloperKey  string   `json:"developer_key"`
	Visibility    string   `json:"visibility"`
	Status        string   `json:"status"`
	Operations    []string `json:"operations"`
	Modalities    []string `json:"modalities"`
}

// PublicModelListResult holds a paginated list of safe C02 public model views.
type PublicModelListResult struct {
	Items []PublicModelView `json:"items"`
	Total int64             `json:"total"`
	Page  int               `json:"page"`
	Size  int               `json:"size"`
}

// CatalogModelDetail is the safe C03 model detail representation.
type CatalogModelDetail struct {
	ModelID          string `json:"model_id"`
	PublicModelID    string `json:"public_model_id"`
	ProductID        string `json:"product_id"`
	ProductKey       string `json:"product_key"`
	DeveloperKey     string `json:"developer_key"`
	Visibility       string `json:"visibility"`
	Status           string `json:"status"`
	CatalogVisible   bool   `json:"catalog_visible"`
	ProjectAllowed   bool   `json:"project_allowed,omitempty"`
	PreviewRevision  string `json:"preview_revision_id,omitempty"`
	ActiveRevisionID string `json:"active_revision_id,omitempty"`
}

// ModelCapabilitiesView is the C04 capability and readiness response shape.
type ModelCapabilitiesView struct {
	ModelID            string              `json:"model_id"`
	RevisionID         string              `json:"revision_id"`
	PublicModelID      string              `json:"public_model_id"`
	CatalogVisible     bool                `json:"catalog_visible"`
	ProjectAllowed     bool                `json:"project_allowed"`
	OperationScenarios []OperationScenario `json:"operation_scenarios"`
	Callable           bool                `json:"callable"`
	NotReadyReasons    []string            `json:"not_ready_reasons"`
}

// ListPublicProducts returns visible active products for anonymous or project principals (C01).
func (s *CatalogService) ListPublicProducts(ctx context.Context, filter PublicProductFilter, principal *MaaSPrincipal) (*PublicProductListResult, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if principal != nil {
		if err := verifyProjectReadPrincipal(ctx, db, *principal); err != nil {
			return nil, err
		}
	}

	page, size := normalizePagination(filter.Page, filter.Size)
	visibleModels, err := s.loadVisibleCatalogModels(ctx, db, principal)
	if err != nil {
		return nil, err
	}
	if len(visibleModels) == 0 {
		return &PublicProductListResult{
			Items: []PublicProductView{},
			Total: 0,
			Page:  page,
			Size:  size,
		}, nil
	}

	visibleModelByID := make(map[int64]CatalogModel, len(visibleModels))
	productIDs := make([]int64, 0, len(visibleModels))
	for _, m := range visibleModels {
		visibleModelByID[m.ID] = m
		productIDs = append(productIDs, m.ProductID)
	}
	productIDs = dedupeSortedInt64s(productIDs)

	dev := NormalizeASCIIKey(filter.DeveloperKey)
	products := make([]ModelProduct, 0, len(productIDs))
	for chunk := range slices.Chunk(productIDs, maxSQLInChunkSize) {
		q := db.Model(&ModelProduct{}).
			Where("id IN ? AND status = ?", chunk, CatalogStatusActive)
		if dev != "" {
			q = q.Where("developer_key = ?", dev)
		}
		var batch []ModelProduct
		if err := q.Order("id ASC").Find(&batch).Error; err != nil {
			return nil, fmt.Errorf("%w: list public products: %v", ErrMaaSUnavailable, err)
		}
		products = append(products, batch...)
	}
	slices.SortFunc(products, func(a, b ModelProduct) int {
		return cmp.Compare(a.ID, b.ID)
	})

	total := int64(len(products))
	offset := (page - 1) * size
	if total == 0 || offset >= len(products) {
		return &PublicProductListResult{
			Items: []PublicProductView{},
			Total: total,
			Page:  page,
			Size:  size,
		}, nil
	}
	end := min(offset+size, len(products))
	pageProducts := products[offset:end]

	views := make([]PublicProductView, 0, len(pageProducts))
	for _, p := range pageProducts {
		view := PublicProductView{
			ProductID:    p.PublicID,
			ProductKey:   p.ProductKey,
			Name:         p.Name,
			DeveloperKey: p.DeveloperKey,
			Description:  p.Description,
			Status:       p.Status,
		}
		if p.RecommendedModelID > 0 {
			if recModel, ok := visibleModelByID[p.RecommendedModelID]; ok {
				view.RecommendedModelID = recModel.PublicID
			}
		}
		views = append(views, view)
	}
	return &PublicProductListResult{
		Items: views,
		Total: total,
		Page:  page,
		Size:  size,
	}, nil
}

// ListPublicModels returns filtered visible models for anonymous or project principals (C02).
// Anonymous views expose only public active models with no project or internal upstream data.
func (s *CatalogService) ListPublicModels(ctx context.Context, filter PublicModelFilter, principal *MaaSPrincipal) (*PublicModelListResult, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if principal != nil {
		if err := verifyProjectReadPrincipal(ctx, db, *principal); err != nil {
			return nil, err
		}
	}
	if op := strings.TrimSpace(filter.Operation); op != "" && !IsValidOperation(op) {
		return nil, fmt.Errorf("%w: invalid operation filter %q", ErrCatalogInvalidInput, op)
	}
	if mod := strings.TrimSpace(filter.Modality); mod != "" && !IsValidModality(mod) {
		return nil, fmt.Errorf("%w: invalid modality filter %q", ErrCatalogInvalidInput, mod)
	}

	page, size := normalizePagination(filter.Page, filter.Size)
	visibleModels, err := s.loadVisibleCatalogModels(ctx, db, principal)
	if err != nil {
		return nil, err
	}
	if len(visibleModels) == 0 {
		return &PublicModelListResult{
			Items: []PublicModelView{},
			Total: 0,
			Page:  page,
			Size:  size,
		}, nil
	}

	productIDs := make([]int64, 0, len(visibleModels))
	revIDs := make([]int64, 0, len(visibleModels))
	for _, m := range visibleModels {
		productIDs = append(productIDs, m.ProductID)
		if principal == nil {
			if m.ActiveRevisionID > 0 {
				revIDs = append(revIDs, m.ActiveRevisionID)
			}
		} else if m.PreviewRevisionID > 0 {
			revIDs = append(revIDs, m.PreviewRevisionID)
		}
	}
	productIDs = dedupeSortedInt64s(productIDs)
	revIDs = dedupeSortedInt64s(revIDs)

	productByID := make(map[int64]ModelProduct, len(productIDs))
	for chunk := range slices.Chunk(productIDs, maxSQLInChunkSize) {
		var batch []ModelProduct
		if err := db.Where("id IN ? AND status = ?", chunk, CatalogStatusActive).Find(&batch).Error; err != nil {
			return nil, fmt.Errorf("%w: load public model products: %v", ErrMaaSUnavailable, err)
		}
		for _, p := range batch {
			productByID[p.ID] = p
		}
	}

	revByID := make(map[int64]ModelRevision, len(revIDs))
	if len(revIDs) > 0 {
		for chunk := range slices.Chunk(revIDs, maxSQLInChunkSize) {
			var batch []ModelRevision
			q := db.Where("id IN ?", chunk)
			if principal != nil {
				q = q.Where("lifecycle = ?", RevisionLifecycleValidated)
			}
			if err := q.Find(&batch).Error; err != nil {
				return nil, fmt.Errorf("%w: load public model revisions: %v", ErrMaaSUnavailable, err)
			}
			for _, r := range batch {
				revByID[r.ID] = r
			}
		}
	}

	// For project views, only expose preview revision metadata on models the project (and key scope) is authorized for.
	allowedModelIDs := make(map[int64]struct{})
	allowedKeyScenarios := make(map[int64]map[OperationScenario]struct{})
	if principal != nil {
		var policies []ProjectModelPolicy
		if err := db.
			Where("organization_id = ? AND project_id = ? AND status = ?", principal.OrganizationID, principal.ProjectID, PolicyStatusActive).
			Find(&policies).Error; err != nil {
			return nil, fmt.Errorf("%w: load project model policies: %v", ErrMaaSUnavailable, err)
		}
		policyByModelID := make(map[int64]ProjectModelPolicy, len(policies))
		for _, pol := range policies {
			policyByModelID[pol.CatalogModelID] = pol
		}
		for _, m := range visibleModels {
			pol, ok := policyByModelID[m.ID]
			if !ok {
				continue
			}
			if principal.IsProjectKey() {
				if scopedSet, allowed := intersectPolicyWithKeyScope(&pol, *principal, m.PublicID); allowed {
					allowedModelIDs[m.ID] = struct{}{}
					allowedKeyScenarios[m.ID] = scopedSet
				}
				continue
			}
			allowedModelIDs[m.ID] = struct{}{}
		}
	}

	devFilter := NormalizeASCIIKey(filter.DeveloperKey)
	prodPubFilter := strings.TrimSpace(filter.ProductPublicID)
	opFilter := strings.TrimSpace(filter.Operation)
	modFilter := strings.TrimSpace(filter.Modality)

	filtered := make([]PublicModelView, 0, len(visibleModels))
	for _, m := range visibleModels {
		prod, ok := productByID[m.ProductID]
		if !ok {
			continue
		}
		if devFilter != "" && NormalizeASCIIKey(prod.DeveloperKey) != devFilter {
			continue
		}
		if prodPubFilter != "" && prod.PublicID != prodPubFilter {
			continue
		}

		ops := []string{}
		mods := []string{}
		var targetRevID int64
		if principal == nil {
			targetRevID = m.ActiveRevisionID
		} else if _, allowed := allowedModelIDs[m.ID]; allowed {
			targetRevID = m.PreviewRevisionID
		}
		if targetRevID > 0 {
			if rev, ok := revByID[targetRevID]; ok && rev.CatalogModelID == m.ID && (principal == nil || rev.Lifecycle == RevisionLifecycleValidated) {
				if parsed, err := ValidateCapabilitySchema(rev.SchemaVersion, rev.CapabilitySchema); err == nil {
					scopedSet := allowedKeyScenarios[m.ID]
					opSet := make(map[string]struct{}, len(parsed.OperationScenarios))
					for _, sc := range parsed.OperationScenarios {
						if scopedSet != nil {
							if _, inScope := scopedSet[sc]; !inScope {
								continue
							}
						}
						opSet[sc.Operation] = struct{}{}
					}
					for op := range opSet {
						ops = append(ops, op)
					}
					slices.Sort(ops)
					mods = parsed.Modalities
				}
			}
		}

		if opFilter != "" && !slices.Contains(ops, opFilter) {
			continue
		}
		if modFilter != "" && !slices.Contains(mods, modFilter) {
			continue
		}

		filtered = append(filtered, PublicModelView{
			ModelID:       m.PublicID,
			PublicModelID: m.PublicModelID,
			ProductID:     prod.PublicID,
			DeveloperKey:  prod.DeveloperKey,
			Visibility:    m.Visibility,
			Status:        m.Status,
			Operations:    ops,
			Modalities:    mods,
		})
	}

	total := int64(len(filtered))
	start := (page - 1) * size
	if start >= len(filtered) {
		return &PublicModelListResult{
			Items: []PublicModelView{},
			Total: total,
			Page:  page,
			Size:  size,
		}, nil
	}
	end := min(start+size, len(filtered))
	return &PublicModelListResult{
		Items: filtered[start:end],
		Total: total,
		Page:  page,
		Size:  size,
	}, nil
}

// GetCatalogModelDetail returns opaque-ID model details for anonymous or project principals (C03).
func (s *CatalogService) GetCatalogModelDetail(ctx context.Context, modelPublicID string, principal *MaaSPrincipal) (*CatalogModelDetail, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if principal != nil {
		if err := verifyProjectReadPrincipal(ctx, db, *principal); err != nil {
			return nil, err
		}
	}

	var model CatalogModel
	if err := db.Where("public_id = ? AND status = ?", modelPublicID, CatalogStatusActive).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
	}
	var prod ModelProduct
	if err := db.Where("id = ? AND status = ?", model.ProductID, CatalogStatusActive).First(&prod).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load model product: %v", ErrMaaSUnavailable, err)
	}

	if principal == nil {
		if model.Visibility != VisibilityPublic {
			return nil, ErrCatalogNotFound
		}
		detail := &CatalogModelDetail{
			ModelID:        model.PublicID,
			PublicModelID:  model.PublicModelID,
			ProductID:      prod.PublicID,
			ProductKey:     prod.ProductKey,
			DeveloperKey:   prod.DeveloperKey,
			Visibility:     model.Visibility,
			Status:         model.Status,
			CatalogVisible: true,
		}
		if model.ActiveRevisionID > 0 {
			var rev ModelRevision
			if err := db.Where("id = ? AND catalog_model_id = ?", model.ActiveRevisionID, model.ID).First(&rev).Error; err == nil {
				detail.ActiveRevisionID = rev.PublicID
			}
		}
		return detail, nil
	}

	policy, err := findProjectModelPolicy(ctx, db, principal.OrganizationID, principal.ProjectID, model.ID)
	if err != nil {
		return nil, err
	}
	projectAllowed := policy != nil && policy.Status == PolicyStatusActive
	if projectAllowed && principal.IsProjectKey() {
		_, projectAllowed = intersectPolicyWithKeyScope(policy, *principal, model.PublicID)
	}
	catalogVisible := model.Visibility == VisibilityPublic || projectAllowed
	if !catalogVisible {
		return nil, ErrCatalogNotFound
	}

	detail := &CatalogModelDetail{
		ModelID:        model.PublicID,
		PublicModelID:  model.PublicModelID,
		ProductID:      prod.PublicID,
		ProductKey:     prod.ProductKey,
		DeveloperKey:   prod.DeveloperKey,
		Visibility:     model.Visibility,
		Status:         model.Status,
		CatalogVisible: true,
		ProjectAllowed: projectAllowed,
	}
	if model.ActiveRevisionID > 0 {
		var rev ModelRevision
		if err := db.Where("id = ? AND catalog_model_id = ?", model.ActiveRevisionID, model.ID).First(&rev).Error; err == nil {
			detail.ActiveRevisionID = rev.PublicID
		}
	}
	if projectAllowed && model.PreviewRevisionID > 0 {
		var rev ModelRevision
		if err := db.Where("id = ? AND catalog_model_id = ? AND lifecycle = ?",
			model.PreviewRevisionID, model.ID, RevisionLifecycleValidated).
			First(&rev).Error; err == nil {
			detail.PreviewRevision = rev.PublicID
		}
	}
	return detail, nil
}

// GetModelCapabilities returns capabilities and readiness for modelPublicID (C04).
// Anonymous callers only read published active_revision_id data.
// Authorized project callers (session or project_key) read the explicit preview_revision_id, compute
// dynamic effective scenarios via ComputeEffectiveScenarios, preserve the approved preview revision
// when trusted evidence is missing (returning empty operation_scenarios, evidence_not_ready, and
// callable=false), and report preview_revision_not_ready when no preview revision is configured.
func (s *CatalogService) GetModelCapabilities(ctx context.Context, modelPublicID string, principal *MaaSPrincipal, now int64) (*ModelCapabilitiesView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if now <= 0 {
		now = s.currentTime()
	}

	if principal == nil {
		var model CatalogModel
		if err := db.
			Where("public_id = ? AND status = ? AND visibility = ?", modelPublicID, CatalogStatusActive, VisibilityPublic).
			First(&model).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrCatalogNotFound
			}
			return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
		}
		var prod ModelProduct
		if err := db.Where("id = ? AND status = ?", model.ProductID, CatalogStatusActive).First(&prod).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrCatalogNotFound
			}
			return nil, fmt.Errorf("%w: load model product: %v", ErrMaaSUnavailable, err)
		}
		revisionID := ""
		scenarios := []OperationScenario{}
		callable := false
		notReadyReasons := []string{ReasonPricingNotReady}
		if model.ActiveRevisionID > 0 {
			var rev ModelRevision
			if err := db.Where("id = ? AND catalog_model_id = ?", model.ActiveRevisionID, model.ID).First(&rev).Error; err == nil {
				revisionID = rev.PublicID
				validated, schemaErr := ValidateCapabilitySchema(rev.SchemaVersion, rev.CapabilitySchema)
				schemaValid := schemaErr == nil && rev.SchemaHash == validated.SchemaHash
				if schemaValid {
					scenarios = validated.OperationScenarios
				}
				if rev.Lifecycle == RevisionLifecyclePublished {
					reasonSet := make(map[string]struct{})
					if !schemaValid {
						reasonSet[ReasonSchemaNotValidated] = struct{}{}
					}
					bindings, _, err := loadRevisionBindingsAndVerifications(ctx, db, rev.ID)
					if err != nil {
						return nil, err
					}
					pricingReady, err := isRevisionPricingReady(ctx, db, &rev, bindings)
					if err != nil {
						return nil, err
					}
					if !pricingReady {
						reasonSet[ReasonPricingNotReady] = struct{}{}
					}
					notReadyReasons = make([]string, 0, len(reasonSet))
					for r := range reasonSet {
						notReadyReasons = append(notReadyReasons, r)
					}
					slices.Sort(notReadyReasons)
					callable = len(scenarios) > 0 && len(notReadyReasons) == 0
				}
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: load active revision: %v", ErrMaaSUnavailable, err)
			}
		}
		return &ModelCapabilitiesView{
			ModelID:            model.PublicID,
			RevisionID:         revisionID,
			PublicModelID:      model.PublicModelID,
			CatalogVisible:     true,
			ProjectAllowed:     false,
			OperationScenarios: scenarios,
			Callable:           callable,
			NotReadyReasons:    notReadyReasons,
		}, nil
	}

	if err := verifyProjectReadPrincipal(ctx, db, *principal); err != nil {
		return nil, err
	}

	var keyScopes []KeyModelScope
	applyKeyScope := false
	if principal.IsProjectKey() {
		applyKeyScope = true
		keyScopes = principal.Scopes
	}

	return evaluateProjectModelAccess(
		ctx,
		db,
		principal.OrganizationID,
		principal.ProjectID,
		modelPublicID,
		keyScopes,
		applyKeyScope,
		now,
	)
}

func (s *CatalogService) loadVisibleCatalogModels(ctx context.Context, db *gorm.DB, principal *MaaSPrincipal) ([]CatalogModel, error) {
	var publicModels []CatalogModel
	if err := db.
		Where("visibility = ? AND status = ?", VisibilityPublic, CatalogStatusActive).
		Order("id ASC").
		Find(&publicModels).Error; err != nil {
		return nil, fmt.Errorf("%w: list public catalog models: %v", ErrMaaSUnavailable, err)
	}
	if principal == nil {
		return publicModels, nil
	}

	var policies []ProjectModelPolicy
	if err := db.
		Where("organization_id = ? AND project_id = ? AND status = ?", principal.OrganizationID, principal.ProjectID, PolicyStatusActive).
		Find(&policies).Error; err != nil {
		return nil, fmt.Errorf("%w: load project model policies: %v", ErrMaaSUnavailable, err)
	}
	if len(policies) == 0 {
		return publicModels, nil
	}

	modelByID := make(map[int64]CatalogModel, len(publicModels))
	for _, m := range publicModels {
		modelByID[m.ID] = m
	}

	if principal.IsProjectKey() {
		policyByModelID := make(map[int64]ProjectModelPolicy, len(policies))
		for _, pol := range policies {
			policyByModelID[pol.CatalogModelID] = pol
		}
		scopedPublicIDs := make([]string, 0, len(principal.Scopes))
		for _, scope := range principal.Scopes {
			if scope.ModelID != "" && len(scope.OperationScenarios) > 0 {
				scopedPublicIDs = append(scopedPublicIDs, scope.ModelID)
			}
		}
		slices.Sort(scopedPublicIDs)
		scopedPublicIDs = slices.Compact(scopedPublicIDs)
		for chunk := range slices.Chunk(scopedPublicIDs, maxSQLInChunkSize) {
			var batch []CatalogModel
			if err := db.
				Where("status = ? AND public_id IN ?", CatalogStatusActive, chunk).
				Order("id ASC").
				Find(&batch).Error; err != nil {
				return nil, fmt.Errorf("%w: list scoped catalog models: %v", ErrMaaSUnavailable, err)
			}
			for _, m := range batch {
				if _, exists := modelByID[m.ID]; exists {
					continue
				}
				pol, hasPolicy := policyByModelID[m.ID]
				if !hasPolicy {
					continue
				}
				if _, allowed := intersectPolicyWithKeyScope(&pol, *principal, m.PublicID); allowed {
					modelByID[m.ID] = m
				}
			}
		}
	} else {
		policyModelIDs := make([]int64, 0, len(policies))
		for _, pol := range policies {
			if _, exists := modelByID[pol.CatalogModelID]; !exists {
				policyModelIDs = append(policyModelIDs, pol.CatalogModelID)
			}
		}
		policyModelIDs = dedupeSortedInt64s(policyModelIDs)
		for chunk := range slices.Chunk(policyModelIDs, maxSQLInChunkSize) {
			var batch []CatalogModel
			if err := db.
				Where("status = ? AND id IN ?", CatalogStatusActive, chunk).
				Order("id ASC").
				Find(&batch).Error; err != nil {
				return nil, fmt.Errorf("%w: list visible catalog models: %v", ErrMaaSUnavailable, err)
			}
			for _, m := range batch {
				modelByID[m.ID] = m
			}
		}
	}

	models := make([]CatalogModel, 0, len(modelByID))
	for _, m := range modelByID {
		models = append(models, m)
	}
	slices.SortFunc(models, func(a, b CatalogModel) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return models, nil
}

func dedupeSortedInt64s(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	return slices.Compact(sorted)
}

func intersectPolicyWithKeyScope(policy *ProjectModelPolicy, principal MaaSPrincipal, modelPublicID string) (map[OperationScenario]struct{}, bool) {
	if policy == nil || policy.Status != PolicyStatusActive {
		return nil, false
	}
	keyScenarios, hasScope := principal.ScopesForModel(modelPublicID)
	if !hasScope || len(keyScenarios) == 0 {
		return nil, false
	}
	policyScenarios, err := policy.ParseOperationScenarios()
	if err != nil || len(policyScenarios) == 0 {
		return nil, false
	}
	keySet := toScenarioSet(keyScenarios)
	allowed := make(map[OperationScenario]struct{})
	for _, sc := range policyScenarios {
		if _, ok := keySet[sc]; ok {
			allowed[sc] = struct{}{}
		}
	}
	return allowed, len(allowed) > 0
}

// --- Shared internal helpers used by CatalogService and PolicyService ---

func evaluateProjectModelAccess(
	ctx context.Context,
	db *gorm.DB,
	orgID int64,
	projectID int64,
	modelPublicID string,
	keyScopes []KeyModelScope,
	applyKeyScope bool,
	now int64,
) (*ModelCapabilitiesView, error) {
	var model CatalogModel
	if err := db.WithContext(ctx).
		Where("public_id = ? AND status = ?", modelPublicID, CatalogStatusActive).
		First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
	}

	var prod ModelProduct
	if err := db.WithContext(ctx).
		Where("id = ? AND status = ?", model.ProductID, CatalogStatusActive).
		First(&prod).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCatalogNotFound
		}
		return nil, fmt.Errorf("%w: load model product: %v", ErrMaaSUnavailable, err)
	}

	policy, err := findProjectModelPolicy(ctx, db, orgID, projectID, model.ID)
	if err != nil {
		return nil, err
	}
	policyActive := policy != nil && policy.Status == PolicyStatusActive
	catalogVisible := model.Visibility == VisibilityPublic || policyActive
	if !catalogVisible {
		return nil, ErrCatalogNotFound
	}

	if !policyActive {
		return &ModelCapabilitiesView{
			ModelID:            model.PublicID,
			RevisionID:         "",
			PublicModelID:      model.PublicModelID,
			CatalogVisible:     true,
			ProjectAllowed:     false,
			OperationScenarios: []OperationScenario{},
			Callable:           false,
			NotReadyReasons:    []string{},
		}, nil
	}

	var governingRev ModelRevision
	revFound := false
	if model.ActiveRevisionID > 0 {
		err := db.WithContext(ctx).
			Where("id = ? AND catalog_model_id = ? AND lifecycle = ?", model.ActiveRevisionID, model.ID, RevisionLifecyclePublished).
			First(&governingRev).Error
		if err == nil {
			revFound = true
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: load active revision: %v", ErrMaaSUnavailable, err)
		}
	}
	if !revFound && model.PreviewRevisionID > 0 {
		err := db.WithContext(ctx).
			Where("id = ? AND catalog_model_id = ? AND lifecycle = ?", model.PreviewRevisionID, model.ID, RevisionLifecycleValidated).
			First(&governingRev).Error
		if err == nil {
			revFound = true
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: load preview revision: %v", ErrMaaSUnavailable, err)
		}
	}
	if !revFound {
		return &ModelCapabilitiesView{
			ModelID:            model.PublicID,
			RevisionID:         "",
			PublicModelID:      model.PublicModelID,
			CatalogVisible:     true,
			ProjectAllowed:     true,
			OperationScenarios: []OperationScenario{},
			Callable:           false,
			NotReadyReasons:    []string{ReasonPreviewRevisionNotReady},
		}, nil
	}

	validatedSchema, err := ValidateCapabilitySchema(governingRev.SchemaVersion, governingRev.CapabilitySchema)
	if err != nil || governingRev.SchemaHash != validatedSchema.SchemaHash {
		return &ModelCapabilitiesView{
			ModelID:            model.PublicID,
			RevisionID:         governingRev.PublicID,
			PublicModelID:      model.PublicModelID,
			CatalogVisible:     true,
			ProjectAllowed:     true,
			OperationScenarios: []OperationScenario{},
			Callable:           false,
			NotReadyReasons:    []string{ReasonFundingNotReady, ReasonPricingNotReady, ReasonSchemaNotValidated},
		}, nil
	}

	policyScenarios, err := policy.ParseOperationScenarios()
	if err != nil {
		return nil, fmt.Errorf("%w: parse policy scenarios: %v", ErrMaaSUnavailable, err)
	}

	var keyScenarios []OperationScenario
	if applyKeyScope {
		for _, scope := range keyScopes {
			if scope.ModelID == model.PublicID {
				keyScenarios = slices.Clone(scope.OperationScenarios)
				break
			}
		}
	}

	bindings, verifByBinding, err := loadRevisionBindingsAndVerifications(ctx, db, governingRev.ID)
	if err != nil {
		return nil, err
	}
	bindingInputs := buildEffectiveBindingInputs(bindings, verifByBinding)

	effective := ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  validatedSchema.OperationScenarios,
		RevisionSchemaHash: governingRev.SchemaHash,
		Bindings:           bindingInputs,
		PolicyScenarios:    policyScenarios,
		PolicyActive:       true,
		KeyScenarios:       keyScenarios,
		ApplyKeyScope:      applyKeyScope,
		Now:                now,
	})

	reasonSet := make(map[string]struct{})
	if governingRev.Lifecycle == RevisionLifecyclePublished {
		pricingReady, err := isRevisionPricingReady(ctx, db, &governingRev, bindings)
		if err != nil {
			return nil, err
		}
		if !pricingReady {
			reasonSet[ReasonPricingNotReady] = struct{}{}
		}
		if orgID > 0 {
			fundingReady, err := isOrgFundingReady(ctx, db, orgID)
			if err != nil {
				return nil, err
			}
			if !fundingReady {
				reasonSet[ReasonFundingNotReady] = struct{}{}
			}
		}
	} else {
		reasonSet[ReasonFundingNotReady] = struct{}{}
		reasonSet[ReasonPricingNotReady] = struct{}{}
	}

	// Determine candidate scenarios allowed by revision ∩ policy (∩ key) to distinguish missing
	// active route bindings (route_not_ready) from missing trusted evidence (evidence_not_ready).
	revSet := toScenarioSet(validatedSchema.OperationScenarios)
	var keySet map[OperationScenario]struct{}
	if applyKeyScope {
		keySet = toScenarioSet(keyScenarios)
	}
	effectiveSet := toScenarioSet(effective)

	missingRoute := false
	missingEvidence := false
	for _, sc := range policyScenarios {
		if _, inRev := revSet[sc]; !inRev {
			continue
		}
		if applyKeyScope {
			if _, inKey := keySet[sc]; !inKey {
				continue
			}
		}
		if _, isEff := effectiveSet[sc]; !isEff {
			hasActiveBinding := false
			for _, bi := range bindingInputs {
				if bi.Binding.Status == BindingStatusActive && slices.Contains(bi.DeclaredScenarios, sc) {
					hasActiveBinding = true
					break
				}
			}
			if !hasActiveBinding {
				missingRoute = true
			} else {
				missingEvidence = true
			}
		}
	}
	if missingRoute {
		reasonSet[ReasonRouteNotReady] = struct{}{}
	}
	if missingEvidence {
		reasonSet[ReasonEvidenceNotReady] = struct{}{}
	}

	reasons := make([]string, 0, len(reasonSet))
	for r := range reasonSet {
		reasons = append(reasons, r)
	}
	slices.Sort(reasons)

	callable := governingRev.Lifecycle == RevisionLifecyclePublished && len(effective) > 0 && len(reasons) == 0

	return &ModelCapabilitiesView{
		ModelID:            model.PublicID,
		RevisionID:         governingRev.PublicID,
		PublicModelID:      model.PublicModelID,
		CatalogVisible:     true,
		ProjectAllowed:     true,
		OperationScenarios: effective,
		Callable:           callable,
		NotReadyReasons:    reasons,
	}, nil
}

func isRevisionPricingReady(ctx context.Context, db *gorm.DB, rev *ModelRevision, bindings []EndpointBinding) (bool, error) {
	if rev == nil || rev.SalePriceRevisionID <= 0 {
		return false, nil
	}
	var saleRev PriceRevision
	if err := db.WithContext(ctx).Where("id = ?", rev.SalePriceRevisionID).First(&saleRev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("%w: load sale price revision: %v", ErrMaaSUnavailable, err)
	}
	if saleRev.Kind != PriceKindSale || saleRev.Status != PriceStatusPublished {
		return false, nil
	}

	costIDs := make([]int64, 0, len(bindings))
	for _, b := range bindings {
		if b.Status != BindingStatusActive {
			continue
		}
		if b.SubsidyApproved == 1 {
			return true, nil
		}
		if b.CostPriceRevisionID > 0 {
			costIDs = append(costIDs, b.CostPriceRevisionID)
		}
	}
	costIDs = dedupeSortedInt64s(costIDs)
	if len(costIDs) == 0 {
		return false, nil
	}
	for chunk := range slices.Chunk(costIDs, maxSQLInChunkSize) {
		var count int64
		if err := db.WithContext(ctx).
			Model(&PriceRevision{}).
			Where("id IN ? AND kind = ? AND status = ?", chunk, PriceKindCost, PriceStatusPublished).
			Count(&count).Error; err != nil {
			return false, fmt.Errorf("%w: check cost price revisions: %v", ErrMaaSUnavailable, err)
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func isOrgFundingReady(ctx context.Context, db *gorm.DB, orgID int64) (bool, error) {
	if orgID <= 0 {
		return false, nil
	}
	var acct BillingAccount
	if err := db.WithContext(ctx).
		Where("organization_id = ?", orgID).
		First(&acct).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
	}
	return acct.Status == BillingAccountStatusActive && acct.AvailableQuota > 0, nil
}

func verifyProjectReadPrincipal(ctx context.Context, db *gorm.DB, principal MaaSPrincipal) error {
	if !principal.Kind.Valid() || principal.OrganizationID <= 0 || principal.ProjectID <= 0 {
		return fmt.Errorf("%w: invalid MaaS principal", ErrCatalogForbidden)
	}

	ctxDB := db.WithContext(ctx)
	var org Organization
	if err := ctxDB.
		Where("id = ? AND status = ?", principal.OrganizationID, StatusActive).
		First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCatalogNotFound
		}
		return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
	}

	var proj Project
	if err := ctxDB.
		Where("id = ? AND organization_id = ? AND status = ?", principal.ProjectID, principal.OrganizationID, StatusActive).
		First(&proj).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCatalogNotFound
		}
		return fmt.Errorf("%w: load project: %v", ErrMaaSUnavailable, err)
	}

	if principal.IsProjectKey() {
		return nil
	}
	if !principal.IsSession() {
		return ErrCatalogForbidden
	}

	orgRole, err := ResolveOrgRole(ctxDB, principal.OrganizationID, principal.ActorUserID)
	if err != nil {
		return err
	}
	projectRole, err := ResolveProjectRole(ctxDB, principal.OrganizationID, principal.ProjectID, principal.ActorUserID)
	if err != nil {
		return err
	}
	if !CanViewProject(orgRole, projectRole) {
		return ErrCatalogNotFound
	}
	return nil
}

func findProjectModelPolicy(ctx context.Context, db *gorm.DB, orgID, projectID, modelID int64) (*ProjectModelPolicy, error) {
	var policy ProjectModelPolicy
	err := db.WithContext(ctx).
		Where("organization_id = ? AND project_id = ? AND catalog_model_id = ?", orgID, projectID, modelID).
		First(&policy).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: load project model policy: %v", ErrMaaSUnavailable, err)
	}
	return &policy, nil
}

func loadRevisionBindingsAndVerifications(
	ctx context.Context,
	db *gorm.DB,
	revisionID int64,
) ([]EndpointBinding, map[int64][]CapabilityVerification, error) {
	var bindings []EndpointBinding
	if err := db.WithContext(ctx).
		Where("revision_id = ?", revisionID).
		Order("id ASC").
		Find(&bindings).Error; err != nil {
		return nil, nil, fmt.Errorf("%w: list revision bindings: %v", ErrMaaSUnavailable, err)
	}
	verifByBinding := make(map[int64][]CapabilityVerification, len(bindings))
	if len(bindings) == 0 {
		return bindings, verifByBinding, nil
	}
	bindingIDs := make([]int64, len(bindings))
	for i, b := range bindings {
		bindingIDs[i] = b.ID
	}
	var verifs []CapabilityVerification
	if err := db.WithContext(ctx).
		Where("binding_id IN ?", bindingIDs).
		Order("verified_at ASC, id ASC").
		Find(&verifs).Error; err != nil {
		return nil, nil, fmt.Errorf("%w: list capability verifications: %v", ErrMaaSUnavailable, err)
	}
	for _, v := range verifs {
		verifByBinding[v.BindingID] = append(verifByBinding[v.BindingID], v)
	}
	return bindings, verifByBinding, nil
}

func buildEffectiveBindingInputs(bindings []EndpointBinding, verifByBinding map[int64][]CapabilityVerification) []EffectiveBindingInput {
	inputs := make([]EffectiveBindingInput, 0, len(bindings))
	for _, b := range bindings {
		declared, err := UnmarshalOperationScenarios(b.OperationScenarios)
		if err != nil {
			continue
		}
		inputs = append(inputs, EffectiveBindingInput{
			Binding:           b,
			DeclaredScenarios: declared,
			Verifications:     verifByBinding[b.ID],
		})
	}
	return inputs
}

func normalizePagination(page, size int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if size <= 0 {
		size = defaultPageSize
	}
	if size > maxPageSize {
		size = maxPageSize
	}
	return page, size
}
