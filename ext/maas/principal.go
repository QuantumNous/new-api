package maas

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// PrincipalKind distinguishes authenticated browser sessions from project service keys.
type PrincipalKind string

const (
	PrincipalKindSession    PrincipalKind = "session"
	PrincipalKindProjectKey PrincipalKind = "project_key"
)

// Valid reports whether k is a supported MaaS principal kind.
func (k PrincipalKind) Valid() bool {
	return k == PrincipalKindSession || k == PrincipalKindProjectKey
}

// Public ID resource prefixes. Each generated public ID is prefix + 32 hex chars (128-bit random),
// staying within varchar(40).
const (
	PrefixOrganization    = "org_"
	PrefixProject         = "prj_"
	PrefixProjectKey      = "pk_"
	PrefixModelProduct    = "prd_"
	PrefixCatalogModel    = "mdl_"
	PrefixModelRevision   = "rev_"
	PrefixEndpointBinding = "bnd_"
)

const (
	publicIDRandomBytes = 16
	publicIDMaxLen      = 40
)

// OperationScenario identifies a concrete capability tuple without wildcards.
type OperationScenario struct {
	Operation string `json:"operation"`
	Scenario  string `json:"scenario"`
}

// KeyModelScope binds a project key's declared operation scenarios to a specific catalog model public ID.
type KeyModelScope struct {
	ModelID            string              `json:"model_id"`
	OperationScenarios []OperationScenario `json:"operation_scenarios"`
}

// MaaSPrincipal represents the server-verified caller identity for MaaS control and catalog paths.
// Only session principals carry ActorUserID; only project key principals carry ProjectKeyID and Scopes.
type MaaSPrincipal struct {
	Kind           PrincipalKind
	ActorUserID    int
	ProjectKeyID   int64
	OrganizationID int64
	ProjectID      int64
	Scopes         []KeyModelScope
}

// IsSession reports whether the principal is an authenticated dashboard session.
func (p MaaSPrincipal) IsSession() bool {
	return p.Kind == PrincipalKindSession && p.ActorUserID > 0
}

// IsProjectKey reports whether the principal is an authenticated project service key.
func (p MaaSPrincipal) IsProjectKey() bool {
	return p.Kind == PrincipalKindProjectKey && p.ProjectKeyID > 0
}

// ScopesForModel returns the declared operation scenarios for modelPublicID, if present.
func (p MaaSPrincipal) ScopesForModel(modelPublicID string) ([]OperationScenario, bool) {
	for _, scope := range p.Scopes {
		if scope.ModelID == modelPublicID {
			return slices.Clone(scope.OperationScenarios), true
		}
	}
	return nil, false
}

// NewPublicID generates a cryptographically random 128-bit lowercase hex public ID with prefix.
func NewPublicID(prefix string) (string, error) {
	if prefix == "" {
		return "", fmt.Errorf("public ID prefix must not be empty")
	}
	if len(prefix)+publicIDRandomBytes*2 > publicIDMaxLen {
		return "", fmt.Errorf("public ID prefix %q exceeds max length %d", prefix, publicIDMaxLen)
	}
	var buf [publicIDRandomBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate public ID entropy: %w", err)
	}
	return prefix + hex.EncodeToString(buf[:]), nil
}

// SHA256Hex returns the lowercase hex-encoded SHA-256 digest of the exact UTF-8 bytes of s.
func SHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// NormalizeASCIIKey trims whitespace and lowercases an ASCII identifier such as product_key or revision.
func NormalizeASCIIKey(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}
