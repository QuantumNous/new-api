package maas

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	// AssetDownloadAudienceUser issues short-lived user download tokens (5m default).
	AssetDownloadAudienceUser = "user"
	// AssetDownloadAudienceSupplier issues supplier-fetch download tokens (15m default).
	AssetDownloadAudienceSupplier = "supplier"

	defaultAssetRetentionTTL = 7 * 24 * time.Hour
	defaultAssetURLBase      = "/maas/v1/assets"
	maxAssetMimeTypeLen      = 128
	assetBatchInLimit        = 500
)

// AssetService manages private MaaS media assets, signed upload/download flows,
// operation-asset links, and safe lifecycle deletion.
type AssetService struct {
	db            *gorm.DB
	storage       AssetStorage
	clock         func() time.Time
	signingSecret []byte
}

// NewAssetService constructs an AssetService backed by db and storage.
// When storage is nil, DefaultAssetStorage() is used. When clock is nil, time.Now is used.
func NewAssetService(db *gorm.DB, storage AssetStorage, clock func() time.Time) *AssetService {
	if storage == nil {
		storage = DefaultAssetStorage()
	}
	if clock == nil {
		clock = time.Now
	}
	return &AssetService{
		db:      db,
		storage: storage,
		clock:   clock,
	}
}

// Storage returns the underlying AssetStorage used by this service.
func (s *AssetService) Storage() AssetStorage {
	if s == nil || s.storage == nil {
		return DefaultAssetStorage()
	}
	return s.storage
}

func (s *AssetService) nowTime() time.Time {
	if s != nil && s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

func (s *AssetService) nowUnix() int64 {
	return s.nowTime().Unix()
}

func (s *AssetService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// AssetView is the external API representation of an Asset (omitting internal storage keys).
type AssetView struct {
	ID              int64  `json:"id"`
	PublicID        string `json:"public_id"`
	OrganizationID  int64  `json:"organization_id"`
	ProjectID       int64  `json:"project_id"`
	OwnerUserID     int    `json:"owner_user_id"`
	ProjectKeyID    int64  `json:"project_key_id"`
	Kind            string `json:"kind"`
	Source          string `json:"source"`
	StorageBackend  string `json:"storage_backend"`
	MimeType        string `json:"mime_type"`
	SizeBytes       int64  `json:"size_bytes"`
	SHA256          string `json:"sha256"`
	Width           int    `json:"width"`
	Height          int    `json:"height"`
	DurationMs      int64  `json:"duration_ms"`
	ValidationState string `json:"validation_state"`
	DeliveryState   string `json:"delivery_state"`
	ExpiresAt       int64  `json:"expires_at"`
	DeletedAt       int64  `json:"deleted_at"`
	Version         int64  `json:"version"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

func toAssetView(a *Asset) AssetView {
	return AssetView{
		ID:              a.ID,
		PublicID:        a.PublicID,
		OrganizationID:  a.OrganizationID,
		ProjectID:       a.ProjectID,
		OwnerUserID:     a.OwnerUserID,
		ProjectKeyID:    a.ProjectKeyID,
		Kind:            a.Kind,
		Source:          a.Source,
		StorageBackend:  a.StorageBackend,
		MimeType:        a.MimeType,
		SizeBytes:       a.SizeBytes,
		SHA256:          a.SHA256,
		Width:           a.Width,
		Height:          a.Height,
		DurationMs:      a.DurationMs,
		ValidationState: a.ValidationState,
		DeliveryState:   a.DeliveryState,
		ExpiresAt:       a.ExpiresAt,
		DeletedAt:       a.DeletedAt,
		Version:         a.Version,
		CreatedAt:       a.CreatedAt,
		UpdatedAt:       a.UpdatedAt,
	}
}

// CreateUploadIntentInput defines inputs for creating a new upload intent.
type CreateUploadIntentInput struct {
	OrganizationID int64
	ProjectID      int64
	OwnerUserID    int
	ProjectKeyID   int64
	Kind           string
	MimeType       string
	SizeBytes      int64
	MaxBytes       int64
	TTL            time.Duration
	UploadURLBase  string
}

// UploadIntentView returns the pending asset record and a short-lived signed upload URL/token.
type UploadIntentView struct {
	Asset       AssetView `json:"asset"`
	UploadToken string    `json:"upload_token"`
	UploadURL   string    `json:"upload_url"`
	ExpiresAt   int64     `json:"expires_at"`
	MaxBytes    int64     `json:"max_bytes"`
}

// CompleteUploadInput defines inputs for finalizing an uploaded asset with optional metadata/digest checks.
type CompleteUploadInput struct {
	OrganizationID int64
	ProjectID      int64
	ProjectKeyID   int64
	AssetPublicID  string
	MimeType       string
	SHA256         string
	Width          int
	Height         int
	DurationMs     int64
}

// ListAssetsInput defines filters and pagination for listing tenant assets.
type ListAssetsInput struct {
	OrganizationID  int64
	ProjectID       int64
	ProjectKeyID    int64
	Kind            string
	DeliveryState   string
	ValidationState string
	Page            PageRequest
}

// CreateDownloadURLInput defines inputs for issuing a signed short-TTL download URL.
type CreateDownloadURLInput struct {
	OrganizationID  int64
	ProjectID       int64
	ProjectKeyID    int64
	AssetPublicID   string
	Audience        string // "user" | "supplier"
	DownloadURLBase string
}

// DownloadURLView returns a signed short-TTL download URL and token for an asset.
type DownloadURLView struct {
	AssetPublicID string `json:"asset_public_id"`
	Audience      string `json:"audience"`
	Token         string `json:"token"`
	URL           string `json:"url"`
	ExpiresAt     int64  `json:"expires_at"`
}

// OperationAssetView joins an OperationAsset link with key metadata from its Asset.
type OperationAssetView struct {
	ID            int64  `json:"id"`
	OperationID   int64  `json:"operation_id"`
	AssetID       int64  `json:"asset_id"`
	AssetPublicID string `json:"asset_public_id"`
	Role          string `json:"role"`
	Position      int    `json:"position"`
	AttemptID     int64  `json:"attempt_id"`
	Kind          string `json:"kind"`
	MimeType      string `json:"mime_type"`
	SizeBytes     int64  `json:"size_bytes"`
	DeliveryState string `json:"delivery_state"`
	CreatedAt     int64  `json:"created_at"`
}

// CreateUploadIntent creates a pending Asset record and returns a short-lived signed upload URL/token.
func (s *AssetService) CreateUploadIntent(ctx context.Context, in CreateUploadIntentInput) (*UploadIntentView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if in.OrganizationID <= 0 || in.ProjectID <= 0 {
		return nil, fmt.Errorf("%w: organization_id and project_id are required", ErrInvalidInput)
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = AssetKindInput
	}
	if !IsValidAssetKind(kind) {
		return nil, fmt.Errorf("%w: invalid asset kind %q", ErrInvalidInput, kind)
	}
	mimeType := normalizeMimeType(in.MimeType)
	if mimeType == "" || len(mimeType) > maxAssetMimeTypeLen || !isAllowedAssetMimeType(mimeType) {
		return nil, fmt.Errorf("%w: unsupported mime_type %q", ErrInvalidInput, mimeType)
	}
	maxBytes := in.MaxBytes
	if maxBytes <= 0 || maxBytes > DefaultMaxAssetBytes {
		maxBytes = DefaultMaxAssetBytes
	}
	if in.SizeBytes < 0 || in.SizeBytes > maxBytes {
		return nil, fmt.Errorf("%w: size_bytes must be between 0 and %d", ErrInvalidInput, maxBytes)
	}

	pubID, err := NewPublicID(PrefixAsset)
	if err != nil {
		return nil, fmt.Errorf("generate asset public id: %w", err)
	}

	now := s.nowUnix()
	retention := in.TTL
	if retention <= 0 {
		retention = defaultAssetRetentionTTL
	}
	assetExpiresAt := now + int64(retention.Seconds())
	storageKey := fmt.Sprintf("org_%d/proj_%d/%s", in.OrganizationID, in.ProjectID, pubID)

	asset := Asset{
		PublicID:        pubID,
		OrganizationID:  in.OrganizationID,
		ProjectID:       in.ProjectID,
		OwnerUserID:     in.OwnerUserID,
		ProjectKeyID:    in.ProjectKeyID,
		Kind:            kind,
		Source:          AssetSourceUpload,
		StorageBackend:  s.Storage().BackendName(),
		StorageKey:      storageKey,
		MimeType:        mimeType,
		SizeBytes:       0,
		SHA256:          "",
		ValidationState: AssetValidationPending,
		DeliveryState:   DeliveryStatePending,
		ExpiresAt:       assetExpiresAt,
		Version:         1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(&asset).Error; err != nil {
		return nil, fmt.Errorf("create asset upload intent: %w", err)
	}

	tokenExpiresAt := now + int64(DefaultAssetUploadTokenTTL.Seconds())
	token, err := SignAssetToken(asset.PublicID, AssetTokenScopeUpload, now, tokenExpiresAt, s.signingSecret)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(in.UploadURLBase), "/")
	if base == "" {
		base = defaultAssetURLBase
	}
	uploadURL := fmt.Sprintf("%s/%s/content?token=%s", base, asset.PublicID, url.QueryEscape(token))

	return &UploadIntentView{
		Asset:       toAssetView(&asset),
		UploadToken: token,
		UploadURL:   uploadURL,
		ExpiresAt:   tokenExpiresAt,
		MaxBytes:    maxBytes,
	}, nil
}

type assetStorageRenamer interface {
	Rename(ctx context.Context, srcKey, dstKey string) error
}

// PutSignedUpload verifies an upload token, streams body into private storage, and records size/SHA-256.
func (s *AssetService) PutSignedUpload(ctx context.Context, assetPublicID, token string, body io.Reader, contentType string) (*AssetView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, fmt.Errorf("%w: upload body is required", ErrInvalidInput)
	}
	now := s.nowUnix()
	if _, err := VerifyAssetToken(token, assetPublicID, AssetTokenScopeUpload, now, s.signingSecret); err != nil {
		return nil, err
	}

	mimeType := ""
	if strings.TrimSpace(contentType) != "" {
		mimeType = normalizeMimeType(contentType)
		if mimeType == "" || len(mimeType) > maxAssetMimeTypeLen || !isAllowedAssetMimeType(mimeType) {
			return nil, fmt.Errorf("%w: unsupported mime_type %q", ErrInvalidInput, mimeType)
		}
	}

	var asset Asset
	if err := db.Where("public_id = ?", assetPublicID).First(&asset).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if asset.DeliveryState == DeliveryStateDeleted || asset.DeletedAt > 0 {
		return nil, ErrNotFound
	}
	if asset.ExpiresAt > 0 && now >= asset.ExpiresAt {
		return nil, fmt.Errorf("%w: asset upload intent expired", ErrConflict)
	}
	if asset.DeliveryState != DeliveryStatePending {
		return nil, fmt.Errorf("%w: asset is not awaiting upload", ErrConflict)
	}
	if mimeType == "" && !isAllowedAssetMimeType(normalizeMimeType(asset.MimeType)) {
		return nil, fmt.Errorf("%w: unsupported mime_type %q", ErrInvalidInput, asset.MimeType)
	}

	var randBuf [16]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return nil, fmt.Errorf("generate staging key: %w", err)
	}
	stagingKey := asset.StorageKey + ".tmp." + hex.EncodeToString(randBuf[:])
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = s.Storage().Delete(ctx, stagingKey)
		}
	}()

	size, digest, err := s.Storage().Put(ctx, stagingKey, body, DefaultMaxAssetBytes)
	if err != nil {
		return nil, err
	}
	if size <= 0 {
		return nil, fmt.Errorf("%w: uploaded asset must not be empty", ErrInvalidInput)
	}

	var updated Asset
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("id = ?", asset.ID).First(&updated).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if updated.DeliveryState == DeliveryStateDeleted || updated.DeletedAt > 0 {
			return ErrNotFound
		}
		if updated.ExpiresAt > 0 && now >= updated.ExpiresAt {
			return fmt.Errorf("%w: asset upload intent expired", ErrConflict)
		}
		if updated.DeliveryState != DeliveryStatePending {
			return fmt.Errorf("%w: asset is not awaiting upload", ErrConflict)
		}
		updates := map[string]any{
			"size_bytes":       size,
			"sha256":           digest,
			"validation_state": AssetValidationValidated,
			"delivery_state":   DeliveryStateReady,
			"version":          updated.Version + 1,
			"updated_at":       now,
		}
		if mimeType != "" {
			updates["mime_type"] = mimeType
			updated.MimeType = mimeType
		}
		res := tx.Model(&Asset{}).
			Where("id = ? AND delivery_state = ? AND version = ?", updated.ID, DeliveryStatePending, updated.Version).
			Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("%w: asset is not awaiting upload", ErrConflict)
		}

		if renamer, ok := s.Storage().(assetStorageRenamer); ok {
			if err := renamer.Rename(ctx, stagingKey, updated.StorageKey); err != nil {
				return err
			}
			cleanupStaging = false
		} else {
			rc, err := s.Storage().Open(ctx, stagingKey)
			if err != nil {
				return err
			}
			_, _, putErr := s.Storage().Put(ctx, updated.StorageKey, rc, DefaultMaxAssetBytes)
			closeErr := rc.Close()
			if putErr != nil {
				return putErr
			}
			if closeErr != nil {
				return closeErr
			}
		}

		updated.SizeBytes = size
		updated.SHA256 = digest
		updated.ValidationState = AssetValidationValidated
		updated.DeliveryState = DeliveryStateReady
		updated.Version++
		updated.UpdatedAt = now
		return nil
	})
	if err != nil {
		return nil, err
	}
	view := toAssetView(&updated)
	return &view, nil
}

// CompleteUpload validates that an asset's bytes are stored, optionally verifies SHA-256 and records media dimensions,
// and marks the asset validated and ready.
func (s *AssetService) CompleteUpload(ctx context.Context, in CompleteUploadInput) (*AssetView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if in.OrganizationID <= 0 || in.ProjectID <= 0 || strings.TrimSpace(in.AssetPublicID) == "" {
		return nil, fmt.Errorf("%w: organization_id, project_id, and asset_public_id are required", ErrInvalidInput)
	}
	if in.Width < 0 || in.Height < 0 || in.DurationMs < 0 {
		return nil, fmt.Errorf("%w: media dimensions and duration must be non-negative", ErrInvalidInput)
	}
	mimeType := ""
	if strings.TrimSpace(in.MimeType) != "" {
		mimeType = normalizeMimeType(in.MimeType)
		if mimeType == "" || len(mimeType) > maxAssetMimeTypeLen || !isAllowedAssetMimeType(mimeType) {
			return nil, fmt.Errorf("%w: unsupported mime_type %q", ErrInvalidInput, mimeType)
		}
	}

	now := s.nowUnix()
	var asset Asset
	err = db.Transaction(func(tx *gorm.DB) error {
		q := lockForUpdate(tx).
			Where("organization_id = ? AND project_id = ? AND public_id = ?", in.OrganizationID, in.ProjectID, in.AssetPublicID)
		if in.ProjectKeyID > 0 {
			q = q.Where("project_key_id = ?", in.ProjectKeyID)
		}
		if err := q.First(&asset).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if asset.DeliveryState == DeliveryStateDeleted || asset.DeletedAt > 0 {
			return ErrNotFound
		}
		if asset.ExpiresAt > 0 && now >= asset.ExpiresAt {
			return fmt.Errorf("%w: asset expired", ErrConflict)
		}
		if asset.SizeBytes <= 0 || asset.SHA256 == "" {
			return fmt.Errorf("%w: asset content has not been uploaded", ErrConflict)
		}
		if expectedHash := strings.ToLower(strings.TrimSpace(in.SHA256)); expectedHash != "" && expectedHash != strings.ToLower(asset.SHA256) {
			return fmt.Errorf("%w: sha256 mismatch", ErrConflict)
		}

		updates := map[string]any{
			"validation_state": AssetValidationValidated,
			"delivery_state":   DeliveryStateReady,
			"version":          asset.Version + 1,
			"updated_at":       now,
		}
		if mimeType != "" {
			updates["mime_type"] = mimeType
			asset.MimeType = mimeType
		}
		if in.Width > 0 {
			updates["width"] = in.Width
			asset.Width = in.Width
		}
		if in.Height > 0 {
			updates["height"] = in.Height
			asset.Height = in.Height
		}
		if in.DurationMs > 0 {
			updates["duration_ms"] = in.DurationMs
			asset.DurationMs = in.DurationMs
		}
		if err := tx.Model(&Asset{}).Where("id = ?", asset.ID).Updates(updates).Error; err != nil {
			return err
		}
		asset.ValidationState = AssetValidationValidated
		asset.DeliveryState = DeliveryStateReady
		asset.Version++
		asset.UpdatedAt = now
		return nil
	})
	if err != nil {
		return nil, err
	}
	view := toAssetView(&asset)
	return &view, nil
}

// ListAssets returns a paginated list of non-deleted assets for an organization and project.
func (s *AssetService) ListAssets(ctx context.Context, in ListAssetsInput) (*PageResponse[AssetView], error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if in.OrganizationID <= 0 || in.ProjectID <= 0 {
		return nil, fmt.Errorf("%w: organization_id and project_id are required", ErrInvalidInput)
	}
	if in.Kind != "" && !IsValidAssetKind(in.Kind) {
		return nil, fmt.Errorf("%w: invalid asset kind %q", ErrInvalidInput, in.Kind)
	}
	if in.DeliveryState != "" && !IsValidAssetDeliveryState(in.DeliveryState) {
		return nil, fmt.Errorf("%w: invalid delivery_state %q", ErrInvalidInput, in.DeliveryState)
	}
	if in.ValidationState != "" && !IsValidAssetValidationState(in.ValidationState) {
		return nil, fmt.Errorf("%w: invalid validation_state %q", ErrInvalidInput, in.ValidationState)
	}

	page, size, offset := NormalizePage(in.Page)
	q := db.Model(&Asset{}).
		Where("organization_id = ? AND project_id = ? AND delivery_state <> ?", in.OrganizationID, in.ProjectID, DeliveryStateDeleted)
	if in.ProjectKeyID > 0 {
		q = q.Where("project_key_id = ?", in.ProjectKeyID)
	}
	if in.Kind != "" {
		q = q.Where("kind = ?", in.Kind)
	}
	if in.DeliveryState != "" {
		q = q.Where("delivery_state = ?", in.DeliveryState)
	}
	if in.ValidationState != "" {
		q = q.Where("validation_state = ?", in.ValidationState)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []Asset
	if err := q.Order("created_at DESC, id DESC").Offset(offset).Limit(size).Find(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]AssetView, 0, len(rows))
	for i := range rows {
		items = append(items, toAssetView(&rows[i]))
	}
	return &PageResponse[AssetView]{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	}, nil
}

// GetAsset retrieves a single non-deleted asset scoped to (orgID, projectID, publicID),
// optionally restricted to a specific projectKeyID when > 0.
func (s *AssetService) GetAsset(ctx context.Context, orgID, projectID int64, publicID string, projectKeyID ...int64) (*AssetView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if orgID <= 0 || projectID <= 0 || strings.TrimSpace(publicID) == "" {
		return nil, fmt.Errorf("%w: organization_id, project_id, and public_id are required", ErrInvalidInput)
	}
	q := db.Where("organization_id = ? AND project_id = ? AND public_id = ? AND delivery_state <> ?",
		orgID, projectID, publicID, DeliveryStateDeleted)
	if len(projectKeyID) > 0 && projectKeyID[0] > 0 {
		q = q.Where("project_key_id = ?", projectKeyID[0])
	}
	var asset Asset
	if err := q.First(&asset).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	view := toAssetView(&asset)
	return &view, nil
}

// CreateDownloadURL issues a short-lived signed download URL for an audience ("user" or "supplier")
// with distinct scopes and TTLs.
func (s *AssetService) CreateDownloadURL(ctx context.Context, in CreateDownloadURLInput) (*DownloadURLView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if in.OrganizationID <= 0 || in.ProjectID <= 0 || strings.TrimSpace(in.AssetPublicID) == "" {
		return nil, fmt.Errorf("%w: organization_id, project_id, and asset_public_id are required", ErrInvalidInput)
	}

	var (
		scope string
		ttl   time.Duration
	)
	switch in.Audience {
	case AssetDownloadAudienceUser:
		scope = AssetTokenScopeDownloadUser
		ttl = DefaultAssetUserDownloadTokenTTL
	case AssetDownloadAudienceSupplier:
		scope = AssetTokenScopeDownloadSupplier
		ttl = DefaultAssetSupplierDownloadTokenTTL
	default:
		return nil, fmt.Errorf("%w: audience must be %q or %q", ErrInvalidInput, AssetDownloadAudienceUser, AssetDownloadAudienceSupplier)
	}

	q := db.Where("organization_id = ? AND project_id = ? AND public_id = ?",
		in.OrganizationID, in.ProjectID, in.AssetPublicID)
	if in.ProjectKeyID > 0 {
		q = q.Where("project_key_id = ?", in.ProjectKeyID)
	}
	var asset Asset
	if err := q.First(&asset).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	now := s.nowUnix()
	if asset.DeliveryState == DeliveryStateDeleted || asset.DeletedAt > 0 {
		return nil, ErrNotFound
	}
	if asset.ExpiresAt > 0 && now >= asset.ExpiresAt {
		return nil, ErrNotFound
	}
	if asset.DeliveryState != DeliveryStateReady {
		return nil, fmt.Errorf("%w: asset is not ready for download", ErrConflict)
	}

	expiresAt := now + int64(ttl.Seconds())
	if asset.ExpiresAt > 0 && expiresAt > asset.ExpiresAt {
		expiresAt = asset.ExpiresAt
	}
	token, err := SignAssetToken(asset.PublicID, scope, now, expiresAt, s.signingSecret)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(in.DownloadURLBase), "/")
	if base == "" {
		base = defaultAssetURLBase
	}
	downloadURL := fmt.Sprintf("%s/%s/content?token=%s", base, asset.PublicID, url.QueryEscape(token))
	return &DownloadURLView{
		AssetPublicID: asset.PublicID,
		Audience:      in.Audience,
		Token:         token,
		URL:           downloadURL,
		ExpiresAt:     expiresAt,
	}, nil
}

// OpenSignedDownload verifies a signed user or supplier download token and returns the object stream and Asset record.
func (s *AssetService) OpenSignedDownload(ctx context.Context, assetPublicID, token string) (io.ReadCloser, *Asset, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, nil, err
	}
	now := s.nowUnix()
	claims, err := VerifyAssetToken(token, assetPublicID, "", now, s.signingSecret)
	if err != nil {
		return nil, nil, err
	}
	if claims.Scope != AssetTokenScopeDownloadUser && claims.Scope != AssetTokenScopeDownloadSupplier {
		return nil, nil, fmt.Errorf("%w: token is not scoped for download", ErrUnauthorized)
	}

	var asset Asset
	if err := db.Where("public_id = ?", assetPublicID).First(&asset).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	if asset.DeliveryState == DeliveryStateDeleted || asset.DeletedAt > 0 {
		return nil, nil, ErrNotFound
	}
	if asset.ExpiresAt > 0 && now >= asset.ExpiresAt {
		return nil, nil, ErrNotFound
	}
	if asset.DeliveryState != DeliveryStateReady {
		return nil, nil, fmt.Errorf("%w: asset is not ready for download", ErrConflict)
	}

	rc, err := s.Storage().Open(ctx, asset.StorageKey)
	if err != nil {
		return nil, nil, err
	}
	return rc, &asset, nil
}

// DeleteAsset soft-deletes an asset and removes its private storage object.
// It rejects with ErrConflict if the asset is referenced in maas_operation_assets by any non-terminal maas_operations row.
// When projectKeyID > 0 is provided, only assets belonging to that project key may be deleted (otherwise ErrNotFound).
func (s *AssetService) DeleteAsset(ctx context.Context, orgID, projectID int64, publicID string, projectKeyID ...int64) error {
	db, err := s.requireDB(ctx)
	if err != nil {
		return err
	}
	if orgID <= 0 || projectID <= 0 || strings.TrimSpace(publicID) == "" {
		return fmt.Errorf("%w: organization_id, project_id, and public_id are required", ErrInvalidInput)
	}

	var scopedKeyID int64
	if len(projectKeyID) > 0 && projectKeyID[0] > 0 {
		scopedKeyID = projectKeyID[0]
	}

	now := s.nowUnix()
	var storageKey string
	err = db.Transaction(func(tx *gorm.DB) error {
		q := lockForUpdate(tx).
			Where("organization_id = ? AND project_id = ? AND public_id = ?", orgID, projectID, publicID)
		if scopedKeyID > 0 {
			q = q.Where("project_key_id = ?", scopedKeyID)
		}
		var asset Asset
		if err := q.First(&asset).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if asset.DeliveryState == DeliveryStateDeleted || asset.DeletedAt > 0 {
			return ErrNotFound
		}

		opAssetTable := OperationAsset{}.TableName()
		opTable := Operation{}.TableName()
		var activeRefCount int64
		if err := tx.Table(opAssetTable).
			Joins("JOIN "+opTable+" ON "+opTable+".id = "+opAssetTable+".operation_id").
			Where(opAssetTable+".asset_id = ? AND "+opTable+".execution_state NOT IN ?", asset.ID, validTerminalExecStates).
			Count(&activeRefCount).Error; err != nil {
			return err
		}
		if activeRefCount > 0 {
			return fmt.Errorf("%w: asset is referenced by an active operation", ErrConflict)
		}

		if err := tx.Model(&Asset{}).Where("id = ?", asset.ID).Updates(map[string]any{
			"delivery_state": DeliveryStateDeleted,
			"deleted_at":     now,
			"version":        asset.Version + 1,
			"updated_at":     now,
		}).Error; err != nil {
			return err
		}
		storageKey = asset.StorageKey
		return nil
	})
	if err != nil {
		return err
	}
	if storageKey != "" {
		_ = s.Storage().Delete(ctx, storageKey)
	}
	return nil
}

// AttachOperationAssetTx inserts an OperationAsset link inside an existing DB transaction.
func (s *AssetService) AttachOperationAssetTx(tx *gorm.DB, opID, assetID int64, role string, position int, attemptID int64) error {
	if tx == nil {
		return ErrMaaSUnavailable
	}
	if opID <= 0 || assetID <= 0 {
		return fmt.Errorf("%w: operation_id and asset_id are required", ErrInvalidInput)
	}
	if !IsValidOperationAssetRole(role) {
		return fmt.Errorf("%w: invalid operation asset role %q", ErrInvalidInput, role)
	}
	if position < 0 {
		return fmt.Errorf("%w: position must be non-negative", ErrInvalidInput)
	}
	link := OperationAsset{
		OperationID: opID,
		AssetID:     assetID,
		Role:        role,
		Position:    position,
		AttemptID:   attemptID,
		CreatedAt:   s.nowUnix(),
	}
	if err := tx.Create(&link).Error; err != nil {
		if isUniqueConstraintError(err) {
			return fmt.Errorf("%w: duplicate operation asset link", ErrConflict)
		}
		return err
	}
	return nil
}

// ListOperationAssets returns all assets linked to an operation ordered by role, position, and ID.
func (s *AssetService) ListOperationAssets(ctx context.Context, opID int64) ([]OperationAssetView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if opID <= 0 {
		return nil, fmt.Errorf("%w: operation_id is required", ErrInvalidInput)
	}
	var links []OperationAsset
	if err := db.Where("operation_id = ?", opID).
		Order("role ASC, position ASC, id ASC").
		Find(&links).Error; err != nil {
		return nil, err
	}
	if len(links) == 0 {
		return []OperationAssetView{}, nil
	}

	seen := make(map[int64]struct{}, len(links))
	assetIDs := make([]int64, 0, len(links))
	for _, l := range links {
		if _, ok := seen[l.AssetID]; !ok {
			seen[l.AssetID] = struct{}{}
			assetIDs = append(assetIDs, l.AssetID)
		}
	}

	assetMap := make(map[int64]Asset, len(assetIDs))
	for start := 0; start < len(assetIDs); start += assetBatchInLimit {
		end := min(start+assetBatchInLimit, len(assetIDs))
		var batch []Asset
		if err := db.Where("id IN ?", assetIDs[start:end]).Find(&batch).Error; err != nil {
			return nil, err
		}
		for _, a := range batch {
			assetMap[a.ID] = a
		}
	}

	views := make([]OperationAssetView, 0, len(links))
	for _, l := range links {
		v := OperationAssetView{
			ID:          l.ID,
			OperationID: l.OperationID,
			AssetID:     l.AssetID,
			Role:        l.Role,
			Position:    l.Position,
			AttemptID:   l.AttemptID,
			CreatedAt:   l.CreatedAt,
		}
		if a, ok := assetMap[l.AssetID]; ok {
			v.AssetPublicID = a.PublicID
			v.Kind = a.Kind
			v.MimeType = a.MimeType
			v.SizeBytes = a.SizeBytes
			v.DeliveryState = a.DeliveryState
		}
		views = append(views, v)
	}
	return views, nil
}
