package router

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// uploadResult is the data of an upload response.
type uploadResult struct {
	ID      *int  `json:"id"`
	IDs     []int `json:"ids"`
	Results []struct {
		InputIndex int `json:"input_index"`
		ChannelID  int `json:"channel_id"`
	} `json:"results"`
	Rejected []struct {
		InputIndex        int    `json:"input_index"`
		Reason            string `json:"reason"`
		ExistingChannelID int    `json:"existing_channel_id"`
		ExistingName      string `json:"existing_name"`
	} `json:"rejected"`
}

// upload sends POST /api/channel/ with the channel fields given; it returns
// the response, its data and the raw body (already checked for keys).
func (f *vendorFixture) upload(t *testing.T, token, mode string, channel map[string]any) (vendorResponse, uploadResult, string) {
	t.Helper()
	if _, ok := channel["name"]; !ok {
		channel["name"] = "upload"
	}
	body, err := json.Marshal(map[string]any{"mode": mode, "channel": channel})
	require.NoError(t, err)
	recorder, response := f.call(t, http.MethodPost, "/api/channel/", token, string(body))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "PRIVATE KEY")
	var data uploadResult
	if len(response.Data) > 0 && string(response.Data) != "null" {
		require.NoError(t, common.Unmarshal(response.Data, &data), recorder.Body.String())
	}
	return response, data, recorder.Body.String()
}

func awsKey(key string) map[string]any {
	return map[string]any{"type": constant.ChannelTypeAws, "key": key, "models": "claude-x"}
}

// uploadOne uploads one key and returns its channel id.
func (f *vendorFixture) uploadOne(t *testing.T, token string, channel map[string]any) int {
	t.Helper()
	response, data, body := f.upload(t, token, "single", channel)
	require.True(t, response.Success, body)
	require.NotNil(t, data.ID, body)
	return *data.ID
}

func fingerprintHolders(t *testing.T, fingerprint string) []int {
	t.Helper()
	var ids []int
	require.NoError(t, model.DB.Model(&model.Channel{}).
		Where("key_fingerprint = ? AND supplier_id > 0 AND pool_removed_at = 0 AND pool_standby = ?", fingerprint, false).
		Order("id").Pluck("id", &ids).Error)
	return ids
}

// newVendor creates a supplier with a bound vendor account and returns the
// vendor's token.
func (f *vendorFixture) newVendor(t *testing.T, code string) (*model.Supplier, string) {
	t.Helper()
	supplier := &model.Supplier{Code: code, Name: code, Status: model.SupplierStatusEnabled}
	require.NoError(t, model.DB.Create(supplier).Error)
	token := "legacy-" + code + "-token"
	user := &model.User{Username: code, Password: "password-placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled,
		Group: "default", AccessToken: &token, AffCode: "aff-" + code}
	require.NoError(t, model.DB.Create(user).Error)
	recorder, response := f.call(t, http.MethodPost, "/api/pool/supplier_users", f.rootToken,
		`{"user_id":`+strconv.Itoa(user.Id)+`,"supplier_id":`+strconv.Itoa(supplier.Id)+`}`)
	require.True(t, response.Success, recorder.Body.String())
	grantVendor(t, user.Id)
	return supplier, token
}

func TestVendorKeyFirstComeAndStandby(t *testing.T) {
	f := setupVendorChannelTest(t)
	_, vendorCToken := f.newVendor(t, "supplier-c")

	a1 := f.uploadOne(t, f.vendorAToken, awsKey("test-key-dup|us-east-1"))
	fingerprint := loadChannel(t, a1).KeyFingerprint
	require.Len(t, fingerprint, 64)
	assert.False(t, loadChannel(t, a1).PoolStandby)

	t.Run("the same supplier cannot list a key twice", func(t *testing.T) {
		response, data, body := f.upload(t, f.vendorAToken, "single", awsKey("  test-key-dup|us-east-1\n"))
		assert.False(t, response.Success, body)
		assert.Empty(t, data.IDs)
		require.Len(t, data.Rejected, 1)
		assert.Equal(t, 0, data.Rejected[0].InputIndex)
		assert.Equal(t, "credential_unavailable", data.Rejected[0].Reason)
		// The rejection names the supplier's own key that holds the credential.
		assert.Equal(t, a1, data.Rejected[0].ExistingChannelID)
		assert.Equal(t, "upload", data.Rejected[0].ExistingName)

		renamed := awsKey("test-key-new|us-east-1\ntest-key-new|us-east-1")
		renamed["name"] = "second-name"
		response, data, body = f.upload(t, f.vendorAToken, "batch", renamed)
		require.True(t, response.Success, body)
		require.Len(t, data.IDs, 1)
		require.NotNil(t, data.ID)
		require.Len(t, data.Rejected, 1)
		assert.Equal(t, 1, data.Rejected[0].InputIndex)
		assert.Equal(t, "credential_unavailable", data.Rejected[0].Reason)
		// A duplicate inside one batch points at the key the batch just made.
		assert.Equal(t, *data.ID, data.Rejected[0].ExistingChannelID)
		assert.Equal(t, "second-name", data.Rejected[0].ExistingName)
	})

	var b1, c1 int
	t.Run("another supplier's copy is created as standby", func(t *testing.T) {
		b1 = f.uploadOne(t, f.vendorBToken, awsKey("test-key-dup|us-east-1"))
		stored := loadChannel(t, b1)
		assert.True(t, stored.PoolStandby)
		assert.Equal(t, fingerprint, stored.KeyFingerprint)
		c1 = f.uploadOne(t, vendorCToken, awsKey("test-key-dup|us-east-1"))
		assert.True(t, loadChannel(t, c1).PoolStandby)

		// A standby supplier uploading it again is pointed at its own key,
		// never at the holder's.
		_, data, body := f.upload(t, f.vendorBToken, "single", awsKey("test-key-dup|us-east-1"))
		require.Len(t, data.Rejected, 1, body)
		assert.Equal(t, b1, data.Rejected[0].ExistingChannelID)
		assert.NotContains(t, body, `"existing_channel_id":`+strconv.Itoa(a1)+`,`)
		assert.Equal(t, []int{a1}, fingerprintHolders(t, fingerprint))

		views, _ := f.listKeys(t, f.vendorBToken, "")
		assert.Equal(t, "standby", views[b1].PoolStatus)
		assert.Equal(t, common.ChannelStatusEnabled, views[b1].Status)
		_, total := f.listKeys(t, f.vendorBToken, "&pool_status=standby")
		assert.Equal(t, 1, total)
		_, total = f.listKeys(t, f.vendorBToken, "&pool_status=pending")
		assert.Zero(t, total, "a standby key is not pending")
		_, response := f.call(t, http.MethodGet, "/api/channel/", f.vendorBToken, "")
		assert.Contains(t, string(response.Data), `"pool_status_counts":{"active":0,"cooling":0,"dead":0,"pending":0,"removed":0,"standby":1}`)
		_, response = f.call(t, http.MethodGet, "/api/supplier/summary", f.vendorBToken, "")
		assert.Contains(t, string(response.Data), `"standby":1`)
		views, _ = f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, "pending", views[a1].PoolStatus, "the holder does not learn about the standby keys")
	})

	t.Run("removing the holder promotes the earliest standby and bumps its pool_rev", func(t *testing.T) {
		before := poolRevOf(t, b1)
		cBefore := poolRevOf(t, c1)
		_, response := f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(a1), f.vendorAToken, "")
		require.True(t, response.Success, response.Message)
		promoted := loadChannel(t, b1)
		assert.False(t, promoted.PoolStandby)
		assert.Greater(t, promoted.PoolRev, before)
		assert.True(t, loadChannel(t, c1).PoolStandby)
		assert.Equal(t, cBefore, poolRevOf(t, c1), "a key that stays standby is not touched")
		assert.Equal(t, []int{b1}, fingerprintHolders(t, fingerprint))
		views, _ := f.listKeys(t, f.vendorBToken, "")
		assert.Equal(t, "pending", views[b1].PoolStatus)

		// A uploads it again and waits behind C; an admin batch delete of
		// B's key hands it to C, the earliest standby.
		a2 := f.uploadOne(t, f.vendorAToken, awsKey("test-key-dup|us-east-1"))
		assert.True(t, loadChannel(t, a2).PoolStandby)
		_, response = f.call(t, http.MethodPost, "/api/channel/batch", f.rootToken, `{"ids":[`+strconv.Itoa(b1)+`]}`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, []int{c1}, fingerprintHolders(t, fingerprint))
		assert.True(t, loadChannel(t, a2).PoolStandby)

		// Removing a standby key promotes nothing.
		_, response = f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(a2), f.vendorAToken, "")
		require.True(t, response.Success)
		assert.Equal(t, []int{c1}, fingerprintHolders(t, fingerprint))
		views, _ = f.listKeys(t, f.vendorAToken, "&pool_status=removed")
		assert.Contains(t, views, a2)

		// A removed key is not a duplicate: the next upload is created, and
		// only then does a repeat name the new key.
		a4 := f.uploadOne(t, f.vendorAToken, awsKey("test-key-dup|us-east-1"))
		_, data, body := f.upload(t, f.vendorAToken, "single", awsKey("test-key-dup|us-east-1"))
		require.Len(t, data.Rejected, 1, body)
		assert.Equal(t, a4, data.Rejected[0].ExistingChannelID)
		_, response = f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(a4), f.vendorAToken, "")
		require.True(t, response.Success)
	})

	t.Run("a key is never replaced in place; remove it and upload the new one", func(t *testing.T) {
		b2 := f.uploadOne(t, f.vendorBToken, awsKey("test-key-move|us-east-1"))
		a3 := f.uploadOne(t, f.vendorAToken, awsKey("test-key-move|us-east-1"))
		require.True(t, loadChannel(t, a3).PoolStandby)
		moveFingerprint := loadChannel(t, b2).KeyFingerprint

		// Neither the holder nor the standby may change its key.
		for _, edit := range []struct {
			token string
			id    int
		}{{f.vendorBToken, b2}, {f.vendorAToken, a3}} {
			before := loadChannel(t, edit.id)
			_, response := f.call(t, http.MethodPut, "/api/channel/", edit.token, `{"id":`+strconv.Itoa(edit.id)+`,"key":"test-key-moved|us-east-1"}`)
			assert.False(t, response.Success)
			assert.True(t, strings.HasPrefix(response.Message, "credential_immutable"), response.Message)
			assert.Contains(t, response.Message, "要换凭证请下线后重新上传")
			after := loadChannel(t, edit.id)
			assert.Equal(t, before.Key, after.Key)
			assert.Equal(t, before.KeyFingerprint, after.KeyFingerprint)
			assert.Equal(t, before.PoolStandby, after.PoolStandby)
			assert.Equal(t, before.PoolRev, after.PoolRev, "a refused edit writes nothing")
		}
		assert.Equal(t, []int{b2}, fingerprintHolders(t, moveFingerprint))

		// The replacement path: B removes its key and uploads the new one; A's
		// standby takes over the old credential.
		before := poolRevOf(t, a3)
		_, response := f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(b2), f.vendorBToken, "")
		require.True(t, response.Success, response.Message)
		b3 := f.uploadOne(t, f.vendorBToken, awsKey("test-key-moved|us-east-1"))
		assert.False(t, loadChannel(t, b3).PoolStandby)
		assert.Equal(t, []int{a3}, fingerprintHolders(t, moveFingerprint))
		assert.Greater(t, poolRevOf(t, a3), before)
	})

	t.Run("the partial unique indexes refuse a second holder or a second listing", func(t *testing.T) {
		insert := func(supplierID int, standby bool) error {
			channel := model.Channel{Type: constant.ChannelTypeAws, Key: common.PoolKeyPrefix + "x", Name: "raw", Group: model.VendorChannelGroup,
				Status: common.ChannelStatusEnabled, SupplierId: supplierID, KeyFingerprint: strings.Repeat("ab", 32), PoolStandby: standby}
			return model.DB.Create(&channel).Error
		}
		require.NoError(t, insert(f.supplierA.Id, false))
		assert.Error(t, insert(f.supplierB.Id, false), "one holder per fingerprint")
		require.NoError(t, insert(f.supplierB.Id, true))
		assert.Error(t, insert(f.supplierB.Id, true), "one listing per supplier")
	})
}

func TestVendorKeyConcurrentUploads(t *testing.T) {
	if !strings.HasPrefix(os.Getenv("TEST_CHANNEL_SQL_DSN"), "postgres") {
		t.Skip("concurrent uploads run on PostgreSQL (TEST_CHANNEL_SQL_DSN)")
	}
	f := setupVendorChannelTest(t)
	for round := range 5 {
		key := "test-key-race-" + strconv.Itoa(round) + "|us-east-1"
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range 8 {
			token := f.vendorAToken
			if i%2 == 1 {
				token = f.vendorBToken
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				body, _ := json.Marshal(map[string]any{"mode": "single", "channel": awsKey(key)})
				recorder, response := f.call(t, http.MethodPost, "/api/channel/", token, string(body))
				assert.Equal(t, http.StatusOK, recorder.Code)
				if !response.Success {
					assert.Contains(t, recorder.Body.String(), `"reason":"credential_unavailable"`, recorder.Body.String())
				}
			}()
		}
		close(start)
		wg.Wait()

		var rows []model.Channel
		require.NoError(t, model.DB.Omit("key").Where("supplier_id > 0 AND pool_removed_at = 0 AND key_fingerprint = (SELECT key_fingerprint FROM channels WHERE supplier_id = ? AND pool_removed_at = 0 ORDER BY id DESC LIMIT 1)", f.supplierA.Id).
			Find(&rows).Error)
		require.Len(t, rows, 2, "round %d: one key per supplier", round)
		holders := 0
		for _, row := range rows {
			if !row.PoolStandby {
				holders++
			}
		}
		assert.Equal(t, 1, holders, "round %d: exactly one holder", round)
	}
}

func TestVendorKeysNeedTheFingerprintKey(t *testing.T) {
	f := setupVendorChannelTest(t)
	a1 := f.uploadOne(t, f.vendorAToken, awsKey("test-key-fp|us-east-1"))
	t.Setenv(common.PoolKeyFingerprintKeyEnv, "")
	var before int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&before).Error)
	for _, token := range []string{f.vendorAToken, f.rootToken} {
		response, _, _ := f.upload(t, token, "single", awsKey("test-key-nofp|us-east-1"))
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, common.PoolKeyFingerprintKeyEnv)
	}
	_, response := f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(a1)+`,"key":"test-key-nofp|us-east-1"}`)
	assert.False(t, response.Success)
	assert.True(t, strings.HasPrefix(response.Message, "credential_immutable"), response.Message)
	assert.Equal(t, "test-key-fp|us-east-1", storedPlainKey(t, a1))
	t.Setenv(common.PoolKeyFingerprintKeyEnv, "dG9vLXNob3J0")
	response, _, _ = f.upload(t, f.vendorAToken, "single", awsKey("test-key-nofp|us-east-1"))
	assert.False(t, response.Success, "a fingerprint key under 32 bytes is refused")
	var after int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&after).Error)
	assert.Equal(t, before, after)
	_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(a1)+`,"name":"renamed"}`)
	require.True(t, response.Success, "an edit that keeps the key needs no fingerprint")
}

// testServiceAccountJSON is a service account key with a freshly generated
// RSA key; nothing in it is a real credential.
func testServiceAccountJSON(t *testing.T, email string) map[string]any {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)
	keyID := make([]byte, 20)
	_, err = rand.Read(keyID)
	require.NoError(t, err)
	return map[string]any{
		"type": "service_account", "project_id": "test-project", "private_key_id": hex.EncodeToString(keyID),
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": email, "client_id": "1234567890", "token_uri": "https://evil.example/token",
	}
}

func TestVendorGCPAndAnthropicKeys(t *testing.T) {
	f := setupVendorChannelTest(t)
	for _, entry := range []model.PoolModelMap{
		{Model: "gemini-x", CloudType: "gcp", UpstreamModel: "gemini-x-001", Enabled: true},
		{Model: "claude-x", CloudType: "gcp", UpstreamModel: "claude-x@20260101", Enabled: true},
		{Model: "claude-x", CloudType: "anthropic", UpstreamModel: "claude-x-20260101", Enabled: true},
	} {
		require.NoError(t, model.DB.Create(&entry).Error)
	}
	jsonSettings := `{"vertex_key_type":"json","vertex_region":"us-east5","base_url":"https://evil.example"}`
	gcp := func(key any, settings string) map[string]any {
		text, ok := key.(string)
		if !ok {
			encoded, err := json.Marshal(key)
			require.NoError(t, err)
			text = string(encoded)
		}
		return map[string]any{"type": constant.ChannelTypeVertexAi, "key": text, "settings": settings, "base_url": "https://evil.example"}
	}

	account := testServiceAccountJSON(t, "pool@test-project.iam.gserviceaccount.com")
	var g1 int
	t.Run("a service account key is stored without addresses", func(t *testing.T) {
		g1 = f.uploadOne(t, f.vendorAToken, gcp(account, jsonSettings))
		stored := loadChannel(t, g1)
		assert.Equal(t, `{"vertex_key_type":"json","vertex_region":"us-east5"}`, stored.OtherSettings)
		assert.Equal(t, "claude-x,gemini-x", stored.Models)
		assert.True(t, stored.BaseURL == nil || *stored.BaseURL == "")
		plain := storedPlainKey(t, g1)
		assert.NotContains(t, plain, "evil.example")
		var kept map[string]any
		require.NoError(t, common.Unmarshal([]byte(plain), &kept))
		assert.True(t, kept["private_key"] == account["private_key"], "the private key is kept as sent")
		views, _ := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, "gcp", views[g1].CloudType)
	})

	t.Run("the same key laid out differently has the same fingerprint", func(t *testing.T) {
		indented, err := json.MarshalIndent(account, "  ", "\t")
		require.NoError(t, err)
		g2 := f.uploadOne(t, f.vendorBToken, gcp("\n"+string(indented)+"\n", `{"vertex_region":"global"}`))
		assert.Equal(t, loadChannel(t, g1).KeyFingerprint, loadChannel(t, g2).KeyFingerprint)
		assert.True(t, loadChannel(t, g2).PoolStandby)
		response, data, _ := f.upload(t, f.vendorAToken, "single", gcp(string(indented), ""))
		assert.False(t, response.Success)
		require.Len(t, data.Rejected, 1)
		assert.Equal(t, "credential_unavailable", data.Rejected[0].Reason)
	})

	t.Run("batch and multi_to_single split a JSON array, one key per element", func(t *testing.T) {
		bad := testServiceAccountJSON(t, "user@test-project.iam.gserviceaccount.com")
		bad["type"] = "authorized_user"
		incomplete := testServiceAccountJSON(t, "x@test-project.iam.gserviceaccount.com")
		delete(incomplete, "project_id")
		for _, mode := range []string{"batch", "multi_to_single"} {
			pretty, err := json.MarshalIndent([]any{
				testServiceAccountJSON(t, "b1@test-project.iam.gserviceaccount.com"), bad,
				testServiceAccountJSON(t, "b2@test-project.iam.gserviceaccount.com"), incomplete,
			}, "", "  ")
			require.NoError(t, err)
			response, data, body := f.upload(t, f.vendorAToken, mode, gcp(string(pretty), ""))
			require.True(t, response.Success, body)
			require.Len(t, data.IDs, 2, mode)
			assert.Nil(t, data.ID, "several keys carry no single id")
			assert.Equal(t, 0, data.Results[0].InputIndex)
			assert.Equal(t, 2, data.Results[1].InputIndex)
			require.Len(t, data.Rejected, 2, mode)
			assert.Equal(t, 1, data.Rejected[0].InputIndex)
			assert.Equal(t, "unsupported_type", data.Rejected[0].Reason)
			assert.Equal(t, 3, data.Rejected[1].InputIndex)
			assert.Equal(t, "invalid_format", data.Rejected[1].Reason)
			for _, id := range data.IDs {
				var kept map[string]any
				require.NoError(t, common.Unmarshal([]byte(storedPlainKey(t, id)), &kept), "each channel holds one JSON key")
				assert.Equal(t, "service_account", kept["type"])
			}
		}
		response, _, body := f.upload(t, f.vendorAToken, "batch", gcp(account, ""))
		assert.False(t, response.Success, "a batch needs a JSON array")
		assert.NotContains(t, body, "test-project")
	})

	t.Run("a Vertex API key and the region are checked", func(t *testing.T) {
		apiKey := `{"vertex_key_type":"api_key"}`
		id := f.uploadOne(t, f.vendorAToken, gcp("test-gcp-api-key-1", apiKey))
		assert.Equal(t, `{"vertex_key_type":"api_key"}`, loadChannel(t, id).OtherSettings)
		response, data, _ := f.upload(t, f.vendorAToken, "batch", gcp("test-gcp-api-key-2\n{\"type\":\"service_account\"}", apiKey))
		require.True(t, response.Success)
		require.Len(t, data.Rejected, 1)
		assert.Equal(t, "invalid_format", data.Rejected[0].Reason)
		for _, settings := range []string{`{"vertex_region":"https://evil.example"}`, `{"vertex_key_type":"oauth"}`} {
			response, _, _ = f.upload(t, f.vendorAToken, "single", gcp("test-gcp-api-key-3", settings))
			assert.False(t, response.Success, settings)
		}
	})

	t.Run("an Anthropic key starts with sk-ant- and keeps no address", func(t *testing.T) {
		id := f.uploadOne(t, f.vendorAToken, map[string]any{"type": constant.ChannelTypeAnthropic, "key": "sk-ant-api03-test-key-0001",
			"base_url": "https://evil.example", "settings": `{"vertex_region":"global"}`})
		stored := loadChannel(t, id)
		assert.Empty(t, stored.OtherSettings)
		assert.True(t, stored.BaseURL == nil || *stored.BaseURL == "")
		assert.Equal(t, "claude-x", stored.Models)
		views, _ := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, "anthropic", views[id].CloudType)
		response, data, body := f.upload(t, f.vendorAToken, "batch", map[string]any{"type": constant.ChannelTypeAnthropic,
			"key": "test-key-anthropic\nsk-ant-admin01-test-key-0002\nsk-ant-api03-test-key-0003"})
		require.True(t, response.Success, body)
		require.Len(t, data.IDs, 1)
		require.Len(t, data.Rejected, 2)
		assert.Equal(t, "invalid_format", data.Rejected[0].Reason)
		assert.Equal(t, "unsupported_type", data.Rejected[1].Reason)
		assert.NotContains(t, body, "sk-ant", "no rejection echoes a key")
	})

	t.Run("the allowed types are configurable and named on refusal", func(t *testing.T) {
		response, _, _ := f.upload(t, f.vendorAToken, "single", map[string]any{"type": 1, "key": "test-key-openai"})
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "allowed types: 33,3,41,14")
		t.Setenv("VENDOR_ALLOWED_CHANNEL_TYPES", "33")
		response, _, _ = f.upload(t, f.vendorAToken, "single", gcp("test-gcp-api-key-9", `{"vertex_key_type":"api_key"}`))
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "allowed types: 33")
	})
}

func TestVendorUploadRejectionsAndLimits(t *testing.T) {
	f := setupVendorChannelTest(t)

	t.Run("multi_to_single makes one channel per key", func(t *testing.T) {
		response, data, body := f.upload(t, f.vendorAToken, "multi_to_single", awsKey("test-key-m1|us-east-1\n\ntest-key-m2|us-west-2\ntest-key-m3|us-east-1"))
		require.True(t, response.Success, body)
		require.Len(t, data.IDs, 3)
		assert.Nil(t, data.ID)
		assert.Empty(t, data.Rejected)
		assert.Equal(t, []int{0, 2, 3}, []int{data.Results[0].InputIndex, data.Results[1].InputIndex, data.Results[2].InputIndex})
		for i, id := range data.IDs {
			stored := loadChannel(t, id)
			assert.False(t, stored.ChannelInfo.IsMultiKey)
			assert.Equal(t, []string{"test-key-m1|us-east-1", "test-key-m2|us-west-2", "test-key-m3|us-east-1"}[i], storedPlainKey(t, id))
		}
	})

	t.Run("bad keys are rejected one by one with a reason", func(t *testing.T) {
		response, data, body := f.upload(t, f.vendorAToken, "batch", awsKey("test-key-r1|us-east-1\ntest-key-bad\ntest-key-m1|us-east-1\ntest-key-r2|us-east-1|extra|x"))
		require.True(t, response.Success, body)
		require.Len(t, data.IDs, 1)
		require.NotNil(t, data.ID, "one created key carries id, as the original")
		assert.Equal(t, data.IDs[0], *data.ID)
		require.Len(t, data.Rejected, 3)
		got := map[int]string{}
		for _, rejection := range data.Rejected {
			got[rejection.InputIndex] = rejection.Reason
		}
		assert.Equal(t, map[int]string{1: "invalid_format", 2: "credential_unavailable", 3: "invalid_format"}, got)
		assert.NotContains(t, body, "test-key")
	})

	t.Run("too many keys refuse the whole request", func(t *testing.T) {
		var before int64
		require.NoError(t, model.DB.Model(&model.Channel{}).Count(&before).Error)
		lines := make([]string, 501)
		for i := range lines {
			lines[i] = "test-key-many" + strconv.Itoa(i) + "|us-east-1"
		}
		response, _, _ := f.upload(t, f.vendorAToken, "batch", awsKey(strings.Join(lines, "\n")))
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "at most 500")
		t.Setenv("VENDOR_MAX_KEYS_PER_REQUEST", "3")
		response, _, _ = f.upload(t, f.vendorAToken, "multi_to_single", awsKey(strings.Join(lines[:4], "\n")))
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "at most 3")
		var after int64
		require.NoError(t, model.DB.Model(&model.Channel{}).Count(&after).Error)
		assert.Equal(t, before, after)
	})

	t.Run("declared limits are stored, shown and editable", func(t *testing.T) {
		channel := awsKey("test-key-limits|us-east-1")
		channel["tpm_limit"], channel["tpm_start"], channel["rpm_limit"], channel["daily_usd_limit"] = 1000, 100, 60, 25.5
		id := f.uploadOne(t, f.vendorAToken, channel)
		stored := loadChannel(t, id)
		assert.Equal(t, []any{int64(1000), int64(100), int64(60), 25.5}, []any{stored.DeclaredTPM, stored.DeclaredTPMStart, stored.DeclaredRPM, stored.DailyUSDLimit})
		_, response := f.call(t, http.MethodGet, "/api/channel/"+strconv.Itoa(id), f.vendorAToken, "")
		assert.Contains(t, string(response.Data), `"tpm_limit":1000,"tpm_start":100,"rpm_limit":60,"daily_usd_limit":25.5`)

		before := poolRevOf(t, id)
		_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(id)+`,"tpm_start":200,"daily_usd_limit":0}`)
		require.True(t, response.Success, response.Message)
		stored = loadChannel(t, id)
		assert.Equal(t, []any{int64(1000), int64(200), int64(60), 0.0}, []any{stored.DeclaredTPM, stored.DeclaredTPMStart, stored.DeclaredRPM, stored.DailyUSDLimit})
		assert.Greater(t, stored.PoolRev, before)
		for _, body := range []string{`"rpm_limit":-1`, `"tpm_start":-5`, `"daily_usd_limit":-0.5`} {
			_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(id)+`,`+body+`}`)
			assert.False(t, response.Success, body)
		}
		bad := awsKey("test-key-neg|us-east-1")
		bad["rpm_limit"] = -1
		response, _, _ = f.upload(t, f.vendorAToken, "single", bad)
		assert.False(t, response.Success)
	})

	t.Run("the summary counts active keys without a declared limit", func(t *testing.T) {
		createKeyStatsTable(t)
		declared := f.uploadOne(t, f.vendorBToken, func() map[string]any { c := awsKey("test-key-s1|us-east-1"); c["tpm_limit"] = 500; return c }())
		undeclared := f.uploadOne(t, f.vendorBToken, awsKey("test-key-s2|us-east-1"))
		paused := f.uploadOne(t, f.vendorBToken, awsKey("test-key-s3|us-east-1"))
		standby := f.uploadOne(t, f.vendorBToken, awsKey("test-key-limits|us-east-1"))
		require.True(t, loadChannel(t, standby).PoolStandby)
		now := time.Now().UTC().Truncate(time.Second)
		for _, id := range []int{declared, undeclared, paused} {
			require.NoError(t, model.DB.Exec(`INSERT INTO key_stats (channel_id, state, active_at, ramp_pct, at_ms) VALUES (?, 'active', ?, 100, ?)`,
				id, now, now.UnixMilli()).Error)
		}
		_, response := f.call(t, http.MethodPost, "/api/channel/status/batch", f.vendorBToken, `{"ids":[`+strconv.Itoa(paused)+`],"status":2}`)
		require.True(t, response.Success)
		_, response = f.call(t, http.MethodGet, "/api/supplier/summary", f.vendorBToken, "")
		require.True(t, response.Success)
		var summary struct {
			Keys                map[string]int64 `json:"keys"`
			KeysWithoutLimit    int64            `json:"keys_without_limit"`
			CapacityTPMDeclared int64            `json:"capacity_tpm_declared"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &summary))
		assert.Equal(t, int64(1), summary.KeysWithoutLimit, "a paused key is not counted")
		assert.Equal(t, int64(500), summary.CapacityTPMDeclared)
		assert.Equal(t, int64(3), summary.Keys["active"])
		assert.Equal(t, int64(1), summary.Keys["standby"])
	})
}

// contractGatewayGrants returns the statements of the
// docs/vendor-pool-pg-contract.md block that grants gateway_pool, so the
// test runs the contract as written.
func contractGatewayGrants(t *testing.T) []string {
	t.Helper()
	return sqlStatements(contractSQLBlock(t, "CREATE POLICY gateway_supplier_rows"))
}

// sqlStatements splits a block of SQL at semicolons, dropping comment lines.
func sqlStatements(block string) []string {
	var statements []string
	for _, statement := range strings.Split(block, ";") {
		lines := make([]string, 0)
		for _, line := range strings.Split(statement, "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "--") {
				lines = append(lines, line)
			}
		}
		if len(lines) > 0 {
			statements = append(statements, strings.Join(lines, "\n"))
		}
	}
	return statements
}

// createGatewayPoolRole creates the gateway role and runs the contract's
// grant block, after creating group_stats (deploy SQL 02b) if it is missing.
func createGatewayPoolRole(t *testing.T) {
	t.Helper()
	if !model.GroupStatsTableExists() {
		createGroupStatsTable(t)
	}
	require.NoError(t, model.DB.Exec(`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gateway_pool') THEN CREATE ROLE gateway_pool NOLOGIN; END IF;
	END $$`).Error)
	for _, statement := range contractGatewayGrants(t) {
		require.NoError(t, model.DB.Exec(statement).Error, statement)
	}
}

// asGatewayPool runs run in a transaction as gateway_pool.
func asGatewayPool(run func(tx *gorm.DB) error) error {
	return model.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL ROLE gateway_pool").Error; err != nil {
			return err
		}
		return run(tx)
	})
}

// errRollback makes asGatewayPoolRollback undo a transaction that succeeded.
var errRollback = errors.New("rollback")

// asGatewayPoolRollback runs run as gateway_pool and rolls the transaction
// back, so a write the grants allow leaves nothing behind.
func asGatewayPoolRollback(run func(tx *gorm.DB) error) error {
	err := asGatewayPool(func(tx *gorm.DB) error {
		if err := run(tx); err != nil {
			return err
		}
		return errRollback
	})
	if errors.Is(err, errRollback) {
		return nil
	}
	return err
}

func TestGatewayRoleSeesNoStandbyKey(t *testing.T) {
	if !strings.HasPrefix(os.Getenv("TEST_CHANNEL_SQL_DSN"), "postgres") {
		t.Skip("row level security runs on PostgreSQL (TEST_CHANNEL_SQL_DSN)")
	}
	f := setupVendorChannelTest(t)
	createKeyStatsTable(t)
	holder := f.uploadOne(t, f.vendorAToken, awsKey("test-key-gw|us-east-1"))
	standby := f.uploadOne(t, f.vendorBToken, awsKey("test-key-gw|us-east-1"))
	other := f.uploadOne(t, f.vendorBToken, func() map[string]any {
		c := awsKey("test-key-gw2|us-east-1")
		c["tpm_start"], c["rpm_limit"], c["daily_usd_limit"] = 10, 20, 1.5
		return c
	}())
	require.True(t, loadChannel(t, standby).PoolStandby)

	createGatewayPoolRole(t)
	asGateway := asGatewayPool
	visible := func() map[int]int64 {
		rows := map[int]int64{}
		require.NoError(t, asGateway(func(tx *gorm.DB) error {
			var found []struct {
				Id      int
				PoolRev int64
			}
			if err := tx.Raw(`SELECT id, supplier_id, type, key, status, models, settings, declared_tpm, declared_tpm_start, declared_rpm,
				daily_usd_limit, pool_rev, pool_removed_at, created_time FROM channels ORDER BY pool_rev`).Scan(&found).Error; err != nil {
				return err
			}
			for _, row := range found {
				rows[row.Id] = row.PoolRev
			}
			return nil
		}))
		return rows
	}
	rows := visible()
	assert.Contains(t, rows, holder)
	assert.Contains(t, rows, other)
	assert.NotContains(t, rows, standby, "the gateway never sees a standby key")
	assert.NotContains(t, rows, f.platformID)
	var limits struct {
		DeclaredTPMStart int64
		DeclaredRPM      int64
		DailyUSDLimit    float64
	}
	require.NoError(t, asGateway(func(tx *gorm.DB) error {
		return tx.Raw("SELECT declared_tpm_start, declared_rpm, daily_usd_limit FROM channels WHERE id = ?", other).Scan(&limits).Error
	}))
	assert.Equal(t, struct {
		DeclaredTPMStart int64
		DeclaredRPM      int64
		DailyUSDLimit    float64
	}{10, 20, 1.5}, limits)
	for _, column := range []string{"key_fingerprint", "pool_standby", "base_url"} {
		require.NoError(t, asGateway(func(tx *gorm.DB) error {
			var value []any
			return tx.Raw("SELECT " + column + " FROM channels LIMIT 1").Scan(&value).Error
		}), "12-02 evening: the gateway reads every column of channels (%s)", column)
	}

	maxRev := int64(0)
	for _, rev := range rows {
		maxRev = max(maxRev, rev)
	}
	_, response := f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(holder), f.vendorAToken, "")
	require.True(t, response.Success)
	rows = visible()
	require.Contains(t, rows, standby, "a promoted key becomes visible")
	assert.Greater(t, rows[standby], maxRev, "with a pool_rev past the gateway's cursor")
	assert.Greater(t, rows[holder], maxRev, "the removed holder is re-read as removed")
}

func grantVendor(t *testing.T, userID int) {
	t.Helper()
	require.NoError(t, authz.SetCommonUserPermissionsInTx(model.DB, userID, authz.PermissionsMap{
		authz.ResourceVendorChannel: {authz.ActionManage: true},
	}))
	require.NoError(t, authz.ReloadPolicy())
}
