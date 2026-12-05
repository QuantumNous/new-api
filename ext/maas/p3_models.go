package maas

import (
	"slices"

	"gorm.io/gorm"
)

// Public ID prefix for P3 media assets.
const PrefixAsset = "ast_"

// Asset kinds, sources, validation states, delivery states, and operation-asset roles.
const (
	AssetKindInput      = "input"
	AssetKindReference  = "reference"
	AssetKindMask       = "mask"
	AssetKindFirstFrame = "first_frame"
	AssetKindLastFrame  = "last_frame"
	AssetKindOutput     = "output"
	AssetKindThumbnail  = "thumbnail"
	AssetKindAudio      = "audio"

	AssetSourceUpload           = "upload"
	AssetSourceUpstreamTransfer = "upstream_transfer"
	AssetSourceGenerated        = "generated"

	AssetValidationPending   = "pending"
	AssetValidationValidated = "validated"
	AssetValidationRejected  = "rejected"

	DeliveryStateDeleted = "deleted"

	OperationAssetRoleInput     = "input"
	OperationAssetRoleReference = "reference"
	OperationAssetRoleMask      = "mask"
	OperationAssetRoleOutput    = "output"
	OperationAssetRoleThumbnail = "thumbnail"
)

var (
	validAssetKinds = []string{
		AssetKindInput,
		AssetKindReference,
		AssetKindMask,
		AssetKindFirstFrame,
		AssetKindLastFrame,
		AssetKindOutput,
		AssetKindThumbnail,
		AssetKindAudio,
	}
	validAssetSources = []string{
		AssetSourceUpload,
		AssetSourceUpstreamTransfer,
		AssetSourceGenerated,
	}
	validAssetValidationStates = []string{
		AssetValidationPending,
		AssetValidationValidated,
		AssetValidationRejected,
	}
	validAssetDeliveryStates = []string{
		DeliveryStatePending,
		DeliveryStateTransferring,
		DeliveryStateReady,
		DeliveryStateTransferFailed,
		DeliveryStateExpired,
		DeliveryStateDeleted,
	}
	validOperationAssetRoles = []string{
		OperationAssetRoleInput,
		OperationAssetRoleReference,
		OperationAssetRoleMask,
		OperationAssetRoleOutput,
		OperationAssetRoleThumbnail,
	}
)

// IsValidAssetKind reports whether v is an allowed Asset.Kind value.
func IsValidAssetKind(v string) bool { return slices.Contains(validAssetKinds, v) }

// IsValidAssetSource reports whether v is an allowed Asset.Source value.
func IsValidAssetSource(v string) bool { return slices.Contains(validAssetSources, v) }

// IsValidAssetValidationState reports whether v is an allowed Asset.ValidationState value.
func IsValidAssetValidationState(v string) bool {
	return slices.Contains(validAssetValidationStates, v)
}

// IsValidAssetDeliveryState reports whether v is an allowed Asset.DeliveryState value.
func IsValidAssetDeliveryState(v string) bool {
	return slices.Contains(validAssetDeliveryStates, v)
}

// IsValidOperationAssetRole reports whether v is an allowed OperationAsset.Role value.
func IsValidOperationAssetRole(v string) bool {
	return slices.Contains(validOperationAssetRoles, v)
}

// PageResponse is the standard paginated list payload returned by MaaS service list methods.
type PageResponse[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
	Page  int   `json:"page"`
	Size  int   `json:"size"`
}

// Asset stores metadata and lifecycle state for a tenant-scoped private media object
// (table: maas_assets).
type Asset struct {
	ID              int64  `json:"id" gorm:"primaryKey"`
	PublicID        string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_asset_public_id"`
	OrganizationID  int64  `json:"organization_id" gorm:"not null;index:idx_maas_asset_org_proj_created,priority:1"`
	ProjectID       int64  `json:"project_id" gorm:"not null;index:idx_maas_asset_org_proj_created,priority:2"`
	OwnerUserID     int    `json:"owner_user_id" gorm:"not null"`
	ProjectKeyID    int64  `json:"project_key_id" gorm:"not null"`
	Kind            string `json:"kind" gorm:"type:varchar(24);not null;index:idx_maas_asset_kind"`
	Source          string `json:"source" gorm:"type:varchar(32);not null"`
	StorageBackend  string `json:"storage_backend" gorm:"type:varchar(32);not null"`
	StorageKey      string `json:"-" gorm:"type:varchar(255);not null"`
	OriginalURL     string `json:"original_url" gorm:"type:text"`
	MimeType        string `json:"mime_type" gorm:"type:varchar(128);not null"`
	SizeBytes       int64  `json:"size_bytes" gorm:"type:bigint;not null"`
	SHA256          string `json:"sha256" gorm:"type:varchar(64);not null;index:idx_maas_asset_sha256"`
	Width           int    `json:"width" gorm:"not null"`
	Height          int    `json:"height" gorm:"not null"`
	DurationMs      int64  `json:"duration_ms" gorm:"type:bigint;not null"`
	ValidationState string `json:"validation_state" gorm:"type:varchar(24);not null;index:idx_maas_asset_validation"`
	DeliveryState   string `json:"delivery_state" gorm:"type:varchar(24);not null;index:idx_maas_asset_delivery"`
	ExpiresAt       int64  `json:"expires_at" gorm:"type:bigint;not null;index:idx_maas_asset_expires"`
	DeletedAt       int64  `json:"deleted_at" gorm:"type:bigint;not null"`
	Version         int64  `json:"version" gorm:"not null"`
	CreatedAt       int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_maas_asset_org_proj_created,priority:3"`
	UpdatedAt       int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (Asset) TableName() string { return "maas_assets" }

func (a *Asset) BeforeCreate(_ *gorm.DB) error {
	if a.Version == 0 {
		a.Version = 1
	}
	if a.Source == "" {
		a.Source = AssetSourceUpload
	}
	if a.ValidationState == "" {
		a.ValidationState = AssetValidationPending
	}
	if a.DeliveryState == "" {
		a.DeliveryState = DeliveryStatePending
	}
	return nil
}

// OperationAsset links an Operation (and optional OperationAttempt) to an Asset
// with an explicit role and position (table: maas_operation_assets).
type OperationAsset struct {
	ID          int64  `json:"id" gorm:"primaryKey"`
	OperationID int64  `json:"operation_id" gorm:"not null;uniqueIndex:idx_maas_op_asset_unique,priority:1;index:idx_maas_op_asset_op"`
	AssetID     int64  `json:"asset_id" gorm:"not null;uniqueIndex:idx_maas_op_asset_unique,priority:2;index:idx_maas_op_asset_asset"`
	Role        string `json:"role" gorm:"type:varchar(24);not null;uniqueIndex:idx_maas_op_asset_unique,priority:3"`
	Position    int    `json:"position" gorm:"not null;uniqueIndex:idx_maas_op_asset_unique,priority:4"`
	AttemptID   int64  `json:"attempt_id" gorm:"not null"`
	CreatedAt   int64  `json:"created_at" gorm:"type:bigint;not null"`
}

func (OperationAsset) TableName() string { return "maas_operation_assets" }
