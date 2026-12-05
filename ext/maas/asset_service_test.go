package maas

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupAssetServiceTest(t *testing.T) (*AssetService, *LocalPrivateAssetStorage, *time.Time) {
	t.Helper()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	storage, err := NewLocalPrivateAssetStorage(t.TempDir())
	require.NoError(t, err)

	now := time.Unix(1_760_000_000, 0).UTC()
	svc := NewAssetService(db, storage, func() time.Time { return now })
	return svc, storage, &now
}

func TestAssetServiceUploadDownloadAndDeleteGuard(t *testing.T) {
	ctx := context.Background()
	svc, _, now := setupAssetServiceTest(t)

	const (
		orgID  int64 = 101
		projID int64 = 202
		userID int   = 303
	)

	// 1. Create upload intent.
	intent, err := svc.CreateUploadIntent(ctx, CreateUploadIntentInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		OwnerUserID:    userID,
		Kind:           AssetKindInput,
		MimeType:       "image/png",
		SizeBytes:      128,
	})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(intent.Asset.PublicID, PrefixAsset))
	assert.Equal(t, DeliveryStatePending, intent.Asset.DeliveryState)
	assert.Equal(t, AssetValidationPending, intent.Asset.ValidationState)
	assert.Equal(t, now.Unix()+int64(DefaultAssetUploadTokenTTL.Seconds()), intent.ExpiresAt)
	assert.NotEmpty(t, intent.UploadToken)
	assert.Contains(t, intent.UploadURL, intent.Asset.PublicID)

	// Download URL must fail before upload is completed.
	_, err = svc.CreateDownloadURL(ctx, CreateDownloadURLInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		AssetPublicID:  intent.Asset.PublicID,
		Audience:       AssetDownloadAudienceUser,
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrConflict))

	// CompleteUpload must fail before bytes are uploaded.
	_, err = svc.CompleteUpload(ctx, CompleteUploadInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		AssetPublicID:  intent.Asset.PublicID,
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrConflict))

	// 2. Signed upload with tampered token must fail.
	payload := []byte("png-binary-payload-hello-maas-p3")
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	_, err = svc.PutSignedUpload(ctx, intent.Asset.PublicID, intent.UploadToken+"tamper", bytes.NewReader(payload), "image/png")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrUnauthorized))

	// Valid signed upload succeeds.
	uploaded, err := svc.PutSignedUpload(ctx, intent.Asset.PublicID, intent.UploadToken, bytes.NewReader(payload), "image/png; charset=binary")
	require.NoError(t, err)
	assert.Equal(t, int64(len(payload)), uploaded.SizeBytes)
	assert.Equal(t, wantSHA, uploaded.SHA256)
	assert.Equal(t, "image/png", uploaded.MimeType)
	assert.Equal(t, DeliveryStateReady, uploaded.DeliveryState)
	assert.Equal(t, AssetValidationValidated, uploaded.ValidationState)

	// Upload token cannot be used for download.
	_, _, err = svc.OpenSignedDownload(ctx, intent.Asset.PublicID, intent.UploadToken)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrUnauthorized))

	// 3. CompleteUpload with wrong SHA256 fails; with matching SHA256 updates dimensions.
	_, err = svc.CompleteUpload(ctx, CompleteUploadInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		AssetPublicID:  intent.Asset.PublicID,
		SHA256:         strings.Repeat("0", 64),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrConflict))

	completed, err := svc.CompleteUpload(ctx, CompleteUploadInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		AssetPublicID:  intent.Asset.PublicID,
		SHA256:         wantSHA,
		Width:          1024,
		Height:         768,
	})
	require.NoError(t, err)
	assert.Equal(t, 1024, completed.Width)
	assert.Equal(t, 768, completed.Height)
	assert.Equal(t, DeliveryStateReady, completed.DeliveryState)

	// GetAsset and ListAssets return the asset; other tenant cannot see it.
	fetched, err := svc.GetAsset(ctx, orgID, projID, intent.Asset.PublicID)
	require.NoError(t, err)
	assert.Equal(t, completed.PublicID, fetched.PublicID)
	assert.Equal(t, 1024, fetched.Width)

	_, err = svc.GetAsset(ctx, orgID+1, projID, intent.Asset.PublicID)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNotFound))

	page, err := svc.ListAssets(ctx, ListAssetsInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		Kind:           AssetKindInput,
		Page:           PageRequest{Page: 1, Size: 10},
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), page.Total)
	require.Len(t, page.Items, 1)
	assert.Equal(t, completed.PublicID, page.Items[0].PublicID)

	// 4. CreateDownloadURL: user vs supplier have distinct TTLs (5m vs 15m).
	userDL, err := svc.CreateDownloadURL(ctx, CreateDownloadURLInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		AssetPublicID:  intent.Asset.PublicID,
		Audience:       AssetDownloadAudienceUser,
	})
	require.NoError(t, err)
	assert.Equal(t, AssetDownloadAudienceUser, userDL.Audience)
	assert.Equal(t, now.Unix()+int64(DefaultAssetUserDownloadTokenTTL.Seconds()), userDL.ExpiresAt)

	supplierDL, err := svc.CreateDownloadURL(ctx, CreateDownloadURLInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		AssetPublicID:  intent.Asset.PublicID,
		Audience:       AssetDownloadAudienceSupplier,
	})
	require.NoError(t, err)
	assert.Equal(t, AssetDownloadAudienceSupplier, supplierDL.Audience)
	assert.Equal(t, now.Unix()+int64(DefaultAssetSupplierDownloadTokenTTL.Seconds()), supplierDL.ExpiresAt)
	assert.Greater(t, supplierDL.ExpiresAt, userDL.ExpiresAt)

	// Invalid audience rejected.
	_, err = svc.CreateDownloadURL(ctx, CreateDownloadURLInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		AssetPublicID:  intent.Asset.PublicID,
		Audience:       "public",
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidInput))

	// OpenSignedDownload streams exact bytes for both user and supplier tokens.
	rc, assetRow, err := svc.OpenSignedDownload(ctx, intent.Asset.PublicID, userDL.Token)
	require.NoError(t, err)
	gotBytes, err := io.ReadAll(rc)
	require.NoError(t, rc.Close())
	require.NoError(t, err)
	assert.Equal(t, payload, gotBytes)
	assert.Equal(t, completed.ID, assetRow.ID)

	// Advance clock by 6 minutes: user token (5m) is expired, supplier token (15m) still works.
	*now = now.Add(6 * time.Minute)
	_, _, err = svc.OpenSignedDownload(ctx, intent.Asset.PublicID, userDL.Token)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrUnauthorized))

	rc2, _, err := svc.OpenSignedDownload(ctx, intent.Asset.PublicID, supplierDL.Token)
	require.NoError(t, err)
	gotBytes2, err := io.ReadAll(rc2)
	require.NoError(t, rc2.Close())
	require.NoError(t, err)
	assert.Equal(t, payload, gotBytes2)

	// 5. Link asset to a non-terminal operation -> DeleteAsset MUST fail with ErrConflict.
	opPubID, err := NewPublicID(opPublicIDPrefix)
	require.NoError(t, err)
	op := Operation{
		PublicID:       opPubID,
		RootRequestID:  "req_root_1",
		RequestID:      "req_1",
		OrganizationID: orgID,
		ProjectID:      projID,
		OperationType:  OperationImageGenerate,
		Scenario:       DefaultScenario,
		RequestedModel: "acme-image-v1",
		PayloadHash:    SHA256Hex("img-req"),
		ExecutionState: ExecStateRunning,
		DeliveryState:  DeliveryStatePending,
		FundingState:   FundingStateReserved,
		CreatedAt:      now.Unix(),
		UpdatedAt:      now.Unix(),
	}
	require.NoError(t, svc.db.Create(&op).Error)

	require.NoError(t, svc.AttachOperationAssetTx(svc.db, op.ID, completed.ID, OperationAssetRoleInput, 0, 0))
	// Duplicate attach must fail with ErrConflict.
	err = svc.AttachOperationAssetTx(svc.db, op.ID, completed.ID, OperationAssetRoleInput, 0, 0)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrConflict))

	opAssets, err := svc.ListOperationAssets(ctx, op.ID)
	require.NoError(t, err)
	require.Len(t, opAssets, 1)
	assert.Equal(t, completed.PublicID, opAssets[0].AssetPublicID)
	assert.Equal(t, OperationAssetRoleInput, opAssets[0].Role)

	// Active operation blocks deletion.
	err = svc.DeleteAsset(ctx, orgID, projID, completed.PublicID)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrConflict))

	// 6. Once operation reaches terminal state, DeleteAsset succeeds.
	require.NoError(t, svc.db.Model(&Operation{}).Where("id = ?", op.ID).Update("execution_state", ExecStateSucceeded).Error)
	require.NoError(t, svc.DeleteAsset(ctx, orgID, projID, completed.PublicID))

	// Subsequent GetAsset, DeleteAsset, and OpenSignedDownload return ErrNotFound.
	_, err = svc.GetAsset(ctx, orgID, projID, completed.PublicID)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNotFound))

	err = svc.DeleteAsset(ctx, orgID, projID, completed.PublicID)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNotFound))

	_, _, err = svc.OpenSignedDownload(ctx, completed.PublicID, supplierDL.Token)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNotFound))
}

func TestLocalPrivateAssetStorageSecurityAndBounds(t *testing.T) {
	ctx := context.Background()
	storage, err := NewLocalPrivateAssetStorage(t.TempDir())
	require.NoError(t, err)

	badKeys := []string{
		"",
		"/etc/passwd",
		"../escape",
		"org_1/../../escape",
		"org_1\\proj_1\\file",
		"org_1/file\x00name",
		".",
		"..",
	}
	for _, key := range badKeys {
		_, _, err := storage.Put(ctx, key, strings.NewReader("data"), 1024)
		assert.ErrorIs(t, err, ErrInvalidInput, "Put must reject traversal/invalid key %q", key)
		_, err = storage.Open(ctx, key)
		assert.ErrorIs(t, err, ErrInvalidInput, "Open must reject traversal/invalid key %q", key)
		err = storage.Delete(ctx, key)
		assert.ErrorIs(t, err, ErrInvalidInput, "Delete must reject traversal/invalid key %q", key)
	}

	// Bounded streaming copy rejects oversize payloads.
	_, _, err = storage.Put(ctx, "org_1/proj_1/too-large", bytes.NewReader(bytes.Repeat([]byte("a"), 17)), 16)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidInput)

	// Exact maxBytes succeeds.
	size, digest, err := storage.Put(ctx, "org_1/proj_1/exact", bytes.NewReader(bytes.Repeat([]byte("a"), 16)), 16)
	require.NoError(t, err)
	assert.Equal(t, int64(16), size)
	assert.Len(t, digest, 64)
}

func TestTransferExternalURLGuards(t *testing.T) {
	ctx := context.Background()
	storage, err := NewLocalPrivateAssetStorage(t.TempDir())
	require.NoError(t, err)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("fake-image"))
	}))
	defer srv.Close()

	// Disabled by default.
	t.Setenv("MAAS_ALLOW_EXTERNAL_ASSET_FETCH", "")
	_, err = TransferExternalURL(ctx, storage, "org_1/proj_1/ext", srv.URL, 1024)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrForbidden)

	// Even when enabled, loopback / private IPs MUST be blocked.
	t.Setenv("MAAS_ALLOW_EXTERNAL_ASSET_FETCH", "true")
	_, err = TransferExternalURL(ctx, storage, "org_1/proj_1/ext", srv.URL, 1024)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrForbidden)

	// Non-http/https schemes are rejected.
	_, err = TransferExternalURL(ctx, storage, "org_1/proj_1/ext", "file:///etc/passwd", 1024)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidInput)
}

func TestAssetServiceXSSMimeAllowlistRejection(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupAssetServiceTest(t)

	const (
		orgID  int64 = 110
		projID int64 = 210
		userID int   = 310
	)

	disallowed := []string{
		"text/html",
		"text/html; charset=utf-8",
		"image/svg+xml",
		"application/javascript",
		"text/javascript",
		"application/xhtml+xml",
	}

	// CreateUploadIntent must reject all disallowed MIME types.
	for _, mt := range disallowed {
		_, err := svc.CreateUploadIntent(ctx, CreateUploadIntentInput{
			OrganizationID: orgID,
			ProjectID:      projID,
			OwnerUserID:    userID,
			MimeType:       mt,
		})
		require.Error(t, err, "CreateUploadIntent must reject %q", mt)
		assert.ErrorIs(t, err, ErrInvalidInput, "CreateUploadIntent must return ErrInvalidInput for %q", mt)
	}

	// Create a valid intent to test PutSignedUpload and CompleteUpload MIME rejection.
	intent, err := svc.CreateUploadIntent(ctx, CreateUploadIntentInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		OwnerUserID:    userID,
		MimeType:       "image/png",
	})
	require.NoError(t, err)

	for _, mt := range disallowed {
		_, err := svc.PutSignedUpload(ctx, intent.Asset.PublicID, intent.UploadToken, strings.NewReader("payload"), mt)
		require.Error(t, err, "PutSignedUpload must reject %q", mt)
		assert.ErrorIs(t, err, ErrInvalidInput, "PutSignedUpload must return ErrInvalidInput for %q", mt)
	}

	// Valid upload still succeeds after rejected attempts.
	_, err = svc.PutSignedUpload(ctx, intent.Asset.PublicID, intent.UploadToken, strings.NewReader("valid-png-bytes"), "image/png")
	require.NoError(t, err)

	for _, mt := range disallowed {
		_, err := svc.CompleteUpload(ctx, CompleteUploadInput{
			OrganizationID: orgID,
			ProjectID:      projID,
			AssetPublicID:  intent.Asset.PublicID,
			MimeType:       mt,
		})
		require.Error(t, err, "CompleteUpload must reject %q", mt)
		assert.ErrorIs(t, err, ErrInvalidInput, "CompleteUpload must return ErrInvalidInput for %q", mt)
	}

	// Valid MIME update in CompleteUpload succeeds.
	completed, err := svc.CompleteUpload(ctx, CompleteUploadInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		AssetPublicID:  intent.Asset.PublicID,
		MimeType:       "image/webp",
	})
	require.NoError(t, err)
	assert.Equal(t, "image/webp", completed.MimeType)
}

type gatedReader struct {
	data    []byte
	offset  int
	started chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (g *gatedReader) Read(p []byte) (int, error) {
	g.once.Do(func() {
		close(g.started)
		<-g.release
	})
	if g.offset >= len(g.data) {
		return 0, io.EOF
	}
	n := copy(p, g.data[g.offset:])
	g.offset += n
	return n, nil
}

func TestAssetServiceConcurrentUploadPreservesCommittedFile(t *testing.T) {
	ctx := context.Background()
	svc, storage, _ := setupAssetServiceTest(t)

	const (
		orgID  int64 = 120
		projID int64 = 220
		userID int   = 320
	)

	intent, err := svc.CreateUploadIntent(ctx, CreateUploadIntentInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		OwnerUserID:    userID,
		MimeType:       "image/png",
	})
	require.NoError(t, err)

	payloadA := []byte("committed-payload-alpha-1234567890")
	payloadB := []byte("racing-payload-beta-0987654321")

	// Simulate a slow/racing second PUT that passes the initial non-locked pending check
	// and starts streaming into its staging file before the first PUT commits.
	started := make(chan struct{})
	release := make(chan struct{})
	slowBody := &gatedReader{
		data:    payloadB,
		started: started,
		release: release,
	}

	var wg sync.WaitGroup
	var errB error
	wg.Go(func() {
		_, errB = svc.PutSignedUpload(ctx, intent.Asset.PublicID, intent.UploadToken, slowBody, "image/png")
	})

	// Wait until upload B has passed the initial pending check and begun streaming.
	<-started

	// Commit upload A completely while upload B is paused mid-stream.
	uploadedA, err := svc.PutSignedUpload(ctx, intent.Asset.PublicID, intent.UploadToken, bytes.NewReader(payloadA), "image/png")
	require.NoError(t, err)
	assert.Equal(t, DeliveryStateReady, uploadedA.DeliveryState)

	// Now let upload B finish streaming its staging file and hit the locked state check.
	close(release)
	wg.Wait()

	require.Error(t, errB)
	assert.ErrorIs(t, errB, ErrConflict)

	// A direct retried PUT after ready must also fail with ErrConflict without touching the file.
	_, errRetry := svc.PutSignedUpload(ctx, intent.Asset.PublicID, intent.UploadToken, bytes.NewReader(payloadB), "image/png")
	require.Error(t, errRetry)
	assert.ErrorIs(t, errRetry, ErrConflict)

	// The committed file must still exist with payloadA intact.
	dl, err := svc.CreateDownloadURL(ctx, CreateDownloadURLInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		AssetPublicID:  intent.Asset.PublicID,
		Audience:       AssetDownloadAudienceUser,
	})
	require.NoError(t, err)
	rc, _, err := svc.OpenSignedDownload(ctx, intent.Asset.PublicID, dl.Token)
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, rc.Close())
	require.NoError(t, err)
	assert.Equal(t, payloadA, got)

	// No temporary staging files should be left behind.
	assetDir := filepath.Join(storage.baseDir, "org_120", "proj_220")
	entries, err := os.ReadDir(assetDir)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.NotContains(t, entry.Name(), ".tmp.", "staging file should be cleaned up: %s", entry.Name())
	}
}

func TestAssetServiceProjectKeyIsolation(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupAssetServiceTest(t)

	const (
		orgID  int64 = 130
		projID int64 = 230
		key1ID int64 = 1001
		key2ID int64 = 1002
	)

	createReadyAsset := func(keyID int64, body string) *AssetView {
		intent, err := svc.CreateUploadIntent(ctx, CreateUploadIntentInput{
			OrganizationID: orgID,
			ProjectID:      projID,
			ProjectKeyID:   keyID,
			MimeType:       "image/png",
		})
		require.NoError(t, err)
		uploaded, err := svc.PutSignedUpload(ctx, intent.Asset.PublicID, intent.UploadToken, strings.NewReader(body), "image/png")
		require.NoError(t, err)
		return uploaded
	}

	asset1 := createReadyAsset(key1ID, "key1-bytes")
	asset2 := createReadyAsset(key2ID, "key2-bytes")

	// ListAssets scoped to key1 returns only asset1; scoped to key2 returns only asset2.
	page1, err := svc.ListAssets(ctx, ListAssetsInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		ProjectKeyID:   key1ID,
		Page:           PageRequest{Page: 1, Size: 10},
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), page1.Total)
	require.Len(t, page1.Items, 1)
	assert.Equal(t, asset1.PublicID, page1.Items[0].PublicID)

	// Unscoped (session) ListAssets sees both.
	pageAll, err := svc.ListAssets(ctx, ListAssetsInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		Page:           PageRequest{Page: 1, Size: 10},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), pageAll.Total)

	// Cross-key GetAsset, CompleteUpload, CreateDownloadURL, DeleteAsset all return ErrNotFound.
	_, err = svc.GetAsset(ctx, orgID, projID, asset1.PublicID, key2ID)
	assert.ErrorIs(t, err, ErrNotFound)

	_, err = svc.CompleteUpload(ctx, CompleteUploadInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		ProjectKeyID:   key2ID,
		AssetPublicID:  asset1.PublicID,
		Width:          64,
	})
	assert.ErrorIs(t, err, ErrNotFound)

	_, err = svc.CreateDownloadURL(ctx, CreateDownloadURLInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		ProjectKeyID:   key2ID,
		AssetPublicID:  asset1.PublicID,
		Audience:       AssetDownloadAudienceUser,
	})
	assert.ErrorIs(t, err, ErrNotFound)

	err = svc.DeleteAsset(ctx, orgID, projID, asset1.PublicID, key2ID)
	assert.ErrorIs(t, err, ErrNotFound)

	// Owning key can Get, Complete, CreateDownloadURL, and Delete its own asset.
	fetched, err := svc.GetAsset(ctx, orgID, projID, asset1.PublicID, key1ID)
	require.NoError(t, err)
	assert.Equal(t, asset1.PublicID, fetched.PublicID)

	_, err = svc.CompleteUpload(ctx, CompleteUploadInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		ProjectKeyID:   key1ID,
		AssetPublicID:  asset1.PublicID,
		Width:          128,
	})
	require.NoError(t, err)

	_, err = svc.CreateDownloadURL(ctx, CreateDownloadURLInput{
		OrganizationID: orgID,
		ProjectID:      projID,
		ProjectKeyID:   key1ID,
		AssetPublicID:  asset1.PublicID,
		Audience:       AssetDownloadAudienceUser,
	})
	require.NoError(t, err)

	require.NoError(t, svc.DeleteAsset(ctx, orgID, projID, asset1.PublicID, key1ID))
	// asset2 remains untouched.
	_, err = svc.GetAsset(ctx, orgID, projID, asset2.PublicID, key2ID)
	require.NoError(t, err)
}

func TestAssetStorageSecurityHardening(t *testing.T) {
	// Signing secret is domain-separated with SHA-256("maas:asset-token:v1:" + raw).
	raw := []byte("shared-session-secret")
	derived := resolveAssetSigningSecret(raw)
	want := sha256.Sum256(append([]byte("maas:asset-token:v1:"), raw...))
	assert.Equal(t, want[:], derived)
	assert.NotEqual(t, raw, derived)

	// Expanded SSRF IP blocklist.
	blockedIPs := []string{
		"0.0.0.1",
		"100.64.0.1",
		"198.18.0.1",
		"198.19.255.254",
		"240.0.0.1",
		"255.255.255.255",
		"64:ff9b::1.2.3.4",
		"127.0.0.1",
		"10.0.0.1",
		"169.254.169.254",
	}
	for _, s := range blockedIPs {
		assert.True(t, isBlockedExternalIP(net.ParseIP(s)), "expected %s to be blocked", s)
	}
	assert.False(t, isBlockedExternalIP(net.ParseIP("8.8.8.8")))
}
