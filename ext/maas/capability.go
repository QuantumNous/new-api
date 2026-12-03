package maas

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// Atomic modalities defined by MaaS v5.0.
const (
	ModalityText  = "text"
	ModalityImage = "image"
	ModalityVideo = "video"
	ModalityAudio = "audio"
)

// Supported MaaS operations.
const (
	OperationChat            = "chat"
	OperationResponses       = "responses"
	OperationImageGenerate   = "image.generate"
	OperationImageEdit       = "image.edit"
	OperationVideoGenerate   = "video.generate"
	OperationAudioSynthesize = "audio.synthesize"
	OperationAudioTranscribe = "audio.transcribe"
)

// DefaultScenario is the explicit scenario name when an operation has no sub-scenario.
const DefaultScenario = "default"

const maxScenarioLen = 48

var (
	validModalities = []string{
		ModalityText,
		ModalityImage,
		ModalityVideo,
		ModalityAudio,
	}
	validOperations = []string{
		OperationChat,
		OperationResponses,
		OperationImageGenerate,
		OperationImageEdit,
		OperationVideoGenerate,
		OperationAudioSynthesize,
		OperationAudioTranscribe,
	}
)

// IsValidModality reports whether modality is one of the 4 atomic modalities.
func IsValidModality(modality string) bool {
	return slices.Contains(validModalities, modality)
}

// IsValidOperation reports whether operation is a supported MaaS operation.
func IsValidOperation(operation string) bool {
	return slices.Contains(validOperations, operation)
}

// IsValidScenario reports whether scenario is a canonical, non-empty, non-wildcard identifier.
// Scenarios must start with a lowercase ASCII letter or digit and contain only [a-z0-9_-].
func IsValidScenario(scenario string) bool {
	if scenario == "" || len(scenario) > maxScenarioLen {
		return false
	}
	if strings.ContainsAny(scenario, "*? ") {
		return false
	}
	for i := range len(scenario) {
		c := scenario[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLower && !isDigit {
			return false
		}
		if !isLower && !isDigit && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// NormalizeOperationScenarios validates, rejects empty sets, wildcards, unknown operations,
// and duplicates, and returns a deterministically sorted slice of OperationScenario.
func NormalizeOperationScenarios(items []OperationScenario) ([]OperationScenario, error) {
	if len(items) == 0 {
		return nil, errors.New("operation_scenarios must not be empty")
	}
	seen := make(map[OperationScenario]struct{}, len(items))
	normalized := make([]OperationScenario, 0, len(items))
	for _, item := range items {
		if !IsValidOperation(item.Operation) {
			return nil, fmt.Errorf("invalid operation %q", item.Operation)
		}
		if !IsValidScenario(item.Scenario) {
			return nil, fmt.Errorf("invalid scenario %q for operation %q", item.Scenario, item.Operation)
		}
		if _, dup := seen[item]; dup {
			return nil, fmt.Errorf("duplicate operation_scenario (%s, %s)", item.Operation, item.Scenario)
		}
		seen[item] = struct{}{}
		normalized = append(normalized, item)
	}
	sortOperationScenarios(normalized)
	return normalized, nil
}

// IsOperationScenarioSubset reports whether every tuple in sub is present in sup.
func IsOperationScenarioSubset(sub, sup []OperationScenario) bool {
	supSet := make(map[OperationScenario]struct{}, len(sup))
	for _, item := range sup {
		supSet[item] = struct{}{}
	}
	for _, item := range sub {
		if _, ok := supSet[item]; !ok {
			return false
		}
	}
	return true
}

// MarshalOperationScenarios validates, normalizes, and encodes items as JSON using common.Marshal.
func MarshalOperationScenarios(items []OperationScenario) (string, error) {
	normalized, err := NormalizeOperationScenarios(items)
	if err != nil {
		return "", err
	}
	encoded, err := common.Marshal(normalized)
	if err != nil {
		return "", fmt.Errorf("encode operation_scenarios: %w", err)
	}
	return string(encoded), nil
}

// UnmarshalOperationScenarios decodes a JSON array string using common.UnmarshalJsonStr.
// Empty input returns an empty non-nil slice.
func UnmarshalOperationScenarios(raw string) ([]OperationScenario, error) {
	if strings.TrimSpace(raw) == "" {
		return []OperationScenario{}, nil
	}
	var items []OperationScenario
	if err := common.UnmarshalJsonStr(raw, &items); err != nil {
		return nil, fmt.Errorf("decode operation_scenarios: %w", err)
	}
	if len(items) == 0 {
		return []OperationScenario{}, nil
	}
	return NormalizeOperationScenarios(items)
}

// EffectiveBindingInput pairs an endpoint binding with its parsed declared scenarios and verifications.
type EffectiveBindingInput struct {
	Binding           EndpointBinding
	DeclaredScenarios []OperationScenario
	Verifications     []CapabilityVerification
}

// EffectiveScenariosInput provides all runtime facts needed to compute dynamic effective scenarios:
// revision_declared ∩ active_binding_declared ∩ valid_trusted_evidence ∩ project_policy ∩ optional_key_scopes.
type EffectiveScenariosInput struct {
	RevisionScenarios  []OperationScenario
	RevisionSchemaHash string
	Bindings           []EffectiveBindingInput
	PolicyScenarios    []OperationScenario
	PolicyActive       bool
	KeyScenarios       []OperationScenario
	ApplyKeyScope      bool
	Now                int64
}

// ComputeEffectiveScenarios computes the dynamic intersection of revision declarations, active
// endpoint bindings, matching non-expired trusted contract_test verifications, active project
// policy declarations, and (when ApplyKeyScope is true) project key scopes.
// It always returns a non-nil, deterministically sorted slice.
func ComputeEffectiveScenarios(in EffectiveScenariosInput) []OperationScenario {
	if !in.PolicyActive || len(in.RevisionScenarios) == 0 || len(in.PolicyScenarios) == 0 {
		return []OperationScenario{}
	}
	if in.ApplyKeyScope && len(in.KeyScenarios) == 0 {
		return []OperationScenario{}
	}

	revSet := toScenarioSet(in.RevisionScenarios)
	policySet := toScenarioSet(in.PolicyScenarios)
	var keySet map[OperationScenario]struct{}
	if in.ApplyKeyScope {
		keySet = toScenarioSet(in.KeyScenarios)
	}

	effectiveSet := make(map[OperationScenario]struct{})
	for _, b := range in.Bindings {
		if b.Binding.Status != BindingStatusActive {
			continue
		}
		declared := b.DeclaredScenarios
		if len(declared) == 0 && strings.TrimSpace(b.Binding.OperationScenarios) != "" {
			parsed, err := UnmarshalOperationScenarios(b.Binding.OperationScenarios)
			if err != nil {
				continue
			}
			declared = parsed
		}
		for _, sc := range declared {
			if _, ok := revSet[sc]; !ok {
				continue
			}
			if _, ok := policySet[sc]; !ok {
				continue
			}
			if in.ApplyKeyScope {
				if _, ok := keySet[sc]; !ok {
					continue
				}
			}
			if hasValidTrustedEvidence(b.Binding, in.RevisionSchemaHash, sc, b.Verifications, in.Now) {
				effectiveSet[sc] = struct{}{}
			}
		}
	}

	result := make([]OperationScenario, 0, len(effectiveSet))
	for sc := range effectiveSet {
		result = append(result, sc)
	}
	sortOperationScenarios(result)
	return result
}

func hasValidTrustedEvidence(
	binding EndpointBinding,
	revisionSchemaHash string,
	sc OperationScenario,
	verifications []CapabilityVerification,
	now int64,
) bool {
	if binding.ID <= 0 {
		return false
	}
	if !isValidSHA256Hex(revisionSchemaHash) || !isValidSHA256Hex(binding.ConfigFingerprint) {
		return false
	}
	var (
		latest   CapabilityVerification
		hasMatch bool
	)
	for _, v := range verifications {
		if v.BindingID != binding.ID {
			continue
		}
		if v.Operation != sc.Operation || v.Scenario != sc.Scenario {
			continue
		}
		if v.EvidenceKind != EvidenceKindContractTest {
			continue
		}
		if v.ContractHash != revisionSchemaHash {
			continue
		}
		if v.ConfigFingerprint != binding.ConfigFingerprint {
			continue
		}
		if v.VerifiedAt <= 0 || v.VerifiedAt > now {
			continue
		}
		isNewer := !hasMatch ||
			v.VerifiedAt > latest.VerifiedAt ||
			(v.VerifiedAt == latest.VerifiedAt && v.ID > latest.ID) ||
			(v.VerifiedAt == latest.VerifiedAt && v.ID == latest.ID && latest.Result == VerificationResultPassed && v.Result != VerificationResultPassed)
		if isNewer {
			latest = v
			hasMatch = true
		}
	}
	if !hasMatch {
		return false
	}
	return latest.Result == VerificationResultPassed && latest.ExpiresAt > now
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func toScenarioSet(items []OperationScenario) map[OperationScenario]struct{} {
	set := make(map[OperationScenario]struct{}, len(items))
	for _, item := range items {
		set[item] = struct{}{}
	}
	return set
}

func sortOperationScenarios(items []OperationScenario) {
	slices.SortFunc(items, func(a, b OperationScenario) int {
		if c := cmp.Compare(a.Operation, b.Operation); c != 0 {
			return c
		}
		return cmp.Compare(a.Scenario, b.Scenario)
	})
}
