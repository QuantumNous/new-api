package router

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type vendorFixture struct {
	engine                     *gin.Engine
	rootToken, adminToken      string
	vendorA, vendorB, plain    *model.User
	unbound                    *model.User
	vendorAToken, vendorBToken string
	plainToken, unboundToken   string
	supplierA, supplierB       *model.Supplier
	internal                   *model.Supplier
	platformID                 int
}

type vendorResponse struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// setupVendorChannelTest runs the full startup migration on a fresh database
// (SQLite, or TEST_CHANNEL_SQL_DSN for PostgreSQL) and registers the real
// channel, supplier and pool routes. The supplier key encryption key is
// random per run and only lives in this process's environment.
func setupVendorChannelTest(t *testing.T) *vendorFixture {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster, previousCache, previousRedis, previousSQLite := common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath = previousMaster, previousCache, previousRedis, previousSQLite
	})
	t.Setenv("SQL_DSN", os.Getenv("TEST_CHANNEL_SQL_DSN"))
	t.Setenv("LOG_SQL_DSN", "")
	encryptionKey := make([]byte, 32)
	_, err := rand.Read(encryptionKey)
	require.NoError(t, err)
	t.Setenv(common.PoolKeyEncryptionKeyEnv, base64.StdEncoding.EncodeToString(encryptionKey))
	fingerprintKey := make([]byte, 32)
	_, err = rand.Read(fingerprintKey)
	require.NoError(t, err)
	t.Setenv(common.PoolKeyFingerprintKeyEnv, base64.StdEncoding.EncodeToString(fingerprintKey))
	resetVendorTestDatabase(t)
	common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled = true, false, false
	common.SQLitePath = filepath.Join(t.TempDir(), "vendor.db")
	require.NoError(t, model.InitDB())
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	model.LOG_DB = model.DB
	common.SetLogDatabaseType(common.MainDatabaseType())
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	require.NoError(t, authz.Init(model.DB))

	f := &vendorFixture{}
	f.internal, err = model.GetInternalSupplier()
	require.NoError(t, err, "startup creates the internal supplier")
	f.supplierA = &model.Supplier{Code: "supplier-a", Name: "A", Status: model.SupplierStatusEnabled}
	f.supplierB = &model.Supplier{Code: "supplier-b", Name: "B", Status: model.SupplierStatusEnabled}
	require.NoError(t, model.DB.Create(f.supplierA).Error)
	require.NoError(t, model.DB.Create(f.supplierB).Error)
	for _, entry := range []model.PoolModelMap{
		{Model: "claude-x", CloudType: "aws", UpstreamModel: "us.anthropic.claude-x", Enabled: true},
		{Model: "claude-y", CloudType: "aws", UpstreamModel: "us.anthropic.claude-y", Enabled: true},
		{Model: "gpt-z", CloudType: "azure", UpstreamModel: "gpt-z-deploy", Enabled: true},
	} {
		require.NoError(t, model.DB.Create(&entry).Error)
	}

	newUser := func(name string, role int) (*model.User, string) {
		token := "legacy-" + name + "-token"
		user := &model.User{Username: name, Password: "password-placeholder", Role: role, Status: common.UserStatusEnabled,
			Group: "default", AccessToken: &token, AffCode: "aff-" + name}
		require.NoError(t, model.DB.Create(user).Error)
		return user, token
	}
	_, f.rootToken = newUser("vendor-test-root", common.RoleRootUser)
	_, f.adminToken = newUser("vendor-test-admin", common.RoleAdminUser)
	f.vendorA, f.vendorAToken = newUser("vendor-a", common.RoleCommonUser)
	f.vendorB, f.vendorBToken = newUser("vendor-b", common.RoleCommonUser)
	f.unbound, f.unboundToken = newUser("vendor-unbound", common.RoleCommonUser)
	f.plain, f.plainToken = newUser("plain-user", common.RoleCommonUser)
	for _, vendor := range []*model.User{f.vendorA, f.vendorB, f.unbound} {
		require.NoError(t, authz.SetCommonUserPermissionsInTx(model.DB, vendor.Id, authz.PermissionsMap{
			authz.ResourceVendorChannel: {authz.ActionManage: true},
		}))
	}
	require.NoError(t, authz.ReloadPolicy())

	baseURL := "https://platform.example"
	platform := &model.Channel{Name: "platform", Type: 1, Key: "test-platform-key-1", BaseURL: &baseURL,
		Models: "gpt-x,claude-x", Group: "default", Status: common.ChannelStatusEnabled}
	require.NoError(t, platform.Insert())
	f.platformID = platform.Id

	gin.SetMode(gin.TestMode)
	f.engine = gin.New()
	api := f.engine.Group("/api")
	registerChannelRoutes(api)
	registerSupplierRoutes(api)

	// Vendors are bound through the root-only pool route.
	for _, binding := range [][2]int{{f.vendorA.Id, f.supplierA.Id}, {f.vendorB.Id, f.supplierB.Id}} {
		recorder, response := f.call(t, http.MethodPost, "/api/pool/supplier_users", f.rootToken,
			`{"user_id":`+strconv.Itoa(binding[0])+`,"supplier_id":`+strconv.Itoa(binding[1])+`}`)
		require.True(t, response.Success, recorder.Body.String())
	}
	return f
}

func (f *vendorFixture) call(t *testing.T, method, path, token, body string) (*httptest.ResponseRecorder, vendorResponse) {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	var response vendorResponse
	if recorder.Code == http.StatusOK {
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	}
	return recorder, response
}

func (f *vendorFixture) addVendorChannels(t *testing.T, token, mode, key, tag string) []int {
	t.Helper()
	body := `{"mode":"` + mode + `","batch_add_set_key_prefix_2_name":true,"channel":{"type":33,"key":` + strconv.Quote(key) +
		`,"name":"vendor","remark":"batch-7","models":"claude-x","tag":"` + tag + `","declared_tpm":1000,"supplier_id":1,` +
		`"base_url":"https://evil.example","setting":"{\"proxy\":\"http://evil.example:8080\"}",` +
		`"header_override":"{\"X-Evil\":\"1\"}","param_override":"{\"a\":1}","model_mapping":"{\"a\":\"b\"}",` +
		`"status_code_mapping":"{\"429\":\"500\"}","group":"default","priority":99,"openai_organization":"org-evil",` +
		`"settings":"{\"aws_key_type\":\"api_key\",\"aws_api_type\":\"mantle\",\"azure_resource\":\"evil\"}"}}`
	recorder, response := f.call(t, http.MethodPost, "/api/channel/", token, body)
	require.True(t, response.Success, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	var data struct {
		IDs []int `json:"ids"`
	}
	require.NoError(t, common.Unmarshal(response.Data, &data))
	return data.IDs
}

// regionFields matches the region fields of a body (pool_region of a key,
// region of a quota group): a region is not a secret, so it is left out of
// the key fragment check below.
var regionFields = regexp.MustCompile(`"(pool_)?region":"[^"]*"`)

// assertNoVendorKey checks a vendor-visible body for any key, key fragment or
// encrypted key.
func assertNoVendorKey(t *testing.T, body string) {
	t.Helper()
	body = regionFields.ReplaceAllString(body, "")
	assert.NotContains(t, body, `"key"`)
	for _, fragment := range []string{"test-key", "test-platform-key", "us-east-1", "us-west-2", common.PoolKeyPrefix} {
		assert.NotContains(t, body, fragment)
	}
}

func loadChannel(t *testing.T, id int) *model.Channel {
	t.Helper()
	channel, err := model.GetChannelById(id, true)
	require.NoError(t, err)
	return channel
}

func storedPlainKey(t *testing.T, id int) string {
	t.Helper()
	stored := loadChannel(t, id).Key
	require.True(t, common.IsEncryptedPoolKey(stored), "a supplier key is stored encrypted")
	plain, err := common.DecryptPoolKey(stored)
	require.NoError(t, err)
	return plain
}

func poolRevOf(t *testing.T, id int) int64 {
	t.Helper()
	return loadChannel(t, id).PoolRev
}

// keyView is the part of the vendor key view the tests read.
type keyView struct {
	ID                    int     `json:"id"`
	Name                  string  `json:"name"`
	Remark                string  `json:"remark"`
	CloudType             string  `json:"cloud_type"`
	Status                int     `json:"status"`
	Models                string  `json:"models"`
	Settings              string  `json:"settings"`
	BaseURL               string  `json:"base_url"`
	AwsApiType            string  `json:"aws_api_type"`
	PoolStatus            string  `json:"pool_status"`
	PoolReason            string  `json:"pool_reason"`
	CoolingUntil          *int64  `json:"cooling_until"`
	CreatedAt             int64   `json:"created_at"`
	ActivatedAt           *int64  `json:"activated_at"`
	EndedAt               *int64  `json:"ended_at"`
	AliveSeconds          int64   `json:"alive_seconds"`
	CoolingCount          int64   `json:"cooling_count"`
	TPMLimit              int64   `json:"tpm_limit"`
	TPMStart              int64   `json:"tpm_start"`
	RPMLimit              int64   `json:"rpm_limit"`
	RampPercent           int64   `json:"ramp_percent"`
	EffectiveTPM          int64   `json:"effective_tpm"`
	TPMUsedLastMinute     int64   `json:"tpm_used_last_minute"`
	RPMUsedLastMinute     int64   `json:"rpm_used_last_minute"`
	RequestsTotal         int64   `json:"requests_total"`
	RateLimitedTotal      int64   `json:"rate_limited_total"`
	ErrorsTotal           int64   `json:"errors_total"`
	InputTokensTotal      int64   `json:"input_tokens_total"`
	CacheWriteTokensTotal int64   `json:"cache_write_tokens_total"`
	UsdTotal              float64 `json:"usd_total"`
	LastUsedAt            *int64  `json:"last_used_at"`
}

func (f *vendorFixture) listKeys(t *testing.T, token, query string) (map[int]keyView, int) {
	t.Helper()
	recorder, response := f.call(t, http.MethodGet, "/api/channel/?p=1&page_size=100"+query, token, "")
	require.True(t, response.Success, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	var page struct {
		Items []keyView `json:"items"`
		Total int       `json:"total"`
	}
	require.NoError(t, common.Unmarshal(response.Data, &page))
	views := map[int]keyView{}
	for _, item := range page.Items {
		views[item.ID] = item
	}
	return views, page.Total
}

// contractSQLBlock returns the first sql block of
// docs/vendor-pool-pg-contract.md that contains marker, so the tests run the
// contract as written.
func contractSQLBlock(t *testing.T, marker string) string {
	t.Helper()
	doc, err := os.ReadFile("../docs/vendor-pool-pg-contract.md")
	require.NoError(t, err)
	for _, block := range strings.Split(string(doc), "```sql")[1:] {
		block = block[:strings.Index(block, "```")]
		if strings.Contains(block, marker) {
			return block
		}
	}
	t.Fatalf("the contract has no sql block with %q", marker)
	return ""
}

// legacyKeyStatsDDL is key_stats as deployed before the 12-01 alignment,
// without last_min_requests, last_min_rate_limited, last_min_errors and
// effective_tpm.
const legacyKeyStatsDDL = `CREATE TABLE key_stats (
    channel_id         BIGINT PRIMARY KEY,
    state              VARCHAR(16)  NOT NULL DEFAULT 'pending',
    state_reason       VARCHAR(64)  NOT NULL DEFAULT '',
    state_since        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    active_at          TIMESTAMPTZ,
    ended_at           TIMESTAMPTZ,
    cooldown_until     TIMESTAMPTZ,
    cooldown_count     BIGINT       NOT NULL DEFAULT 0,
    ramp_pct           INT          NOT NULL DEFAULT 0,
    last_min_tokens    BIGINT       NOT NULL DEFAULT 0,
    requests           BIGINT       NOT NULL DEFAULT 0,
    rate_limited       BIGINT       NOT NULL DEFAULT 0,
    errors_total       BIGINT       NOT NULL DEFAULT 0,
    input_tokens       BIGINT       NOT NULL DEFAULT 0,
    output_tokens      BIGINT       NOT NULL DEFAULT 0,
    cache_read_tokens  BIGINT       NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT       NOT NULL DEFAULT 0,
    list_cost_usd      NUMERIC(18,6) NOT NULL DEFAULT 0,
    last_used_at       TIMESTAMPTZ,
    at_ms              BIGINT       NOT NULL DEFAULT 0,
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT now()
)`

// createKeyStatsTable creates key_stats with the DDL of contract section 5.
func createKeyStatsTable(t *testing.T) {
	t.Helper()
	createKeyStatsTableFrom(t, contractSQLBlock(t, "CREATE TABLE IF NOT EXISTS key_stats"))
}

// createGroupStatsTable creates group_stats with the DDL of contract
// section 5.1 (deploy SQL 02b).
func createGroupStatsTable(t *testing.T) {
	t.Helper()
	ddl := contractSQLBlock(t, "CREATE TABLE IF NOT EXISTS group_stats")
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		ddl = strings.NewReplacer("TIMESTAMPTZ", "TIMESTAMP", "now()", "CURRENT_TIMESTAMP").Replace(ddl)
	}
	require.NoError(t, model.DB.Exec(ddl).Error)
	t.Cleanup(func() { require.NoError(t, model.DB.Exec("DROP TABLE IF EXISTS group_stats").Error) })
}

func createKeyStatsTableFrom(t *testing.T, ddl string) {
	t.Helper()
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		// SQLite reads TIMESTAMP columns back as times; the PostgreSQL run
		// executes the DDL as written.
		ddl = strings.NewReplacer("TIMESTAMPTZ", "TIMESTAMP", "now()", "CURRENT_TIMESTAMP", "::jsonb", "").Replace(ddl)
	}
	require.NoError(t, model.DB.Exec(ddl).Error)
	t.Cleanup(func() { require.NoError(t, model.DB.Exec("DROP TABLE key_stats").Error) })
}

func TestVendorChannelIsolation(t *testing.T) {
	f := setupVendorChannelTest(t)
	aIDs := f.addVendorChannels(t, f.vendorAToken, "batch", "test-key-a1|us-east-1\n\ntest-key-a2|us-east-1", "shared")
	require.Len(t, aIDs, 2)
	bIDs := f.addVendorChannels(t, f.vendorBToken, "single", "test-key-b1|us-east-1", "shared")
	require.Len(t, bIDs, 1)
	a1, a2, b1 := aIDs[0], aIDs[1], bIDs[0]

	recorder, response := f.call(t, http.MethodPost, "/api/channel/", f.rootToken,
		`{"mode":"single","channel":{"type":33,"key":"test-key-internal|us-east-1","name":"ours","models":"claude-x","declared_tpm":500,"base_url":"https://evil.example"}}`)
	require.True(t, response.Success, recorder.Body.String())
	var created struct {
		ID int `json:"id"`
	}
	require.NoError(t, common.Unmarshal(response.Data, &created))
	internalID := created.ID

	t.Run("create keeps only whitelisted fields and encrypts the key", func(t *testing.T) {
		stored := loadChannel(t, a1)
		assert.Equal(t, f.supplierA.Id, stored.SupplierId, "a vendor cannot pick its supplier")
		assert.Equal(t, model.VendorChannelGroup, stored.Group)
		assert.Equal(t, "vendor", stored.Name, "the key prefix is never put into the name")
		require.NotNil(t, stored.Remark)
		assert.Equal(t, "batch-7", *stored.Remark)
		assert.NotContains(t, stored.Key, "test-key", "the database never holds the plain key")
		assert.Equal(t, "test-key-a1|us-east-1", storedPlainKey(t, a1))
		assert.Equal(t, int64(1000), stored.DeclaredTPM)
		assert.Equal(t, `{"aws_key_type":"api_key","aws_api_type":"mantle"}`, stored.OtherSettings)
		assert.Positive(t, stored.PoolRev)
		assert.Zero(t, stored.PoolRemovedAt)
		assert.True(t, stored.BaseURL == nil || *stored.BaseURL == "")
		assert.Empty(t, stored.GetSetting().Proxy)
		for name, value := range map[string]*string{"setting": stored.Setting, "header_override": stored.HeaderOverride,
			"param_override": stored.ParamOverride, "model_mapping": stored.ModelMapping, "status_code_mapping": stored.StatusCodeMapping,
			"openai_organization": stored.OpenAIOrganization} {
			assert.True(t, value == nil || *value == "", "%s = %v", name, value)
		}
		assert.Equal(t, int64(0), stored.GetPriority())
		var abilities int64
		require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id IN ?", []int{a1, a2, b1, internalID}).Count(&abilities).Error)
		assert.Zero(t, abilities, "supplier channels get no abilities")

		internal := loadChannel(t, internalID)
		assert.Equal(t, f.internal.Id, internal.SupplierId, "an admin key goes to internal by default")
		assert.Equal(t, "test-key-internal|us-east-1", storedPlainKey(t, internalID))
		assert.True(t, internal.BaseURL == nil || *internal.BaseURL == "")
	})

	t.Run("create rejects disallowed types, malformed keys, unmapped models and a missing encryption key", func(t *testing.T) {
		_, response := f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken, `{"mode":"single","channel":{"type":1,"key":"test-key-x"}}`)
		assert.False(t, response.Success)
		recorder, response := f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken, `{"mode":"multi_to_single","channel":{"type":33,"key":"test-key-x\ntest-key-y"}}`)
		assert.False(t, response.Success, "AWS keys without a region are malformed")
		assert.Contains(t, recorder.Body.String(), `"rejected":[{"input_index":0,"reason":"invalid_format"},{"input_index":1,"reason":"invalid_format"}]`)
		assertNoVendorKey(t, recorder.Body.String())
		_, response = f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken, `{"mode":"single","channel":{"type":33,"key":"test-key-x|us-east-1","models":"claude-x,gpt-z"}}`)
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "gpt-z", "gpt-z is mapped for azure only")

		recorder, response = f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken, `{"mode":"single","channel":{"type":33,"key":"test-key-all|us-east-1","name":"all-models"}}`)
		require.True(t, response.Success, recorder.Body.String())
		var data struct {
			ID int `json:"id"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &data))
		assert.Equal(t, "claude-x,claude-y", loadChannel(t, data.ID).Models, "no models means every mapped model of the cloud")
		require.NoError(t, model.DB.Delete(&model.Channel{}, data.ID).Error)

		t.Setenv(common.PoolKeyEncryptionKeyEnv, "")
		var before int64
		require.NoError(t, model.DB.Model(&model.Channel{}).Count(&before).Error)
		for _, token := range []string{f.vendorAToken, f.rootToken} {
			_, response = f.call(t, http.MethodPost, "/api/channel/", token, `{"mode":"single","channel":{"type":33,"key":"test-key-nokey|us-east-1","models":"claude-x"}}`)
			assert.False(t, response.Success)
			assert.Contains(t, response.Message, common.PoolKeyEncryptionKeyEnv)
		}
		_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(a1)+`,"key":"test-key-nokey|us-east-1"}`)
		assert.False(t, response.Success)
		var after int64
		require.NoError(t, model.DB.Model(&model.Channel{}).Count(&after).Error)
		assert.Equal(t, before, after, "nothing is stored in plain text")
	})

	t.Run("azure keys take a resource name and API version, or an APIM base URL, never another address", func(t *testing.T) {
		for _, settings := range []string{`{}`, `{\"azure_resource\":\"https://evil.example\"}`, `{\"azure_resource\":\"ok-res\",\"api_version\":\"latest\"}`} {
			_, response := f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken,
				`{"mode":"single","channel":{"type":3,"key":"test-key-az","models":"gpt-z","settings":"`+settings+`"}}`)
			assert.False(t, response.Success, settings)
		}
		_, response := f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken,
			`{"mode":"single","channel":{"type":3,"key":"test-key-az","models":"gpt-z","base_url":"https://evil.example",`+
				`"settings":"{\"azure_resource\":\"my-res-1\"}"}}`)
		assert.False(t, response.Success)
		assert.True(t, strings.HasPrefix(response.Message, "invalid_base_url"), response.Message)
		recorder, response := f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken,
			`{"mode":"single","channel":{"type":3,"key":"test-key-az","models":"gpt-z","base_url":"  ",`+
				`"settings":"{\"azure_resource\":\"my-res-1\",\"api_version\":\"2024-10-21-preview\",\"aws_key_type\":\"api_key\"}"}}`)
		require.True(t, response.Success, recorder.Body.String())
		var data struct {
			ID int `json:"id"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &data))
		stored := loadChannel(t, data.ID)
		assert.Equal(t, `{"azure_resource":"my-res-1","api_version":"2024-10-21-preview"}`, stored.OtherSettings)
		assert.True(t, stored.BaseURL == nil || *stored.BaseURL == "")
		views, _ := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, "azure", views[data.ID].CloudType)
		require.NoError(t, model.DB.Delete(&model.Channel{}, data.ID).Error)
	})

	t.Run("list search and get see only own keys, pending without key stats", func(t *testing.T) {
		views, total := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, 2, total)
		require.Contains(t, views, a1)
		require.Contains(t, views, a2)
		for _, id := range []int{b1, internalID, f.platformID} {
			assert.NotContains(t, views, id)
		}
		got := views[a1]
		assert.Equal(t, "pending", got.PoolStatus)
		assert.Equal(t, "aws", got.CloudType)
		assert.Equal(t, "batch-7", got.Remark)
		assert.Equal(t, int64(1000), got.TPMLimit)
		assert.Zero(t, got.RequestsTotal)
		assert.Zero(t, got.AliveSeconds)
		assert.Nil(t, got.ActivatedAt)
		assert.Nil(t, got.LastUsedAt)
		assert.Positive(t, got.CreatedAt)

		for _, keyword := range []string{strconv.Itoa(b1), strconv.Itoa(f.platformID), strconv.Itoa(internalID), "test-key-b1|us-east-1", "platform", "ours"} {
			_, response := f.call(t, http.MethodGet, "/api/channel/search?keyword="+keyword, f.vendorAToken, "")
			require.True(t, response.Success)
			assert.Contains(t, string(response.Data), `"total":0`, keyword)
		}
		recorder, response := f.call(t, http.MethodGet, "/api/channel/search?keyword=vendor", f.vendorAToken, "")
		assert.Contains(t, string(response.Data), `"total":2`)
		assertNoVendorKey(t, recorder.Body.String())

		recorder, response = f.call(t, http.MethodGet, "/api/channel/"+strconv.Itoa(a1), f.vendorAToken, "")
		require.True(t, response.Success)
		assert.Contains(t, string(response.Data), `"pool_status":"pending"`)
		assertNoVendorKey(t, recorder.Body.String())
		for _, id := range []int{b1, f.platformID, internalID} {
			recorder, response = f.call(t, http.MethodGet, "/api/channel/"+strconv.Itoa(id), f.vendorAToken, "")
			assert.False(t, response.Success)
			assert.Equal(t, "record not found", response.Message)
			assertNoVendorKey(t, recorder.Body.String())
		}
	})

	t.Run("update edits own key but not its credential, clears upstream overrides and bumps pool_rev", func(t *testing.T) {
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", a1).Updates(map[string]any{
			"setting": `{"proxy":"http://admin-set.example:3128"}`, "model_mapping": `{"x":"y"}`,
		}).Error)
		before := poolRevOf(t, a1)
		body := `{"id":` + strconv.Itoa(a1) + `,"name":"a1-renamed","key":"","tpm_limit":5,"models":"claude-y",` +
			`"base_url":"https://evil.example","header_override":"{\"X-Evil\":\"1\"}","setting":"{\"proxy\":\"http://evil\"}","group":"default","supplier_id":` + strconv.Itoa(f.supplierB.Id) + `}`
		recorder, response := f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, body)
		require.True(t, response.Success, recorder.Body.String())
		assertNoVendorKey(t, recorder.Body.String())
		stored := loadChannel(t, a1)
		assert.Equal(t, "a1-renamed", stored.Name)
		assert.Equal(t, "test-key-a1|us-east-1", storedPlainKey(t, a1), "an empty key is no change")
		assert.Equal(t, int64(5), stored.DeclaredTPM)
		assert.Equal(t, "claude-y", stored.Models)
		assert.Equal(t, f.supplierA.Id, stored.SupplierId)
		assert.Equal(t, model.VendorChannelGroup, stored.Group)
		assert.True(t, stored.BaseURL == nil || *stored.BaseURL == "")
		assert.Empty(t, stored.GetSetting().Proxy)
		assert.True(t, stored.HeaderOverride == nil || *stored.HeaderOverride == "")
		assert.True(t, stored.ModelMapping == nil || *stored.ModelMapping == "")
		assert.Greater(t, stored.PoolRev, before)

		_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(a1)+`,"name":"a1-again","key":"test-key-a1b|us-west-2"}`)
		assert.False(t, response.Success)
		assert.True(t, strings.HasPrefix(response.Message, "credential_immutable"), response.Message)
		assert.Equal(t, "test-key-a1|us-east-1", storedPlainKey(t, a1))
		assert.Equal(t, "a1-renamed", loadChannel(t, a1).Name, "a refused edit changes nothing")
		_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(a1)+`,"models":"gpt-z"}`)
		assert.False(t, response.Success, "gpt-z is not mapped for aws")
		_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(a1)+`,"status":2}`)
		assert.False(t, response.Success)
		for _, id := range []int{b1, f.platformID, internalID} {
			before := loadChannel(t, id)
			_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(id)+`,"name":"hijacked","key":"test-key-hijack"}`)
			assert.False(t, response.Success)
			assert.Equal(t, "record not found", response.Message)
			after := loadChannel(t, id)
			assert.Equal(t, before.Name, after.Name)
			assert.Equal(t, before.Key, after.Key)
		}
	})

	t.Run("batch status refuses other suppliers as a whole and works with the channel cache", func(t *testing.T) {
		_, response := f.call(t, http.MethodPost, "/api/channel/status/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(a1)+`,`+strconv.Itoa(b1)+`],"status":2}`)
		assert.False(t, response.Success)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a1).Status)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, b1).Status)

		_, response = f.call(t, http.MethodPost, "/api/channel/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(a2)+`,`+strconv.Itoa(f.platformID)+`]}`)
		assert.False(t, response.Success)
		assert.Zero(t, loadChannel(t, a2).PoolRemovedAt)
		loadChannel(t, f.platformID)

		_, response = f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(b1), f.vendorAToken, "")
		assert.False(t, response.Success)
		assert.Zero(t, loadChannel(t, b1).PoolRemovedAt)

		common.MemoryCacheEnabled = true
		model.InitChannelCache()
		defer func() { common.MemoryCacheEnabled = false }()
		before := poolRevOf(t, a2)
		recorder, response := f.call(t, http.MethodPost, "/api/channel/status/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(a1)+`,`+strconv.Itoa(a2)+`],"status":2}`)
		require.True(t, response.Success, recorder.Body.String())
		assert.Equal(t, "2", string(response.Data))
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, a2).Status)
		assert.Greater(t, poolRevOf(t, a2), before)

		// An admin's status change reaches a supplier channel with the cache on.
		_, response = f.call(t, http.MethodPost, "/api/channel/"+strconv.Itoa(a2)+"/status", f.adminToken, `{"status":1}`)
		require.True(t, response.Success)
		assert.Equal(t, "true", string(response.Data))
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a2).Status)
		_, response = f.call(t, http.MethodPost, "/api/channel/"+strconv.Itoa(a2)+"/status", f.adminToken, `{"status":2}`)
		require.True(t, response.Success)
	})

	t.Run("tag operations touch only own keys", func(t *testing.T) {
		_, response := f.call(t, http.MethodPost, "/api/channel/tag/enabled", f.vendorAToken, `{"tag":"shared"}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a2).Status)
		_, response = f.call(t, http.MethodPost, "/api/channel/tag/disabled", f.vendorAToken, `{"tag":"shared"}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, a1).Status)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, b1).Status)

		_, response = f.call(t, http.MethodPut, "/api/channel/tag", f.vendorAToken, `{"tag":"shared","models":"gpt-z"}`)
		assert.False(t, response.Success, "tag models are checked against the map too")
		_, response = f.call(t, http.MethodPut, "/api/channel/tag", f.vendorAToken,
			`{"tag":"shared","new_tag":"a-only","models":"claude-y","groups":"default","priority":7,"header_override":"{\"X\":\"1\"}"}`)
		require.True(t, response.Success)
		a := loadChannel(t, a1)
		assert.Equal(t, "a-only", a.GetTag())
		assert.Equal(t, "claude-y", a.Models)
		assert.Equal(t, model.VendorChannelGroup, a.Group)
		assert.Equal(t, int64(0), a.GetPriority())
		assert.True(t, a.HeaderOverride == nil || *a.HeaderOverride == "")
		b := loadChannel(t, b1)
		assert.Equal(t, "shared", b.GetTag())
		assert.Equal(t, "claude-x", b.Models)
		_, response = f.call(t, http.MethodPost, "/api/channel/tag/enabled", f.vendorAToken, `{"tag":"a-only"}`)
		require.True(t, response.Success)
	})

	t.Run("pool_rev increases with every change of a supplier channel", func(t *testing.T) {
		var maxRev int64
		require.NoError(t, model.DB.Model(&model.Channel{}).Select("COALESCE(MAX(pool_rev), 0)").Scan(&maxRev).Error)
		steps := []func(){
			func() {
				f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(a2)+`,"name":"rev-1"}`)
			},
			func() {
				f.call(t, http.MethodPost, "/api/channel/status/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(a2)+`],"status":2}`)
			},
			func() {
				f.call(t, http.MethodPost, "/api/channel/status/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(a2)+`],"status":1}`)
			},
			func() {
				f.call(t, http.MethodPut, "/api/channel/", f.rootToken, `{"id":`+strconv.Itoa(a2)+`,"name":"rev-admin"}`)
			},
		}
		for i, step := range steps {
			step()
			rev := poolRevOf(t, a2)
			assert.Greater(t, rev, maxRev, "step %d", i)
			maxRev = rev
		}
		platform := loadChannel(t, f.platformID)
		assert.Zero(t, platform.PoolRev, "platform channels carry no pool_rev")
	})

	t.Run("delete takes a key off the pool but keeps it listed as removed", func(t *testing.T) {
		before := poolRevOf(t, a2)
		_, response := f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(a2), f.vendorAToken, "")
		require.True(t, response.Success, response.Message)
		stored := loadChannel(t, a2)
		assert.Positive(t, stored.PoolRemovedAt)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, stored.Status)
		assert.Greater(t, stored.PoolRev, before)
		assert.Equal(t, "test-key-a2|us-east-1", storedPlainKey(t, a2), "the row stays, still encrypted")

		views, total := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, 2, total)
		assert.Equal(t, "removed", views[a2].PoolStatus)
		assert.Equal(t, "removed", views[a2].PoolReason)
		require.NotNil(t, views[a2].EndedAt)
		assert.Equal(t, stored.PoolRemovedAt, *views[a2].EndedAt)
		_, total = f.listKeys(t, f.vendorAToken, "&include_removed=false")
		assert.Equal(t, 1, total)
		views, total = f.listKeys(t, f.vendorAToken, "&pool_status=removed")
		assert.Equal(t, 1, total)
		assert.Contains(t, views, a2)
		_, total = f.listKeys(t, f.vendorAToken, "&pool_status=pending")
		assert.Equal(t, 1, total)

		_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(a2)+`,"name":"revive"}`)
		assert.False(t, response.Success)
		_, response = f.call(t, http.MethodPost, "/api/channel/status/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(a2)+`],"status":1}`)
		require.True(t, response.Success)
		assert.Equal(t, "0", string(response.Data), "a removed key is not re-enabled")
		// Whatever path writes it, a removed key stays disabled.
		_, response = f.call(t, http.MethodPost, "/api/channel/tag/enabled", f.adminToken, `{"tag":"a-only"}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, a2).Status)
		_, response = f.call(t, http.MethodDelete, "/api/channel/disabled", f.rootToken, "")
		require.True(t, response.Success)
		loadChannel(t, a2)

		// An admin delete removes a supplier key the same way.
		_, response = f.call(t, http.MethodPost, "/api/channel/batch", f.rootToken, `{"ids":[`+strconv.Itoa(internalID)+`,`+strconv.Itoa(f.platformID)+`]}`)
		assert.False(t, response.Success, "a batch cannot mix supplier and platform channels")
		_, response = f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(internalID), f.rootToken, "")
		require.True(t, response.Success)
		assert.Positive(t, loadChannel(t, internalID).PoolRemovedAt)
	})

	t.Run("vendors are refused every other channel route", func(t *testing.T) {
		id := strconv.Itoa(a1)
		for _, route := range [][2]string{
			{http.MethodGet, "/api/channel/test/" + id}, {http.MethodGet, "/api/channel/test"},
			{http.MethodGet, "/api/channel/fetch_models/" + id}, {http.MethodPost, "/api/channel/fetch_models"},
			{http.MethodGet, "/api/channel/update_balance/" + id}, {http.MethodGet, "/api/channel/update_balance"},
			{http.MethodPost, "/api/channel/" + id + "/key"},
			{http.MethodDelete, "/api/channel/disabled"}, {http.MethodPost, "/api/channel/copy/" + id},
			{http.MethodPost, "/api/channel/multi_key/manage"}, {http.MethodGet, "/api/channel/ops"},
			{http.MethodGet, "/api/channel/models"}, {http.MethodPost, "/api/channel/batch/tag"},
			{http.MethodGet, "/api/channel/tag/models"}, {http.MethodPost, "/api/channel/fix"},
			{http.MethodPost, "/api/channel/upstream_updates/detect"}, {http.MethodGet, "/api/channel/default_base_urls"},
			{http.MethodGet, "/api/pool/suppliers"}, {http.MethodPut, "/api/pool/suppliers/" + strconv.Itoa(f.supplierA.Id)},
			{http.MethodPost, "/api/pool/supplier_users"}, {http.MethodPost, "/api/pool/model_map"},
		} {
			recorder, _ := f.call(t, route[0], route[1], f.vendorAToken, `{"id":`+id+`,"target_tpm":1}`)
			assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", route[0], route[1])
			assertNoVendorKey(t, recorder.Body.String())
		}
		for _, path := range []string{"/api/channel/", "/api/supplier/summary", "/api/supplier/models"} {
			recorder, _ := f.call(t, http.MethodGet, path, f.plainToken, "")
			assert.Equal(t, http.StatusForbidden, recorder.Code, "a common user without the grant: %s", path)
			recorder, _ = f.call(t, http.MethodGet, path, f.unboundToken, "")
			assert.Equal(t, http.StatusForbidden, recorder.Code, "a vendor bound to no supplier: %s", path)
			assert.Contains(t, recorder.Body.String(), "VENDOR_SUPPLIER_NOT_BOUND", path)
		}
		_, response := f.call(t, http.MethodPost, "/api/pool/supplier_users", f.rootToken,
			`{"user_id":`+strconv.Itoa(f.unbound.Id)+`,"supplier_id":`+strconv.Itoa(f.internal.Id)+`}`)
		assert.False(t, response.Success, "no vendor acts for internal")
		recorder, _ := f.call(t, http.MethodPost, "/api/pool/supplier_users", f.adminToken,
			`{"user_id":`+strconv.Itoa(f.unbound.Id)+`,"supplier_id":`+strconv.Itoa(f.supplierA.Id)+`}`)
		assert.Equal(t, http.StatusForbidden, recorder.Code, "binding is root only")
		user, err := model.GetUserById(f.unbound.Id, false)
		require.NoError(t, err)
		user.SupplierId = f.supplierA.Id
		require.NoError(t, user.Update(false))
		supplierID, err := model.GetUserSupplierID(f.unbound.Id)
		require.NoError(t, err)
		assert.Zero(t, supplierID, "a user update never writes supplier_id")
	})

	t.Run("scoped access tokens need the vendor scope", func(t *testing.T) {
		newPAT := func(scope string) string {
			suffix, err := common.GenerateRandomCharsKey(43)
			require.NoError(t, err)
			raw := model.AccessTokenPrefix + suffix
			token := model.UserAccessToken{Name: scope, TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
			require.NoError(t, token.SetScopes([]string{scope}))
			require.NoError(t, model.CreateUserAccessToken(f.vendorA.Id, &token, service.AccessTokenMaxPerUser))
			return raw
		}
		vendorScope := service.AccessTokenScopeOf(authz.VendorChannelManage)
		_, err := service.NormalizeAccessTokenScopes(f.vendorA.Id, common.RoleCommonUser, []string{vendorScope})
		require.NoError(t, err, "a vendor may grant its token the vendor scope")
		_, err = service.NormalizeAccessTokenScopes(f.plain.Id, common.RoleCommonUser, []string{vendorScope})
		require.ErrorIs(t, err, service.ErrAccessTokenScopeForbidden)
		_, err = service.NormalizeAccessTokenScopes(f.vendorA.Id, common.RoleCommonUser, []string{"channel:read"})
		require.ErrorIs(t, err, service.ErrAccessTokenScopeForbidden)

		recorder, _ := f.call(t, http.MethodGet, "/api/channel/", newPAT(vendorScope), "")
		assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		recorder, _ = f.call(t, http.MethodGet, "/api/supplier/summary", newPAT(vendorScope), "")
		assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		recorder, _ = f.call(t, http.MethodGet, "/api/channel/", newPAT("profile:read"), "")
		assert.Equal(t, http.StatusForbidden, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "ACCESS_TOKEN_SCOPE_DENIED")
	})

	t.Run("key stats and summary cover only own keys", func(t *testing.T) {
		_, response := f.call(t, http.MethodGet, "/api/supplier/summary", f.vendorAToken, "")
		require.True(t, response.Success)
		assert.JSONEq(t, `{"keys":{"pending":1,"active":0,"cooling":0,"dead":0,"removed":1,"standby":0},"capacity_tpm_declared":0,
			"keys_without_limit":0,"capacity_tpm_current":0,"tpm_used_last_minute":0,"utilization":0,"target_tpm":0,"gap_tpm":0,"need_more_keys":false,
			"last_24h":{"added":2,"died":0,"avg_alive_seconds":0}}`, string(response.Data), "no key_stats table yet")

		createKeyStatsTable(t)
		// Each key's own vendor sees it; a third A key dies within the day.
		dead := f.addVendorChannels(t, f.vendorAToken, "single", "test-key-a3|us-east-1", "dead")[0]
		now := time.Now().UTC().Truncate(time.Second)
		activeAt := now.Add(-2 * time.Hour)
		insert := `INSERT INTO key_stats (channel_id, state, state_reason, active_at, ended_at, cooldown_until, cooldown_count,
			ramp_pct, last_min_tokens, requests, rate_limited, errors_total, input_tokens, output_tokens, cache_read_tokens,
			cache_write_tokens, list_cost_usd, last_used_at, at_ms) VALUES (?, ?, ?, ?, ?, ?, 2, 60, ?, 15230, 41, 12, 300, 400, 5, 6, 812.44, ?, ?)`
		require.NoError(t, model.DB.Exec(insert, a1, "active", "", activeAt, nil, nil, 1200, now, now.UnixMilli()).Error)
		require.NoError(t, model.DB.Exec(insert, dead, "dead", "auth_failed", activeAt, activeAt.Add(30*time.Minute), nil, 0, activeAt, now.UnixMilli()).Error)
		require.NoError(t, model.DB.Exec(insert, b1, "cooling", "rate_limited", activeAt, nil, now.Add(time.Minute), 999, now, now.UnixMilli()).Error)

		views, total := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, 3, total)
		assert.NotContains(t, views, b1)
		got := views[a1]
		assert.Equal(t, "active", got.PoolStatus)
		assert.Equal(t, int64(60), got.RampPercent)
		assert.Equal(t, int64(1200), got.TPMUsedLastMinute)
		assert.Equal(t, int64(15230), got.RequestsTotal)
		assert.Equal(t, int64(41), got.RateLimitedTotal)
		assert.Equal(t, int64(12), got.ErrorsTotal)
		assert.Equal(t, int64(300), got.InputTokensTotal)
		assert.Equal(t, int64(6), got.CacheWriteTokensTotal)
		assert.Equal(t, int64(2), got.CoolingCount)
		assert.InDelta(t, 812.44, got.UsdTotal, 1e-9)
		require.NotNil(t, got.ActivatedAt)
		assert.Equal(t, activeAt.Unix(), *got.ActivatedAt)
		require.NotNil(t, got.LastUsedAt)
		assert.Equal(t, now.Unix(), *got.LastUsedAt)
		assert.InDelta(t, 2*60*60, got.AliveSeconds, 5)
		assert.Nil(t, got.CoolingUntil)
		assert.Equal(t, "dead", views[dead].PoolStatus)
		assert.Equal(t, "auth_failed", views[dead].PoolReason)
		assert.Equal(t, int64(30*60), views[dead].AliveSeconds)
		assert.Equal(t, "removed", views[a2].PoolStatus, "a removed key reads removed whatever key_stats says")

		bViews, _ := f.listKeys(t, f.vendorBToken, "")
		assert.Equal(t, "cooling", bViews[b1].PoolStatus)
		require.NotNil(t, bViews[b1].CoolingUntil)
		_, total = f.listKeys(t, f.vendorAToken, "&pool_status=active")
		assert.Equal(t, 1, total)
		_, total = f.listKeys(t, f.vendorAToken, "&pool_status=pending")
		assert.Zero(t, total)

		recorder, response := f.call(t, http.MethodPut, "/api/pool/suppliers/"+strconv.Itoa(f.supplierA.Id), f.rootToken, `{"target_tpm":3000}`)
		require.True(t, response.Success, recorder.Body.String())
		_, response = f.call(t, http.MethodGet, "/api/supplier/summary", f.vendorAToken, "")
		require.True(t, response.Success)
		// a1 is the only active key: declared 5, current 5×60/100 = 3.
		assert.JSONEq(t, `{"keys":{"pending":0,"active":1,"cooling":0,"dead":1,"removed":1,"standby":0},"capacity_tpm_declared":5,
			"keys_without_limit":0,"capacity_tpm_current":3,"tpm_used_last_minute":1200,"utilization":400,"target_tpm":3000,"gap_tpm":2995,"need_more_keys":true,
			"last_24h":{"added":3,"died":1,"avg_alive_seconds":1800}}`, string(response.Data))
		_, response = f.call(t, http.MethodGet, "/api/supplier/summary", f.vendorBToken, "")
		assert.Contains(t, string(response.Data), `"cooling":1`)
		assert.Contains(t, string(response.Data), `"target_tpm":0`, "B sees only its own target")
	})

	t.Run("admins keep the original handlers for platform channels", func(t *testing.T) {
		recorder, response := f.call(t, http.MethodGet, "/api/channel/?p=1&page_size=50", f.adminToken, "")
		require.True(t, response.Success, recorder.Body.String())
		assert.Contains(t, string(response.Data), "platform.example", "admins still see base URLs")
		_, response = f.call(t, http.MethodPost, "/api/channel/status/batch", f.adminToken, `{"ids":[`+strconv.Itoa(f.platformID)+`],"status":2}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, f.platformID).Status)
		_, response = f.call(t, http.MethodPost, "/api/channel/status/batch", f.adminToken, `{"ids":[`+strconv.Itoa(f.platformID)+`],"status":1}`)
		require.True(t, response.Success)

		_, response = f.call(t, http.MethodPut, "/api/channel/", f.rootToken, `{"id":`+strconv.Itoa(b1)+`,"supplier_id":0,"declared_tpm":77,"base_url":"https://evil.example"}`)
		require.True(t, response.Success, response.Message)
		assert.NotContains(t, string(response.Data), "test-key")
		assert.NotContains(t, string(response.Data), common.PoolKeyPrefix)
		stored := loadChannel(t, b1)
		assert.Equal(t, f.supplierB.Id, stored.SupplierId, "an edit never moves ownership")
		assert.Equal(t, int64(77), stored.DeclaredTPM)
		assert.True(t, stored.BaseURL == nil || *stored.BaseURL == "")
		// Not even root replaces the credential of a supplier key.
		_, response = f.call(t, http.MethodPut, "/api/channel/", f.rootToken, `{"id":`+strconv.Itoa(b1)+`,"key":"test-key-b1-rotated|us-east-1"}`)
		assert.False(t, response.Success)
		assert.True(t, strings.HasPrefix(response.Message, "credential_immutable"), response.Message)
		assert.Equal(t, "test-key-b1|us-east-1", storedPlainKey(t, b1))

		// An admin without sensitive write may re-save the form unchanged; a
		// key is refused as for anyone.
		_, response = f.call(t, http.MethodPut, "/api/channel/", f.adminToken, `{"id":`+strconv.Itoa(b1)+
			`,"name":"renamed-by-admin","type":33,"key":"","settings":"{\"aws_key_type\":\"api_key\",\"aws_api_type\":\"mantle\"}"}`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, "renamed-by-admin", loadChannel(t, b1).Name)
		_, response = f.call(t, http.MethodPut, "/api/channel/", f.adminToken, `{"id":`+strconv.Itoa(b1)+`,"settings":"{\"aws_key_type\":\"api_key\"}"}`)
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "sensitive write", "other settings still need sensitive write")
		_, response = f.call(t, http.MethodPut, "/api/channel/", f.adminToken, `{"id":`+strconv.Itoa(b1)+`,"key":"test-key-admin|us-east-1"}`)
		assert.False(t, response.Success)
		assert.True(t, strings.HasPrefix(response.Message, "credential_immutable"), response.Message)
		assert.Equal(t, "test-key-b1|us-east-1", storedPlainKey(t, b1))

		recorder, response = f.call(t, http.MethodPost, "/api/channel/", f.rootToken,
			`{"mode":"single","channel":{"type":1,"key":"test-key-root","name":"root-made","models":"gpt-x","group":"default","supplier_id":0}}`)
		require.True(t, response.Success, recorder.Body.String())
		var created struct {
			ID int `json:"id"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &created))
		platform := loadChannel(t, created.ID)
		assert.Zero(t, platform.SupplierId, "supplier_id 0 makes a platform channel")
		assert.Equal(t, "test-key-root", platform.Key)

		recorder, response = f.call(t, http.MethodPost, "/api/channel/", f.rootToken,
			`{"mode":"single","channel":{"type":33,"key":"test-key-for-b|us-east-1","name":"for-b","models":"anything","supplier_id":`+strconv.Itoa(f.supplierB.Id)+`}}`)
		require.True(t, response.Success, recorder.Body.String())
		require.NoError(t, common.Unmarshal(response.Data, &created))
		assert.Equal(t, f.supplierB.Id, loadChannel(t, created.ID).SupplierId, "an admin may add a key for a supplier")
		_, response = f.call(t, http.MethodPost, "/api/channel/", f.rootToken,
			`{"mode":"single","channel":{"type":33,"key":"test-key-x|us-east-1","supplier_id":99999}}`)
		assert.False(t, response.Success)

		for _, path := range []string{"/api/channel/test/", "/api/channel/update_balance/", "/api/channel/fetch_models/"} {
			recorder, response = f.call(t, http.MethodGet, path+strconv.Itoa(b1), f.rootToken, "")
			assert.False(t, response.Success, path)
			assert.Contains(t, response.Message, "never used by New API", path)
		}
		_, response = f.call(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(b1), f.rootToken, "")
		assert.False(t, response.Success)
	})

	t.Run("relay never selects a supplier channel", func(t *testing.T) {
		// Even moved into a served group by an admin, the channel stays out.
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", b1).Updates(map[string]any{"group": "default", "status": 1}).Error)
		require.NoError(t, loadChannel(t, b1).UpdateAbilities(nil))
		for _, cached := range []bool{false, true} {
			common.MemoryCacheEnabled = cached
			model.InitChannelCache()
			for range 20 {
				channel, err := model.GetRandomSatisfiedChannel("default", "claude-x", 0, nil)
				require.NoError(t, err)
				require.NotNil(t, channel, "cache=%v", cached)
				assert.Equal(t, f.platformID, channel.Id, "cache=%v", cached)
			}
			channel, err := model.GetRandomSatisfiedChannel(model.VendorChannelGroup, "claude-x", 0, nil)
			require.NoError(t, err)
			assert.Nil(t, channel, "cache=%v", cached)
			assert.False(t, model.IsChannelEnabledForGroupModel("default", "claude-x", b1), "cache=%v", cached)

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			service.GetChannelConstraints(c).AddPin(dto.ChannelPin{ChannelId: b1, Source: dto.PinSourceToken, Rank: dto.PinRankToken, RetryMode: dto.PinRetrySingleAttempt})
			selected, _, selectErr := service.SelectChannelForRequest(c, "claude-x", &service.RetryParam{Ctx: c, TokenGroup: "default", ModelName: "claude-x"})
			assert.Nil(t, selected, "cache=%v", cached)
			require.NotNil(t, selectErr, "cache=%v", cached)
		}
		common.MemoryCacheEnabled = false
	})

	t.Run("a vendor reads the models a key may declare, by cloud type, names only", func(t *testing.T) {
		disabled := model.PoolModelMap{Model: "claude-off", CloudType: "aws", UpstreamModel: "us.anthropic.claude-off", Enabled: true}
		require.NoError(t, model.DB.Create(&disabled).Error)
		require.NoError(t, model.DB.Model(&disabled).Update("enabled", false).Error)
		regional := model.PoolModelMap{Model: "claude-x", CloudType: "aws", Region: "eu-west-1", UpstreamModel: "eu.anthropic.claude-x", Enabled: true}
		require.NoError(t, model.DB.Create(&regional).Error)
		t.Cleanup(func() {
			require.NoError(t, model.DB.Delete(&model.PoolModelMap{}, []int{disabled.Id, regional.Id}).Error)
		})

		recorder, response := f.call(t, http.MethodGet, "/api/supplier/models", f.vendorAToken, "")
		require.True(t, response.Success, recorder.Body.String())
		assert.JSONEq(t, `{"aws":["claude-x","claude-y"],"azure":["gpt-z"]}`, string(response.Data),
			"enabled rows only, a model once whatever its regions")
		assert.NotContains(t, recorder.Body.String(), "anthropic.claude", "the upstream model is not sent")

		_, other := f.call(t, http.MethodGet, "/api/supplier/models", f.vendorBToken, "")
		assert.JSONEq(t, string(response.Data), string(other.Data), "the same for every vendor")
	})

	t.Run("pool admin manages suppliers and the model map", func(t *testing.T) {
		_, response := f.call(t, http.MethodPost, "/api/pool/suppliers", f.rootToken, `{"code":"supplier-c","name":"C","target_tpm":10}`)
		require.True(t, response.Success, response.Message)
		_, response = f.call(t, http.MethodPost, "/api/pool/suppliers", f.rootToken, `{"code":"supplier-c"}`)
		assert.False(t, response.Success)
		_, response = f.call(t, http.MethodPost, "/api/pool/suppliers", f.rootToken, `{"code":"Bad Code"}`)
		assert.False(t, response.Success)
		_, response = f.call(t, http.MethodGet, "/api/pool/suppliers", f.adminToken, "")
		require.True(t, response.Success)
		assert.Contains(t, string(response.Data), `"code":"internal"`)
		assert.Contains(t, string(response.Data), `"code":"supplier-c"`)

		recorder, response := f.call(t, http.MethodPost, "/api/pool/model_map", f.rootToken, `{"model":"claude-z","cloud_type":"azure","upstream_model":"claude-z-deploy"}`)
		require.True(t, response.Success, recorder.Body.String())
		var entry model.PoolModelMap
		require.NoError(t, common.Unmarshal(response.Data, &entry))
		assert.True(t, entry.Enabled)
		_, response = f.call(t, http.MethodPost, "/api/pool/model_map", f.rootToken, `{"model":"claude-z","cloud_type":"azure","upstream_model":"again"}`)
		assert.False(t, response.Success)
		_, response = f.call(t, http.MethodPost, "/api/pool/model_map", f.rootToken, `{"model":"claude-z","cloud_type":"some-cloud","upstream_model":"x"}`)
		assert.False(t, response.Success)
		_, response = f.call(t, http.MethodPut, "/api/pool/model_map/"+strconv.Itoa(entry.Id), f.rootToken, `{"enabled":false}`)
		require.True(t, response.Success)
		_, response = f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken,
			`{"mode":"single","channel":{"type":3,"key":"test-key-az2","models":"claude-z","settings":"{\"azure_resource\":\"res-2\"}"}}`)
		assert.False(t, response.Success, "a disabled mapping admits no key")
		_, response = f.call(t, http.MethodDelete, "/api/pool/model_map/"+strconv.Itoa(entry.Id), f.rootToken, "")
		require.True(t, response.Success)
		_, response = f.call(t, http.MethodGet, "/api/pool/model_map", f.adminToken, "")
		assert.NotContains(t, string(response.Data), "claude-z")
	})

	t.Run("vendor grant survives a root edit and admits no admin permission", func(t *testing.T) {
		require.NoError(t, authz.ClearAdminOnlyPermissionsInTx(model.DB, f.vendorA.Id))
		require.NoError(t, authz.SetCommonUserPermissionsInTx(model.DB, f.vendorA.Id, authz.PermissionsMap{
			authz.ResourceChannel: {authz.ActionRead: true, authz.ActionSecretView: true},
		}))
		require.NoError(t, authz.ReloadPolicy())
		assert.True(t, authz.IsVendor(f.vendorA.Id, common.RoleCommonUser))
		assert.False(t, authz.Can(f.vendorA.Id, common.RoleCommonUser, authz.ChannelRead))
		assert.False(t, authz.Can(f.vendorA.Id, common.RoleCommonUser, authz.ChannelSecretView))
		assert.False(t, authz.IsVendor(f.plain.Id, common.RoleCommonUser))
		assert.False(t, authz.Can(f.plain.Id, common.RoleCommonUser, authz.VendorChannelManage))

		require.NoError(t, authz.SetCommonUserPermissionsInTx(model.DB, f.vendorA.Id, authz.PermissionsMap{
			authz.ResourceVendorChannel: {authz.ActionManage: false},
		}))
		require.NoError(t, authz.ReloadPolicy())
		assert.False(t, authz.IsVendor(f.vendorA.Id, common.RoleCommonUser))
		recorder, _ := f.call(t, http.MethodGet, "/api/channel/", f.vendorAToken, "")
		assert.Equal(t, http.StatusForbidden, recorder.Code, "a revoked vendor loses access")
	})
}

// resetVendorTestDatabase empties the PostgreSQL test database of
// TEST_CHANNEL_SQL_DSN so every test starts from a fresh migration, as the
// SQLite runs do with a new file. It only ever touches that test database.
// TestVendorSingleChannelStatus covers POST /api/channel/:id/status for a
// vendor: the single-channel form of the batch status route, answered in the
// admin route's shape (data says whether the status changed).
func TestVendorSingleChannelStatus(t *testing.T) {
	f := setupVendorChannelTest(t)
	aIDs := f.addVendorChannels(t, f.vendorAToken, "batch", "test-key-a1|us-east-1\n\ntest-key-a2|us-east-1", "shared")
	require.Len(t, aIDs, 2)
	bIDs := f.addVendorChannels(t, f.vendorBToken, "single", "test-key-b1|us-east-1", "shared")
	require.Len(t, bIDs, 1)
	a1, a2, b1 := aIDs[0], aIDs[1], bIDs[0]
	statusPath := func(id int) string { return "/api/channel/" + strconv.Itoa(id) + "/status" }

	t.Run("a vendor disables and enables its own key and bumps pool_rev", func(t *testing.T) {
		before := poolRevOf(t, a1)
		recorder, response := f.call(t, http.MethodPost, statusPath(a1), f.vendorAToken, `{"status":2}`)
		require.True(t, response.Success, recorder.Body.String())
		assert.Equal(t, "true", string(response.Data))
		assertNoVendorKey(t, recorder.Body.String())
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, a1).Status)
		disabledRev := poolRevOf(t, a1)
		assert.Greater(t, disabledRev, before)

		_, response = f.call(t, http.MethodPost, statusPath(a1), f.vendorAToken, `{"status":2}`)
		require.True(t, response.Success)
		assert.Equal(t, "false", string(response.Data), "an unchanged status reports no change")
		assert.Equal(t, disabledRev, poolRevOf(t, a1))

		_, response = f.call(t, http.MethodPost, statusPath(a1), f.vendorAToken, `{"status":1}`)
		require.True(t, response.Success)
		assert.Equal(t, "true", string(response.Data))
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a1).Status)
		assert.Greater(t, poolRevOf(t, a1), disabledRev)
	})

	t.Run("another supplier's, a platform and a missing channel all read as missing", func(t *testing.T) {
		for _, id := range []int{b1, f.platformID, 999999} {
			var before *model.Channel
			if id != 999999 {
				before = loadChannel(t, id)
			}
			recorder, response := f.call(t, http.MethodPost, statusPath(id), f.vendorAToken, `{"status":2}`)
			assert.Equal(t, http.StatusOK, recorder.Code)
			assert.False(t, response.Success, "id %d", id)
			assert.Equal(t, "record not found", response.Message, "id %d", id)
			assertNoVendorKey(t, recorder.Body.String())
			if before != nil {
				after := loadChannel(t, id)
				assert.Equal(t, before.Status, after.Status, "id %d", id)
				assert.Equal(t, before.PoolRev, after.PoolRev, "id %d", id)
			}
		}
		_, response := f.call(t, http.MethodPost, statusPath(a1), f.vendorBToken, `{"status":2}`)
		assert.False(t, response.Success)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a1).Status)
	})

	t.Run("only status 1 or 2 and a numeric positive id are accepted", func(t *testing.T) {
		for _, body := range []string{`{"status":0}`, `{"status":3}`, `{}`, `not json`} {
			_, response := f.call(t, http.MethodPost, statusPath(a1), f.vendorAToken, body)
			assert.False(t, response.Success, body)
			assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a1).Status, body)
		}
		for _, id := range []string{"abc", "0", "-1"} {
			_, response := f.call(t, http.MethodPost, "/api/channel/"+id+"/status", f.vendorAToken, `{"status":2}`)
			assert.False(t, response.Success, id)
		}
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a1).Status)
	})

	t.Run("a removed key is not re-enabled", func(t *testing.T) {
		_, response := f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(a2), f.vendorAToken, "")
		require.True(t, response.Success, response.Message)
		stored := loadChannel(t, a2)
		require.Positive(t, stored.PoolRemovedAt)
		require.Equal(t, common.ChannelStatusManuallyDisabled, stored.Status)

		_, response = f.call(t, http.MethodPost, statusPath(a2), f.vendorAToken, `{"status":1}`)
		require.True(t, response.Success)
		assert.Equal(t, "false", string(response.Data))
		after := loadChannel(t, a2)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, after.Status)
		assert.Equal(t, stored.PoolRev, after.PoolRev)
	})

	t.Run("an access token with only the vendor scope may call it", func(t *testing.T) {
		newPAT := func(scope string) string {
			suffix, err := common.GenerateRandomCharsKey(43)
			require.NoError(t, err)
			raw := model.AccessTokenPrefix + suffix
			token := model.UserAccessToken{Name: scope, TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
			require.NoError(t, token.SetScopes([]string{scope}))
			require.NoError(t, model.CreateUserAccessToken(f.vendorA.Id, &token, service.AccessTokenMaxPerUser))
			return raw
		}
		vendorPAT := newPAT(service.AccessTokenScopeOf(authz.VendorChannelManage))
		recorder, response := f.call(t, http.MethodPost, statusPath(a1), vendorPAT, `{"status":2}`)
		require.True(t, response.Success, recorder.Body.String())
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, a1).Status)
		_, response = f.call(t, http.MethodPost, statusPath(a1), vendorPAT, `{"status":1}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a1).Status)

		recorder, _ = f.call(t, http.MethodPost, statusPath(a1), newPAT("profile:read"), `{"status":2}`)
		assert.Equal(t, http.StatusForbidden, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "ACCESS_TOKEN_SCOPE_DENIED")
		recorder, _ = f.call(t, http.MethodPost, statusPath(a1), f.plainToken, `{"status":2}`)
		assert.Equal(t, http.StatusForbidden, recorder.Code, "a common user without the grant")
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a1).Status)
	})

	t.Run("admins keep the original handler", func(t *testing.T) {
		_, response := f.call(t, http.MethodPost, statusPath(f.platformID), f.adminToken, `{"status":2}`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, "true", string(response.Data))
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, f.platformID).Status)
		_, response = f.call(t, http.MethodPost, statusPath(f.platformID), f.adminToken, `{"status":1}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, f.platformID).Status)

		// Not confined to one supplier: an admin reaches any supplier's key.
		_, response = f.call(t, http.MethodPost, statusPath(b1), f.adminToken, `{"status":2}`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, b1).Status)
		_, response = f.call(t, http.MethodPost, statusPath(b1), f.adminToken, `{"status":1}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, b1).Status)
	})
}

func resetVendorTestDatabase(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_CHANNEL_SQL_DSN")
	if !strings.HasPrefix(dsn, "postgres") {
		return
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer sqlDB.Close()
	require.NoError(t, db.Exec("DROP SCHEMA public CASCADE").Error)
	require.NoError(t, db.Exec("CREATE SCHEMA public").Error)
}
