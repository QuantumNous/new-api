package controller

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type tokenAPIResponse struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type tokenPageResponse struct {
	Items []tokenResponseItem `json:"items"`
}

type tokenResponseItem struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Key      string `json:"key"`
	Status   int    `json:"status"`
	Username string `json:"username"`
}

type tokenKeyResponse struct {
	Key string `json:"key"`
}

type sqliteColumnInfo struct {
	Name string `gorm:"column:name"`
	Type string `gorm:"column:type"`
}

type legacyToken struct {
	Id                 int    `gorm:"primaryKey"`
	UserId             int    `gorm:"index"`
	Key                string `gorm:"column:key;type:char(48);uniqueIndex"`
	Status             int    `gorm:"default:1"`
	Name               string `gorm:"index"`
	CreatedTime        int64  `gorm:"bigint"`
	AccessedTime       int64  `gorm:"bigint"`
	ExpiredTime        int64  `gorm:"bigint;default:-1"`
	RemainQuota        int    `gorm:"default:0"`
	UnlimitedQuota     bool
	ModelLimitsEnabled bool
	ModelLimits        string  `gorm:"type:text"`
	AllowIps           *string `gorm:"default:''"`
	UsedQuota          int     `gorm:"default:0"`
	Group              string  `gorm:"column:group;default:''"`
	CrossGroupRetry    bool
	DeletedAt          gorm.DeletedAt `gorm:"index"`
}

func (legacyToken) TableName() string {
	return "tokens"
}

func openTokenControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	gin.SetMode(gin.TestMode)
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	model.DB = db
	model.LOG_DB = db

	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})

	return db
}

func migrateTokenControllerTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()

	if err := db.AutoMigrate(&model.Token{}); err != nil {
		t.Fatalf("failed to migrate token table: %v", err)
	}
}

func setupTokenControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db := openTokenControllerTestDB(t)
	migrateTokenControllerTestDB(t, db)
	return db
}

func openTokenControllerExternalDB(t *testing.T, dialect string, dsn string) (*gorm.DB, *bool) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	common.RedisEnabled = false

	var (
		db     *gorm.DB
		dbType common.DatabaseType
		err    error
	)
	switch dialect {
	case "mysql":
		dbType = common.DatabaseTypeMySQL
		db, err = gorm.Open(mysql.Open(dsn), &gorm.Config{})
	case "postgres":
		dbType = common.DatabaseTypePostgreSQL
		db, err = gorm.Open(postgres.Open(dsn), &gorm.Config{})
	default:
		t.Fatalf("unsupported dialect %q", dialect)
	}
	common.SetDatabaseTypes(dbType, dbType)
	if err != nil {
		t.Fatalf("failed to open %s db: %v", dialect, err)
	}

	model.DB = db
	model.LOG_DB = db

	if db.Migrator().HasTable("tokens") {
		t.Skipf("refusing to run %s migration compatibility test against external database because tokens table already exists", dialect)
	}

	managedTokensTable := new(bool)

	t.Cleanup(func() {
		if *managedTokensTable && db.Migrator().HasTable("tokens") {
			_ = db.Migrator().DropTable("tokens")
		}
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})

	return db, managedTokensTable
}

func seedToken(t *testing.T, db *gorm.DB, userID int, name string, rawKey string) *model.Token {
	t.Helper()

	token := &model.Token{
		UserId:         userID,
		Name:           name,
		Key:            rawKey,
		Status:         common.TokenStatusEnabled,
		CreatedTime:    1,
		AccessedTime:   1,
		ExpiredTime:    -1,
		RemainQuota:    100,
		UnlimitedQuota: true,
		Group:          "default",
	}
	if err := db.Create(token).Error; err != nil {
		t.Fatalf("failed to create token: %v", err)
	}
	return token
}

func newAuthenticatedContext(t *testing.T, method string, target string, body any, userID int) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()

	var requestBody *bytes.Reader
	if body != nil {
		payload, err := common.Marshal(body)
		if err != nil {
			t.Fatalf("failed to marshal request body: %v", err)
		}
		requestBody = bytes.NewReader(payload)
	} else {
		requestBody = bytes.NewReader(nil)
	}

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(method, target, requestBody)
	if body != nil {
		ctx.Request.Header.Set("Content-Type", "application/json")
	}
	ctx.Set("id", userID)
	return ctx, recorder
}

func decodeAPIResponse(t *testing.T, recorder *httptest.ResponseRecorder) tokenAPIResponse {
	t.Helper()

	var response tokenAPIResponse
	if err := common.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to decode api response: %v", err)
	}
	return response
}

func getSQLiteColumnType(t *testing.T, db *gorm.DB, tableName string, columnName string) string {
	t.Helper()

	var columns []sqliteColumnInfo
	if err := db.Raw("PRAGMA table_info(" + tableName + ")").Scan(&columns).Error; err != nil {
		t.Fatalf("failed to inspect %s schema: %v", tableName, err)
	}

	for _, column := range columns {
		if column.Name == columnName {
			return strings.ToLower(column.Type)
		}
	}

	t.Fatalf("column %s not found in %s schema", columnName, tableName)
	return ""
}

func tableHasColumn(t *testing.T, db *gorm.DB, dialect string, tableName string, columnName string) bool {
	t.Helper()

	switch dialect {
	case "sqlite":
		var columns []sqliteColumnInfo
		require.NoError(t, db.Raw("PRAGMA table_info("+tableName+")").Scan(&columns).Error)
		for _, column := range columns {
			if column.Name == columnName {
				return true
			}
		}
		return false
	case "mysql":
		var count int64
		require.NoError(t, db.Raw(`SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&count).Error)
		return count > 0
	case "postgres":
		var count int64
		require.NoError(t, db.Raw(`SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&count).Error)
		return count > 0
	default:
		t.Fatalf("unsupported dialect %q", dialect)
		return false
	}
}

func getTokenKeyColumnType(t *testing.T, db *gorm.DB, dialect string) string {
	t.Helper()

	switch dialect {
	case "sqlite":
		return getSQLiteColumnType(t, db, "tokens", "key")
	case "mysql":
		var columnType string
		if err := db.Raw(`SELECT COLUMN_TYPE FROM information_schema.columns
			WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
			"tokens", "key").Scan(&columnType).Error; err != nil {
			t.Fatalf("failed to inspect mysql token key column: %v", err)
		}
		return strings.ToLower(columnType)
	case "postgres":
		var dataType string
		var maxLength sql.NullInt64
		if err := db.Raw(`SELECT data_type, character_maximum_length
			FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?`,
			"tokens", "key").Row().Scan(&dataType, &maxLength); err != nil {
			t.Fatalf("failed to inspect postgres token key column: %v", err)
		}
		switch strings.ToLower(dataType) {
		case "character varying":
			return fmt.Sprintf("varchar(%d)", maxLength.Int64)
		case "character":
			return fmt.Sprintf("char(%d)", maxLength.Int64)
		default:
			if maxLength.Valid {
				return fmt.Sprintf("%s(%d)", strings.ToLower(dataType), maxLength.Int64)
			}
			return strings.ToLower(dataType)
		}
	default:
		t.Fatalf("unsupported dialect %q", dialect)
		return ""
	}
}

func getTokenAutoGroupsColumnType(t *testing.T, db *gorm.DB, dialect string) string {
	t.Helper()

	switch dialect {
	case "sqlite":
		return getSQLiteColumnType(t, db, "tokens", "auto_groups")
	case "mysql":
		var columnType string
		if err := db.Raw(`SELECT DATA_TYPE FROM information_schema.columns
			WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
			"tokens", "auto_groups").Scan(&columnType).Error; err != nil {
			t.Fatalf("failed to inspect mysql token auto_groups column: %v", err)
		}
		return strings.ToLower(columnType)
	case "postgres":
		var dataType string
		if err := db.Raw(`SELECT data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?`,
			"tokens", "auto_groups").Scan(&dataType).Error; err != nil {
			t.Fatalf("failed to inspect postgres token auto_groups column: %v", err)
		}
		return strings.ToLower(dataType)
	default:
		t.Fatalf("unsupported dialect %q", dialect)
		return ""
	}
}

func runTokenMigrationCompatibilityTest(t *testing.T, db *gorm.DB, dialect string, managedTokensTable *bool) {
	t.Helper()

	legacyKey := strings.Repeat("a", 48)
	longKey := strings.Repeat("b", 64)

	if err := db.AutoMigrate(&legacyToken{}); err != nil {
		t.Fatalf("failed to create legacy token schema: %v", err)
	}
	if managedTokensTable != nil {
		*managedTokensTable = true
	}
	if err := db.Create(&legacyToken{
		UserId:             7,
		Key:                legacyKey,
		Status:             common.TokenStatusEnabled,
		Name:               "legacy-token",
		CreatedTime:        1,
		AccessedTime:       1,
		ExpiredTime:        -1,
		RemainQuota:        100,
		UnlimitedQuota:     true,
		ModelLimitsEnabled: false,
		ModelLimits:        "",
		AllowIps:           common.GetPointer(""),
		UsedQuota:          0,
		Group:              "default",
		CrossGroupRetry:    false,
	}).Error; err != nil {
		t.Fatalf("failed to seed legacy token row: %v", err)
	}

	if got := getTokenKeyColumnType(t, db, dialect); got != "char(48)" {
		t.Fatalf("expected legacy key column type char(48), got %q", got)
	}

	migrateTokenControllerTestDB(t, db)

	if got := getTokenKeyColumnType(t, db, dialect); got != "varchar(128)" {
		t.Fatalf("expected migrated key column type varchar(128), got %q", got)
	}
	if !db.Migrator().HasColumn(&model.Token{}, "auto_groups") {
		t.Fatal("expected migration to add auto_groups column")
	}
	if got := getTokenAutoGroupsColumnType(t, db, dialect); got != "text" {
		t.Fatalf("expected migrated auto_groups column type text, got %q", got)
	}
	assert.False(t, tableHasColumn(t, db, dialect, "tokens", "username"), "read-only join field must not add a username column")

	var migratedToken model.Token
	if err := db.First(&migratedToken, "name = ?", "legacy-token").Error; err != nil {
		t.Fatalf("failed to load migrated token row: %v", err)
	}
	if migratedToken.Key != legacyKey {
		t.Fatalf("expected migrated token key %q, got %q", legacyKey, migratedToken.Key)
	}
	if migratedToken.Name != "legacy-token" {
		t.Fatalf("expected migrated token name to be preserved, got %q", migratedToken.Name)
	}
	if migratedToken.AutoGroups != "" {
		t.Fatalf("expected legacy token to inherit global Auto groups, got %q", migratedToken.AutoGroups)
	}
	require.True(t, db.Migrator().HasColumn(&model.Token{}, "allow_user_quota_query"))
	assert.False(t, migratedToken.AllowUserQuotaQuery, "tokens created before the upgrade keep user quota queries off")

	inserted := model.Token{
		UserId:             8,
		Name:               "long-token",
		Key:                longKey,
		Status:             common.TokenStatusEnabled,
		CreatedTime:        1,
		AccessedTime:       1,
		ExpiredTime:        -1,
		RemainQuota:        200,
		UnlimitedQuota:     true,
		ModelLimitsEnabled: false,
		ModelLimits:        "",
		AllowIps:           common.GetPointer(""),
		UsedQuota:          0,
		Group:              "default",
		CrossGroupRetry:    false,
	}
	if err := db.Create(&inserted).Error; err != nil {
		t.Fatalf("failed to insert long token after migration: %v", err)
	}

	var fetched model.Token
	if err := db.First(&fetched, "id = ?", inserted.Id).Error; err != nil {
		t.Fatalf("failed to fetch long token after migration: %v", err)
	}
	if fetched.Key != longKey {
		t.Fatalf("expected long token key %q, got %q", longKey, fetched.Key)
	}
}

func TestTokenAutoMigrateUsesVarchar128KeyColumn(t *testing.T) {
	db := setupTokenControllerTestDB(t)

	if got := getTokenKeyColumnType(t, db, "sqlite"); got != "varchar(128)" {
		t.Fatalf("expected key column type varchar(128), got %q", got)
	}
	if got := getSQLiteColumnType(t, db, "tokens", "auto_groups"); got != "text" {
		t.Fatalf("expected auto_groups column type text, got %q", got)
	}
	assert.False(t, tableHasColumn(t, db, "sqlite", "tokens", "username"), "read-only join field must not add a username column")
}

func TestTokenMigrationFromChar48ToVarchar128(t *testing.T) {
	db := openTokenControllerTestDB(t)
	runTokenMigrationCompatibilityTest(t, db, "sqlite", nil)
}

func TestTokenMigrationFromChar48ToVarchar128MySQL(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set TEST_MYSQL_DSN to run mysql migration compatibility test")
	}

	db, managedTokensTable := openTokenControllerExternalDB(t, "mysql", dsn)
	runTokenMigrationCompatibilityTest(t, db, "mysql", managedTokensTable)
}

func TestTokenMigrationFromChar48ToVarchar128Postgres(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TEST_POSTGRES_DSN to run postgres migration compatibility test")
	}

	db, managedTokensTable := openTokenControllerExternalDB(t, "postgres", dsn)
	runTokenMigrationCompatibilityTest(t, db, "postgres", managedTokensTable)
}

func TestGetAllTokensMasksKeyInResponse(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	token := seedToken(t, db, 1, "list-token", "abcd1234efgh5678")
	seedToken(t, db, 2, "other-user-token", "zzzz1234yyyy5678")

	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/token/?p=1&size=10", nil, 1)
	GetAllTokens(ctx)

	response := decodeAPIResponse(t, recorder)
	if !response.Success {
		t.Fatalf("expected success response, got message: %s", response.Message)
	}

	var page tokenPageResponse
	if err := common.Unmarshal(response.Data, &page); err != nil {
		t.Fatalf("failed to decode token page response: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("expected exactly one token, got %d", len(page.Items))
	}
	if page.Items[0].Key != token.GetMaskedKey() {
		t.Fatalf("expected masked key %q, got %q", token.GetMaskedKey(), page.Items[0].Key)
	}
	if strings.Contains(recorder.Body.String(), token.Key) {
		t.Fatalf("list response leaked raw token key: %s", recorder.Body.String())
	}
}

func TestSearchTokensMasksKeyInResponse(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	token := seedToken(t, db, 1, "searchable-token", "ijkl1234mnop5678")

	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/token/search?keyword=searchable-token&p=1&size=10", nil, 1)
	SearchTokens(ctx)

	response := decodeAPIResponse(t, recorder)
	if !response.Success {
		t.Fatalf("expected success response, got message: %s", response.Message)
	}

	var page tokenPageResponse
	if err := common.Unmarshal(response.Data, &page); err != nil {
		t.Fatalf("failed to decode search response: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("expected exactly one search result, got %d", len(page.Items))
	}
	if page.Items[0].Key != token.GetMaskedKey() {
		t.Fatalf("expected masked search key %q, got %q", token.GetMaskedKey(), page.Items[0].Key)
	}
	if strings.Contains(recorder.Body.String(), token.Key) {
		t.Fatalf("search response leaked raw token key: %s", recorder.Body.String())
	}
}

func TestGetTokenMasksKeyInResponse(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	token := seedToken(t, db, 1, "detail-token", "qrst1234uvwx5678")

	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/token/"+strconv.Itoa(token.Id), nil, 1)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(token.Id)}}
	GetToken(ctx)

	response := decodeAPIResponse(t, recorder)
	if !response.Success {
		t.Fatalf("expected success response, got message: %s", response.Message)
	}

	var detail tokenResponseItem
	if err := common.Unmarshal(response.Data, &detail); err != nil {
		t.Fatalf("failed to decode token detail response: %v", err)
	}
	if detail.Key != token.GetMaskedKey() {
		t.Fatalf("expected masked detail key %q, got %q", token.GetMaskedKey(), detail.Key)
	}
	if strings.Contains(recorder.Body.String(), token.Key) {
		t.Fatalf("detail response leaked raw token key: %s", recorder.Body.String())
	}
}

func TestUpdateTokenMasksKeyInResponse(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	token := seedToken(t, db, 1, "editable-token", "yzab1234cdef5678")

	body := map[string]any{
		"id":                   token.Id,
		"name":                 "updated-token",
		"expired_time":         -1,
		"remain_quota":         100,
		"unlimited_quota":      true,
		"model_limits_enabled": false,
		"model_limits":         "",
		"group":                "default",
		"cross_group_retry":    false,
	}

	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/token/", body, 1)
	UpdateToken(ctx)

	response := decodeAPIResponse(t, recorder)
	if !response.Success {
		t.Fatalf("expected success response, got message: %s", response.Message)
	}

	var detail tokenResponseItem
	if err := common.Unmarshal(response.Data, &detail); err != nil {
		t.Fatalf("failed to decode token update response: %v", err)
	}
	if detail.Key != token.GetMaskedKey() {
		t.Fatalf("expected masked update key %q, got %q", token.GetMaskedKey(), detail.Key)
	}
	if strings.Contains(recorder.Body.String(), token.Key) {
		t.Fatalf("update response leaked raw token key: %s", recorder.Body.String())
	}
}

func TestGetTokenKeyRequiresOwnershipAndReturnsFullKey(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	token := seedToken(t, db, 1, "owned-token", "owner1234token5678")

	authorizedCtx, authorizedRecorder := newAuthenticatedContext(t, http.MethodPost, "/api/token/"+strconv.Itoa(token.Id)+"/key", nil, 1)
	authorizedCtx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(token.Id)}}
	GetTokenKey(authorizedCtx)

	authorizedResponse := decodeAPIResponse(t, authorizedRecorder)
	if !authorizedResponse.Success {
		t.Fatalf("expected authorized key fetch to succeed, got message: %s", authorizedResponse.Message)
	}

	var keyData tokenKeyResponse
	if err := common.Unmarshal(authorizedResponse.Data, &keyData); err != nil {
		t.Fatalf("failed to decode token key response: %v", err)
	}
	if keyData.Key != token.GetFullKey() {
		t.Fatalf("expected full key %q, got %q", token.GetFullKey(), keyData.Key)
	}

	unauthorizedCtx, unauthorizedRecorder := newAuthenticatedContext(t, http.MethodPost, "/api/token/"+strconv.Itoa(token.Id)+"/key", nil, 2)
	unauthorizedCtx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(token.Id)}}
	GetTokenKey(unauthorizedCtx)

	unauthorizedResponse := decodeAPIResponse(t, unauthorizedRecorder)
	if unauthorizedResponse.Success {
		t.Fatalf("expected unauthorized key fetch to fail")
	}
	if strings.Contains(unauthorizedRecorder.Body.String(), token.Key) {
		t.Fatalf("unauthorized key response leaked raw token key: %s", unauthorizedRecorder.Body.String())
	}
}

func TestTokenAllowUserQuotaQueryOnCreateAndUpdate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target string
		stored *bool // nil creates the token through the API
		field  any   // nil omits allow_user_quota_query from the request
		want   bool
	}{
		{name: "create without the field turns it on", target: "/api/token/", want: true},
		{name: "create with false keeps it off", target: "/api/token/", field: false},
		{name: "update without the field keeps it on", target: "/api/token/", stored: common.GetPointer(true), want: true},
		{name: "update without the field keeps it off", target: "/api/token/", stored: common.GetPointer(false)},
		{name: "update turns it off", target: "/api/token/", stored: common.GetPointer(true), field: false},
		{name: "update turns it on", target: "/api/token/", stored: common.GetPointer(false), field: true, want: true},
		{name: "status update leaves it alone", target: "/api/token/?status_only=true", stored: common.GetPointer(true), field: false, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTokenControllerTestDB(t)
			body := map[string]any{"name": "quota-query", "expired_time": -1, "unlimited_quota": true, "status": common.TokenStatusEnabled}
			if tc.field != nil {
				body["allow_user_quota_query"] = tc.field
			}
			var recorder *httptest.ResponseRecorder
			if tc.stored == nil {
				var ctx *gin.Context
				ctx, recorder = newAuthenticatedContext(t, http.MethodPost, tc.target, body, 1)
				AddToken(ctx)
			} else {
				token := seedToken(t, db, 1, "quota-query", "quota-query-key")
				require.NoError(t, db.Model(token).Update("allow_user_quota_query", *tc.stored).Error)
				body["id"] = token.Id
				var ctx *gin.Context
				ctx, recorder = newAuthenticatedContext(t, http.MethodPut, tc.target, body, 1)
				UpdateToken(ctx)
			}
			response := decodeAPIResponse(t, recorder)
			require.True(t, response.Success, response.Message)

			var saved model.Token
			require.NoError(t, db.Where("name = ?", "quota-query").First(&saved).Error)
			assert.Equal(t, tc.want, saved.AllowUserQuotaQuery)
			if tc.stored != nil {
				var returned struct {
					AllowUserQuotaQuery bool `json:"allow_user_quota_query"`
				}
				require.NoError(t, common.Unmarshal(response.Data, &returned))
				assert.Equal(t, tc.want, returned.AllowUserQuotaQuery)
			}
		})
	}
}

func TestGetTokenUsageFollowsTheUserQuotaSwitchAndIPWhitelist(t *testing.T) {
	for _, tc := range []struct {
		name          string
		allow         bool
		expired       bool
		allowIps      string
		remoteAddr    string
		wantStatus    int
		wantUserQuota bool
	}{
		{name: "switch off", remoteAddr: "203.0.113.7:4321", wantStatus: http.StatusOK},
		{name: "switch on without IP whitelist", allow: true, remoteAddr: "203.0.113.7:4321", wantStatus: http.StatusOK, wantUserQuota: true},
		{name: "switch on with matching IP whitelist", allow: true, allowIps: "198.51.100.1\n203.0.113.0/24", remoteAddr: "203.0.113.7:4321", wantStatus: http.StatusOK, wantUserQuota: true},
		{name: "expired key with the switch on", allow: true, expired: true, remoteAddr: "203.0.113.7:4321", wantStatus: http.StatusOK, wantUserQuota: true},
		{name: "switch on from an IP outside the whitelist", allow: true, allowIps: "198.51.100.1", remoteAddr: "203.0.113.7:4321", wantStatus: http.StatusForbidden},
		{name: "switch off from an IP outside the whitelist", allowIps: "198.51.100.1", remoteAddr: "203.0.113.7:4321", wantStatus: http.StatusForbidden},
		{name: "unresolved client IP with a whitelist", allow: true, allowIps: "203.0.113.0/24", remoteAddr: "unresolved", wantStatus: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTokenControllerTestDB(t)
			require.NoError(t, db.AutoMigrate(&model.User{}))
			// Initialize production column quoting for the token key lookup.
			t.Setenv("LOG_SQL_DSN", "")
			require.NoError(t, model.InitLogDB())
			user := &model.User{Username: "quota-owner", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", Quota: 12345, UsedQuota: 678, AuthVersion: 1, AffCode: "quota-owner"}
			require.NoError(t, db.Create(user).Error)
			token := seedToken(t, db, user.Id, "usage-token", "usagekey1234")
			updates := map[string]any{"allow_user_quota_query": tc.allow, "allow_ips": tc.allowIps, "used_quota": 30}
			if tc.expired {
				updates["status"], updates["expired_time"] = common.TokenStatusExpired, 1
			}
			require.NoError(t, db.Model(token).Updates(updates).Error)

			router := gin.New()
			router.GET("/api/usage/token/", middleware.TokenAuthReadOnly(), GetTokenUsage)
			request := httptest.NewRequest(http.MethodGet, "/api/usage/token/", nil)
			request.Header.Set("Authorization", "Bearer sk-usagekey1234")
			request.RemoteAddr = tc.remoteAddr
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			require.Equal(t, tc.wantStatus, recorder.Code, recorder.Body.String())
			if tc.wantStatus != http.StatusOK {
				assert.NotContains(t, recorder.Body.String(), "total_available")
				return
			}
			var response struct {
				Code bool                       `json:"code"`
				Data map[string]json.RawMessage `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Code, recorder.Body.String())
			fields := []string{"expires_at", "model_limits", "model_limits_enabled", "name", "object", "total_available", "total_granted", "total_used", "unlimited_quota"}
			if tc.wantUserQuota {
				fields = append(fields, "user_quota")
			}
			assert.Equal(t, fields, slices.Sorted(maps.Keys(response.Data)))
			assert.JSONEq(t, `100`, string(response.Data["total_available"]))
			assert.JSONEq(t, `30`, string(response.Data["total_used"]))
			if tc.wantUserQuota {
				assert.JSONEq(t, `{"total_available":12345,"total_used":678}`, string(response.Data["user_quota"]))
			}
		})
	}
}

func TestAPITokenAuditDatabaseMatrix(t *testing.T) {
	for _, database := range []struct {
		name, env string
		typ       common.DatabaseType
	}{
		{"sqlite", "", common.DatabaseTypeSQLite},
		{"mysql", "AUDIT_MYSQL_DSN", common.DatabaseTypeMySQL},
		{"postgres", "AUDIT_POSTGRES_DSN", common.DatabaseTypePostgreSQL},
	} {
		for _, separateLog := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/separate_log=%v", database.name, separateLog), func(t *testing.T) {
				dsn := os.Getenv(database.env)
				if database.env != "" && dsn == "" {
					t.Skip(database.env + " is not configured")
				}
				previousDB, previousLogDB := model.DB, model.LOG_DB
				previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
				previousRedis, previousMaster, previousSecret := common.RedisEnabled, common.IsMasterNode, common.SessionSecret
				t.Cleanup(func() {
					model.DB, model.LOG_DB = previousDB, previousLogDB
					common.SetDatabaseTypes(previousMain, previousLog)
					common.RedisEnabled, common.IsMasterNode, common.SessionSecret = previousRedis, previousMaster, previousSecret
				})
				common.RedisEnabled, common.IsMasterNode = false, true
				common.SessionSecret = "api-token-audit-test-secret"
				t.Setenv("LOG_SQL_DSN", "")
				db, _ := newAuditTestDatabase(t, database.name, dsn)
				model.DB = db
				common.SetDatabaseTypes(database.typ, database.typ)
				require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.Token{}))
				// Initialize production column quoting as well as the existing audit table.
				require.NoError(t, model.InitLogDB())
				if separateLog {
					logDB, _ := newAuditTestDatabase(t, database.name, dsn)
					model.LOG_DB = logDB
					require.NoError(t, model.MigrateAuditLogs())
				}
				versionSQL := "SELECT version()"
				if database.name == "sqlite" {
					versionSQL = "SELECT sqlite_version()"
				}
				var version string
				require.NoError(t, db.Raw(versionSQL).Scan(&version).Error)
				t.Logf("database version: %s", version)
				verifyAPITokenAudit(t)
				if separateLog {
					var count int64
					require.NoError(t, db.Model(&model.AuditLog{}).Count(&count).Error)
					assert.Zero(t, count, "all audit events must use the configured log database")
				}
			})
		}
	}
}

func verifyAPITokenAudit(t *testing.T) {
	t.Helper()
	pat := "api-token-audit-pat-secret"
	user := &model.User{Username: "token-owner", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AccessToken: &pat, AffCode: "token-owner"}
	require.NoError(t, model.DB.Create(user).Error)
	other := &model.User{Username: "other-owner", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "other-owner"}
	require.NoError(t, model.DB.Create(other).Error)
	session := &model.UserSession{SID: "token-audit-session", UserID: user.Id, Version: 1, UserAuthVersion: 1, Status: model.UserSessionStatusActive, RefreshHash: "placeholder", LoginMethod: "password", LastActiveAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, model.CreateUserSession(session))
	jwt, _, err := service.IssueAccessToken(service.AuthIdentity{UserID: user.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1})
	require.NoError(t, err)
	router := gin.New()
	router.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	tokenRoutes := router.Group("/api/token", middleware.UserAuth(), middleware.TokenOperationAudit())
	tokenRoutes.POST("/", AddToken)
	tokenRoutes.PUT("/", UpdateToken)
	tokenRoutes.DELETE("/:id", DeleteToken)
	tokenRoutes.POST("/batch", DeleteTokenBatch)
	tokenRoutes.POST("/batch/keys", GetTokenKeysBatch)
	tokenRoutes.POST("/:id/key", func(c *gin.Context) {
		if c.GetHeader("X-Test-Limit") != "" {
			c.AbortWithStatusJSON(429, gin.H{"success": false})
			return
		}
		c.Next()
	}, GetTokenKey)
	tokenRoutes.GET("/", GetAllTokens)
	tokenRoutes.GET("/:id", GetToken)
	tokenRoutes.GET("/search", SearchTokens)
	router.GET("/api/audit/self", middleware.UserAuth(), GetAuditLogs)

	for index, tc := range []struct {
		name, method, path, body, action string
		success                          bool
		params                           string
		initialStatus                    int
		failWrite, rateLimit, usePAT     bool
	}{
		{name: "create", method: "POST", path: "/", body: `{"name":"created","expired_time":-1,"unlimited_quota":true}`, action: "token.create", success: true},
		{name: "invalid create", method: "POST", path: "/", body: `{"name":"attempt","remain_quota":-1}`, action: "token.create", params: `{"name":"attempt"}`},
		{name: "malformed body", method: "POST", path: "/", body: `{"key":"raw-body-secret"`, action: "token.create", params: `{}`},
		{name: "validation error exceeds audit buffer", method: "POST", path: "/", body: `{"remain_quota":` + strings.Repeat("9", 64*1024) + `}`, action: "token.create", params: `{}`},
		{name: "create storage failure", method: "POST", path: "/", body: `{"name":"attempt","unlimited_quota":true}`, action: "token.create", params: `{"name":"attempt"}`, failWrite: true},
		{name: "normalized update", method: "PUT", path: "/", body: `{"id":$id,"name":"renamed","expired_time":-1,"remain_quota":200,"unlimited_quota":true,"group":"default","cross_group_retry":true,"allow_ips":""}`, action: "token.update", success: true, params: `{"id":$id,"name":"renamed","changed_fields":["name","remain_quota","group","cross_group_retry","auto_groups"]}`},
		{name: "configuration values stay private", method: "PUT", path: "/", body: `{"id":$id,"name":"owned","expired_time":42,"remain_quota":100,"unlimited_quota":false,"model_limits_enabled":true,"model_limits":"private-model-configuration","allow_ips":"203.0.113.57","group":"auto","cross_group_retry":true}`, action: "token.update", success: true, params: `{"id":$id,"name":"owned","changed_fields":["expired_time","unlimited_quota","model_limits_enabled","model_limits","allow_ips"]}`},
		{name: "unchanged update", method: "PUT", path: "/", body: `{"id":$id,"name":"owned","expired_time":-1,"remain_quota":100,"unlimited_quota":true,"group":"auto","cross_group_retry":true,"allow_ips":""}`, action: "token.update", success: true, params: `{"id":$id,"name":"owned","changed_fields":[]}`},
		{name: "user quota query update", method: "PUT", path: "/", body: `{"id":$id,"name":"owned","expired_time":-1,"remain_quota":100,"unlimited_quota":true,"group":"auto","cross_group_retry":true,"allow_ips":"","allow_user_quota_query":true}`, action: "token.update", success: true, params: `{"id":$id,"name":"owned","changed_fields":["allow_user_quota_query"]}`},
		{name: "successful response exceeds audit buffer", method: "PUT", path: "/", body: `{"id":$id,"name":"owned","expired_time":-1,"remain_quota":100,"unlimited_quota":true,"group":"auto","cross_group_retry":true,"allow_ips":"","model_limits":"` + strings.Repeat("m", 64*1024-128) + `"}`, action: "token.update", success: true, params: `{"id":$id,"name":"owned","changed_fields":["model_limits"]}`},
		{name: "update storage failure", method: "PUT", path: "/", body: `{"id":$id,"name":"failed-rename","unlimited_quota":true}`, action: "token.update", params: `{"id":$id,"name":"owned"}`, failWrite: true},
		{name: "foreign update", method: "PUT", path: "/", body: `{"id":$other,"name":"forged-name","unlimited_quota":true}`, action: "token.update", params: `{"id":$other}`},
		{name: "disable", method: "PUT", path: "/?status_only=true", body: `{"id":$id,"status":2}`, action: "token.status_update", success: true, params: `{"id":$id,"name":"owned","from":1,"to":2}`},
		{name: "enable", method: "PUT", path: "/?status_only=true", body: `{"id":$id,"status":1}`, action: "token.status_update", success: true, params: `{"id":$id,"name":"owned","from":2,"to":1}`, initialStatus: common.TokenStatusDisabled},
		{name: "expired enable", method: "PUT", path: "/?status_only=true", body: `{"id":$id,"status":1}`, action: "token.status_update", params: `{"id":$id,"name":"owned"}`, initialStatus: common.TokenStatusExpired},
		{name: "delete", method: "DELETE", path: "/$id", action: "token.delete", success: true, params: `{"id":$id,"name":"owned"}`},
		{name: "foreign delete", method: "DELETE", path: "/$other", action: "token.delete", params: `{"id":$other}`},
		{name: "missing delete", method: "DELETE", path: "/999999", action: "token.delete", params: `{"id":999999}`},
		{name: "key view", method: "POST", path: "/$id/key", action: "token.key_view", success: true, params: `{"id":$id,"name":"owned"}`},
		{name: "PAT key view", method: "POST", path: "/$id/key", action: "token.key_view", success: true, params: `{"id":$id,"name":"owned"}`, usePAT: true},
		{name: "foreign key view", method: "POST", path: "/$other/key", action: "token.key_view", params: `{"id":$other}`},
		{name: "rate limited key view", method: "POST", path: "/$id/key", action: "token.key_view", params: `{"id":$id}`, rateLimit: true},
		{name: "batch delete partial and duplicate", method: "POST", path: "/batch", body: `{"ids":[$id,$id,$other,999999]}`, action: "token.delete_batch", success: true, params: `{"requested_ids":[$id,$id,$other,999999],"total":4,"count":1}`},
		{name: "empty batch delete", method: "POST", path: "/batch", body: `{"ids":[]}`, action: "token.delete_batch", params: `{"requested_ids":[],"total":0}`},
		{name: "batch keys partial and duplicate", method: "POST", path: "/batch/keys", body: `{"ids":[$id,$id,$other,999999]}`, action: "token.key_view_batch", success: true, params: `{"requested_ids":[$id,$id,$other,999999],"total":4,"count":1,"returned_ids":[$id]}`},
		{name: "batch keys no matches", method: "POST", path: "/batch/keys", body: `{"ids":[$other,999999]}`, action: "token.key_view_batch", success: true, params: `{"requested_ids":[$other,999999],"total":2,"count":0,"returned_ids":[]}`},
		{name: "empty batch keys", method: "POST", path: "/batch/keys", body: `{"ids":[]}`, action: "token.key_view_batch", params: `{"requested_ids":[],"total":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			empty := ""
			owned := &model.Token{UserId: user.Id, Name: "owned", Key: fmt.Sprintf("owned-key-secret-%d", index), Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 100, UnlimitedQuota: true, Group: "auto", CrossGroupRetry: true, AutoGroups: `["default"]`, AllowIps: &empty}
			if tc.initialStatus != 0 {
				owned.Status = tc.initialStatus
			}
			if owned.Status == common.TokenStatusExpired {
				owned.ExpiredTime = 1
			}
			foreign := &model.Token{UserId: other.Id, Name: "private-foreign-name", Key: fmt.Sprintf("foreign-key-secret-%d", index)}
			require.NoError(t, model.DB.Create(owned).Error)
			require.NoError(t, model.DB.Create(foreign).Error)
			replace := strings.NewReplacer("$id", strconv.Itoa(owned.Id), "$other", strconv.Itoa(foreign.Id))
			if tc.failWrite {
				fail := func(tx *gorm.DB) {
					if tx.Statement.Table == "tokens" {
						_ = tx.AddError(errors.New("raw-storage-error-secret"))
					}
				}
				if tc.method == "POST" {
					require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("token-audit:fail", fail))
					t.Cleanup(func() { require.NoError(t, model.DB.Callback().Create().Remove("token-audit:fail")) })
				} else {
					require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register("token-audit:fail", fail))
					t.Cleanup(func() { require.NoError(t, model.DB.Callback().Update().Remove("token-audit:fail")) })
				}
			}
			request := httptest.NewRequest(tc.method, "/api/token"+replace.Replace(tc.path), strings.NewReader(replace.Replace(tc.body)))
			credential := jwt
			if tc.usePAT {
				credential = pat
			}
			request.Header.Set("Authorization", "Bearer "+credential)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("User-Agent", "api-token-audit-client")
			request.RemoteAddr = "192.0.2.12:4321"
			if tc.rateLimit {
				request.Header.Set("X-Test-Limit", "1")
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if strings.Contains(tc.name, "exceeds audit buffer") {
				assert.Greater(t, response.Body.Len(), 64*1024)
			}
			var events []model.AuditLog
			require.NoError(t, model.LOG_DB.Where("request_id = ?", response.Header().Get(common.RequestIdKey)).Find(&events).Error)
			expectedEvents := 1
			if tc.usePAT {
				expectedEvents = 2
			}
			require.Len(t, events, expectedEvents)
			var operation *model.AuditLog
			for i := range events {
				if events[i].Category == model.AuditCategorySecurity {
					require.Nil(t, operation, "one operation event per request")
					operation = &events[i]
				} else {
					assert.Equal(t, model.AuditCategoryAccessToken, events[i].Category)
					assert.Equal(t, model.AccessTokenFingerprint(pat), events[i].TokenRef)
				}
			}
			require.NotNil(t, operation)
			assert.Equal(t, tc.action, operation.Action)
			assert.Equal(t, tc.success, operation.Success)
			assert.Equal(t, response.Code, operation.Status)
			if tc.rateLimit {
				assert.Equal(t, 429, response.Code)
			} else {
				assert.Equal(t, 200, response.Code)
				assert.Equal(t, tc.success, decodeAPIResponse(t, response).Success)
			}
			assert.Equal(t, user.Id, operation.UserId)
			assert.Equal(t, user.Username, operation.Username)
			assert.Equal(t, common.RoleCommonUser, operation.ActorRole)
			assert.Equal(t, "192.0.2.12", operation.Ip)
			assert.Equal(t, "api-token-audit-client", operation.UserAgent)
			assert.Equal(t, tc.method, operation.Method)
			expectedRoute := strings.NewReplacer("$id", ":id", "$other", ":id", "999999", ":id").Replace(strings.Split(tc.path, "?")[0])
			assert.Equal(t, "/api/token"+expectedRoute, operation.Route)
			assert.NotEmpty(t, operation.RequestId)
			assert.Empty(t, operation.TokenRef)
			assert.Nil(t, operation.Other.AdminInfo)
			authMethod := "session"
			if tc.usePAT {
				authMethod = "access_token"
			}
			assert.Equal(t, authMethod, operation.AuthMethod)
			require.NotNil(t, operation.Other.Op)
			assert.Equal(t, tc.action, operation.Other.Op.Action)
			params, err := common.Marshal(operation.Other.Op.Params)
			require.NoError(t, err)
			if tc.name == "create" {
				var created model.Token
				require.NoError(t, model.DB.Where("user_id = ? AND name = ?", user.Id, "created").First(&created).Error)
				assert.JSONEq(t, fmt.Sprintf(`{"id":%d,"name":"created"}`, created.Id), string(params))
				assert.NotContains(t, string(params), created.Key)
			} else if tc.params == `{}` {
				assert.Empty(t, operation.Other.Op.Params)
			} else {
				assert.JSONEq(t, replace.Replace(tc.params), string(params))
			}
			encoded, err := common.Marshal(events)
			require.NoError(t, err)
			for _, secret := range []string{pat, jwt, owned.Key, foreign.Key, foreign.Name, "raw-body-secret", "raw-storage-error-secret", "private-model-configuration", "203.0.113.57", "Authorization"} {
				assert.NotContains(t, string(encoded), secret)
			}
			if tc.action == "token.key_view" && tc.success {
				assert.Contains(t, response.Body.String(), owned.GetFullKey())
			}
		})
	}

	t.Run("bounded batch metadata", func(t *testing.T) {
		ids := make([]int, 101)
		for i := range ids {
			ids[i] = 10000 + i
		}
		body, err := common.Marshal(TokenBatch{Ids: ids})
		require.NoError(t, err)
		for _, path := range []string{"/api/token/batch", "/api/token/batch/keys"} {
			request := httptest.NewRequest("POST", path, bytes.NewReader(body))
			request.Header.Set("Authorization", "Bearer "+jwt)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			var event model.AuditLog
			require.NoError(t, model.LOG_DB.Where("request_id = ?", response.Header().Get(common.RequestIdKey)).First(&event).Error)
			var params struct {
				IDs       []int `json:"requested_ids"`
				Truncated bool  `json:"requested_ids_truncated"`
				Total     int   `json:"total"`
				Count     *int  `json:"count"`
			}
			encoded, err := common.Marshal(event.Other.Op.Params)
			require.NoError(t, err)
			require.NoError(t, common.Unmarshal(encoded, &params))
			assert.Equal(t, ids[:100], params.IDs)
			assert.True(t, params.Truncated)
			assert.Equal(t, 101, params.Total)
			assert.Equal(t, path == "/api/token/batch", event.Success)
			if event.Success {
				require.NotNil(t, params.Count)
				assert.Zero(t, *params.Count)
			} else {
				assert.Nil(t, params.Count)
			}
		}
	})

	t.Run("reads and unauthenticated writes add no operation audit", func(t *testing.T) {
		for _, tc := range []struct{ method, path, credential string }{
			{"GET", "/api/token/", jwt}, {"GET", "/api/token/search?keyword=private-search", jwt},
			{"GET", "/api/token/999999", jwt}, {"POST", "/api/token/", ""},
		} {
			response := auditRequest(router, tc.method, tc.path, tc.credential)
			var count int64
			require.NoError(t, model.LOG_DB.Model(&model.AuditLog{}).Where("request_id = ?", response.Header().Get(common.RequestIdKey)).Count(&count).Error)
			assert.Zero(t, count)
		}
	})

	t.Run("self audit excludes other owners", func(t *testing.T) {
		model.RecordAuditLog(nil, model.AuditLog{UserId: other.Id, Username: other.Username, ActorRole: common.RoleCommonUser, Category: model.AuditCategorySecurity, Action: "token.delete", Content: "other-user-audit", Success: true})
		response := auditRequest(router, "GET", "/api/audit/self?category=security&page_size=100", jwt)
		assert.Equal(t, 200, response.Code)
		assert.Contains(t, response.Body.String(), "token.create")
		assert.NotContains(t, response.Body.String(), "other-user-audit")
	})

	t.Run("audit storage failure preserves operation result", func(t *testing.T) {
		require.NoError(t, model.LOG_DB.Callback().Create().Before("gorm:create").Register("token-audit:log-fail", func(tx *gorm.DB) {
			if tx.Statement.Table == "audit_logs" {
				_ = tx.AddError(errors.New("audit unavailable"))
			}
		}))
		t.Cleanup(func() { require.NoError(t, model.LOG_DB.Callback().Create().Remove("token-audit:log-fail")) })
		request := httptest.NewRequest("POST", "/api/token/", strings.NewReader(`{"name":"audit-down","unlimited_quota":true}`))
		request.Header.Set("Authorization", "Bearer "+jwt)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		require.True(t, decodeAPIResponse(t, response).Success)
		var count int64
		require.NoError(t, model.DB.Model(&model.Token{}).Where("name = ?", "audit-down").Count(&count).Error)
		assert.EqualValues(t, 1, count)
	})
}

func newRootAdminContext(t *testing.T, method string, target string, body any, userID int, username string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()

	ctx, recorder := newAuthenticatedContext(t, method, target, body, userID)
	ctx.Set("role", common.RoleRootUser)
	ctx.Set("username", username)
	return ctx, recorder
}

func TestRootAdminTokenScope(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	require.NoError(t, model.InitLogDB())
	require.NoError(t, db.AutoMigrate(&model.User{}))

	createUser := func(username string, role int) *model.User {
		user := &model.User{Username: username, Password: "placeholder", Role: role, Status: common.UserStatusEnabled, Group: "default", AffCode: username}
		require.NoError(t, db.Create(user).Error)
		return user
	}
	root := createUser("root-admin", common.RoleRootUser)
	owner := createUser("token-owner", common.RoleCommonUser)
	other := createUser("other-owner", common.RoleCommonUser)
	deleted := createUser("deleted-owner", common.RoleCommonUser)
	require.NoError(t, db.Delete(deleted).Error)

	ownerToken := seedToken(t, db, owner.Id, "owner-token", "owner-key-1234")
	otherToken := seedToken(t, db, other.Id, "other-token", "other-key-1234")
	deletedToken := seedToken(t, db, deleted.Id, "deleted-token", "deleted-key-1234")

	listTokens := func(t *testing.T, query string) ([]tokenResponseItem, string) {
		t.Helper()
		ctx, recorder := newRootAdminContext(t, http.MethodGet, "/api/token/?p=1&size=10"+query, nil, root.Id, root.Username)
		GetAllTokens(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		var page tokenPageResponse
		require.NoError(t, common.Unmarshal(response.Data, &page))
		return page.Items, recorder.Body.String()
	}

	t.Run("lists active users with usernames", func(t *testing.T) {
		items, body := listTokens(t, "")
		require.Len(t, items, 2)
		assert.NotContains(t, body, "deleted-key-1234")
		byID := make(map[int]tokenResponseItem, len(items))
		for _, item := range items {
			byID[item.ID] = item
		}
		assert.Equal(t, "token-owner", byID[ownerToken.Id].Username)
		assert.Equal(t, "other-owner", byID[otherToken.Id].Username)
	})

	t.Run("filters list by user", func(t *testing.T) {
		items, _ := listTokens(t, "&user_id="+strconv.Itoa(other.Id))
		require.Len(t, items, 1)
		assert.Equal(t, otherToken.Id, items[0].ID)
	})

	t.Run("searches across active users", func(t *testing.T) {
		ctx, recorder := newRootAdminContext(t, http.MethodGet, "/api/token/search?keyword=%25token%25&p=1&size=10", nil, root.Id, root.Username)
		SearchTokens(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		var page tokenPageResponse
		require.NoError(t, common.Unmarshal(response.Data, &page))
		require.Len(t, page.Items, 2)
		assert.NotContains(t, recorder.Body.String(), "deleted-key-1234")
	})

	t.Run("reads another user token with a masked key", func(t *testing.T) {
		ctx, recorder := newRootAdminContext(t, http.MethodGet, "/api/token/"+strconv.Itoa(otherToken.Id), nil, root.Id, root.Username)
		ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(otherToken.Id)}}
		GetToken(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		var detail tokenResponseItem
		require.NoError(t, common.Unmarshal(response.Data, &detail))
		assert.Equal(t, "other-owner", detail.Username)
		assert.Equal(t, otherToken.GetMaskedKey(), detail.Key)
		assert.NotContains(t, recorder.Body.String(), otherToken.Key)
	})

	t.Run("rejects tokens of soft-deleted owners", func(t *testing.T) {
		ctx, recorder := newRootAdminContext(t, http.MethodGet, "/api/token/"+strconv.Itoa(deletedToken.Id), nil, root.Id, root.Username)
		ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(deletedToken.Id)}}
		GetToken(ctx)
		assert.False(t, decodeAPIResponse(t, recorder).Success)
	})

	t.Run("creates a token for another user", func(t *testing.T) {
		body := map[string]any{"user_id": other.Id, "name": "root-created", "expired_time": -1, "unlimited_quota": true, "group": "default"}
		ctx, recorder := newRootAdminContext(t, http.MethodPost, "/api/token/", body, root.Id, root.Username)
		AddToken(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		var created model.Token
		require.NoError(t, db.Where("name = ?", "root-created").First(&created).Error)
		assert.Equal(t, other.Id, created.UserId)
	})

	t.Run("defaults creation to the operator", func(t *testing.T) {
		body := map[string]any{"name": "root-owned", "expired_time": -1, "unlimited_quota": true, "group": "default"}
		ctx, recorder := newRootAdminContext(t, http.MethodPost, "/api/token/", body, root.Id, root.Username)
		AddToken(ctx)
		require.True(t, decodeAPIResponse(t, recorder).Success)
		var created model.Token
		require.NoError(t, db.Where("name = ?", "root-owned").First(&created).Error)
		assert.Equal(t, root.Id, created.UserId)
	})

	t.Run("rejects creation for missing and soft-deleted users", func(t *testing.T) {
		for _, userId := range []int{999999, deleted.Id} {
			body := map[string]any{"user_id": userId, "name": "rejected-creation", "expired_time": -1, "unlimited_quota": true, "group": "default"}
			ctx, recorder := newRootAdminContext(t, http.MethodPost, "/api/token/", body, root.Id, root.Username)
			AddToken(ctx)
			assert.False(t, decodeAPIResponse(t, recorder).Success)
		}
		var count int64
		require.NoError(t, db.Model(&model.Token{}).Where("name = ?", "rejected-creation").Count(&count).Error)
		assert.Zero(t, count)
	})

	t.Run("updates and deletes another user token", func(t *testing.T) {
		token := seedToken(t, db, other.Id, "mutable-other", "mutable-other-key")
		body := map[string]any{
			"id": token.Id, "name": "renamed-by-root", "expired_time": -1, "remain_quota": 100,
			"unlimited_quota": true, "model_limits_enabled": false, "model_limits": "", "allow_ips": "", "group": "default",
		}
		ctx, recorder := newRootAdminContext(t, http.MethodPut, "/api/token/", body, root.Id, root.Username)
		UpdateToken(ctx)
		require.True(t, decodeAPIResponse(t, recorder).Success)

		var stored model.Token
		require.NoError(t, db.First(&stored, token.Id).Error)
		assert.Equal(t, "renamed-by-root", stored.Name)

		ctx, recorder = newRootAdminContext(t, http.MethodDelete, "/api/token/"+strconv.Itoa(token.Id), nil, root.Id, root.Username)
		ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(token.Id)}}
		DeleteToken(ctx)
		require.True(t, decodeAPIResponse(t, recorder).Success)
		assert.ErrorIs(t, db.First(&model.Token{}, token.Id).Error, gorm.ErrRecordNotFound)
	})

	t.Run("transfers a token to another user", func(t *testing.T) {
		token := seedToken(t, db, owner.Id, "transferable", "transferable-key")
		body := map[string]any{
			"id": token.Id, "user_id": other.Id, "name": "transferred", "expired_time": -1, "remain_quota": 0,
			"unlimited_quota": true, "model_limits_enabled": false, "model_limits": "", "allow_ips": "", "group": "default",
		}
		ctx, recorder := newRootAdminContext(t, http.MethodPut, "/api/token/", body, root.Id, root.Username)
		UpdateToken(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		var detail tokenResponseItem
		require.NoError(t, common.Unmarshal(response.Data, &detail))
		assert.Equal(t, "other-owner", detail.Username)

		var stored model.Token
		require.NoError(t, db.First(&stored, token.Id).Error)
		assert.Equal(t, other.Id, stored.UserId)
		assert.Equal(t, "transferred", stored.Name)

		ownerItems, _ := listTokens(t, "&user_id="+strconv.Itoa(owner.Id))
		for _, item := range ownerItems {
			assert.NotEqual(t, token.Id, item.ID)
		}
	})

	t.Run("ordinary edit preserves a concurrently transferred owner", func(t *testing.T) {
		token := seedToken(t, db, owner.Id, "stale-owner-edit", "stale-owner-edit-key")
		const callbackName = "root-admin:simulate-concurrent-owner-edit"
		fired := false
		require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
			if fired || tx.Statement.Table != "tokens" {
				return
			}
			fired = true
			if err := tx.Exec("UPDATE tokens SET user_id = ? WHERE id = ?", other.Id, token.Id).Error; err != nil {
				_ = tx.AddError(err)
			}
		}))
		t.Cleanup(func() {
			require.NoError(t, db.Callback().Update().Remove(callbackName))
		})

		body := map[string]any{
			"id": token.Id, "name": "edited-after-transfer", "expired_time": -1, "remain_quota": 0,
			"unlimited_quota": true, "model_limits_enabled": false, "model_limits": "", "allow_ips": "", "group": "default",
		}
		ctx, recorder := newRootAdminContext(t, http.MethodPut, "/api/token/", body, root.Id, root.Username)
		UpdateToken(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)

		var stored model.Token
		require.NoError(t, db.First(&stored, token.Id).Error)
		assert.Equal(t, other.Id, stored.UserId)
		assert.Equal(t, "edited-after-transfer", stored.Name)
	})

	t.Run("rejects a transfer when the owner changed concurrently", func(t *testing.T) {
		token := seedToken(t, db, owner.Id, "stale-transfer", "stale-transfer-key")
		const callbackName = "root-admin:simulate-concurrent-transfer-conflict"
		fired := false
		require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
			if fired || tx.Statement.Table != "tokens" {
				return
			}
			fired = true
			if err := tx.Exec("UPDATE tokens SET user_id = ? WHERE id = ?", root.Id, token.Id).Error; err != nil {
				_ = tx.AddError(err)
			}
		}))
		t.Cleanup(func() {
			require.NoError(t, db.Callback().Update().Remove(callbackName))
		})

		body := map[string]any{
			"id": token.Id, "user_id": other.Id, "name": "lost-transfer", "expired_time": -1, "remain_quota": 0,
			"unlimited_quota": true, "model_limits_enabled": false, "model_limits": "", "allow_ips": "", "group": "default",
		}
		ctx, recorder := newRootAdminContext(t, http.MethodPut, "/api/token/", body, root.Id, root.Username)
		UpdateToken(ctx)
		response := decodeAPIResponse(t, recorder)
		assert.False(t, response.Success)
		assert.Equal(t, "Token ownership changed. Refresh and try again.", response.Message)

		var stored model.Token
		require.NoError(t, db.First(&stored, token.Id).Error)
		assert.Equal(t, root.Id, stored.UserId)
		assert.Equal(t, "stale-transfer", stored.Name)
	})

	t.Run("clears the previous owner auto order on transfer", func(t *testing.T) {
		token := seedToken(t, db, owner.Id, "auto-transfer", "auto-transfer-key")
		token.Group = "auto"
		require.NoError(t, token.SetAutoGroups([]string{"vip"}))
		require.NoError(t, db.Save(token).Error)

		body := map[string]any{
			"id": token.Id, "user_id": other.Id, "name": "auto-transfer", "expired_time": -1, "remain_quota": 0,
			"unlimited_quota": true, "model_limits_enabled": false, "model_limits": "", "allow_ips": "", "group": "auto",
		}
		ctx, recorder := newRootAdminContext(t, http.MethodPut, "/api/token/", body, root.Id, root.Username)
		UpdateToken(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)

		var stored model.Token
		require.NoError(t, db.First(&stored, token.Id).Error)
		assert.Equal(t, other.Id, stored.UserId)
		assert.Empty(t, stored.AutoGroups)
	})

	t.Run("rejects transfer to missing and soft-deleted users", func(t *testing.T) {
		token := seedToken(t, db, owner.Id, "untransferable", "untransferable-key")
		for _, userId := range []int{999999, deleted.Id} {
			body := map[string]any{
				"id": token.Id, "user_id": userId, "name": "untransferable", "expired_time": -1, "remain_quota": 0,
				"unlimited_quota": true, "model_limits_enabled": false, "model_limits": "", "allow_ips": "", "group": "default",
			}
			ctx, recorder := newRootAdminContext(t, http.MethodPut, "/api/token/", body, root.Id, root.Username)
			UpdateToken(ctx)
			assert.False(t, decodeAPIResponse(t, recorder).Success)
			var stored model.Token
			require.NoError(t, db.First(&stored, token.Id).Error)
			assert.Equal(t, owner.Id, stored.UserId)
		}
	})

	t.Run("enforces the new owner token limit", func(t *testing.T) {
		tokenSetting := operation_setting.GetTokenSetting()
		previousMax := tokenSetting.MaxUserTokens
		tokenSetting.MaxUserTokens = 1
		t.Cleanup(func() { tokenSetting.MaxUserTokens = previousMax })

		token := seedToken(t, db, owner.Id, "limit-transfer", "limit-transfer-key")
		body := map[string]any{
			"id": token.Id, "user_id": other.Id, "name": "limit-transfer", "expired_time": -1, "remain_quota": 0,
			"unlimited_quota": true, "model_limits_enabled": false, "model_limits": "", "allow_ips": "", "group": "default",
		}
		ctx, recorder := newRootAdminContext(t, http.MethodPut, "/api/token/", body, root.Id, root.Username)
		UpdateToken(ctx)
		assert.False(t, decodeAPIResponse(t, recorder).Success)
		var stored model.Token
		require.NoError(t, db.First(&stored, token.Id).Error)
		assert.Equal(t, owner.Id, stored.UserId)
	})

	t.Run("non-root cannot transfer ownership", func(t *testing.T) {
		body := map[string]any{
			"id": ownerToken.Id, "user_id": other.Id, "name": ownerToken.Name, "expired_time": -1, "remain_quota": 0,
			"unlimited_quota": true, "model_limits_enabled": false, "model_limits": "", "allow_ips": "", "group": "default",
		}
		ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/token/", body, owner.Id)
		UpdateToken(ctx)
		require.True(t, decodeAPIResponse(t, recorder).Success)
		var stored model.Token
		require.NoError(t, db.First(&stored, ownerToken.Id).Error)
		assert.Equal(t, owner.Id, stored.UserId)
	})

	t.Run("batch operations cover active users only", func(t *testing.T) {
		first := seedToken(t, db, owner.Id, "batch-first", "batch-first-key")
		second := seedToken(t, db, other.Id, "batch-second", "batch-second-key")

		ctx, recorder := newRootAdminContext(t, http.MethodPost, "/api/token/batch", map[string]any{"ids": []int{first.Id, second.Id, deletedToken.Id, 999999}}, root.Id, root.Username)
		DeleteTokenBatch(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		assert.JSONEq(t, "2", string(response.Data))

		third := seedToken(t, db, other.Id, "batch-keys", "batch-keys-key")
		ctx, recorder = newRootAdminContext(t, http.MethodPost, "/api/token/batch/keys", map[string]any{"ids": []int{third.Id, deletedToken.Id}}, root.Id, root.Username)
		GetTokenKeysBatch(ctx)
		response = decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		var payload struct {
			Keys map[string]string `json:"keys"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &payload))
		assert.Equal(t, map[string]string{strconv.Itoa(third.Id): third.Key}, payload.Keys)
	})

	t.Run("manages another root user's tokens", func(t *testing.T) {
		peer := createUser("peer-root", common.RoleRootUser)
		peerToken := seedToken(t, db, peer.Id, "peer-root-token", "peer-root-key")

		ctx, recorder := newRootAdminContext(t, http.MethodGet, "/api/token/"+strconv.Itoa(peerToken.Id), nil, root.Id, root.Username)
		ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(peerToken.Id)}}
		GetToken(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		var detail tokenResponseItem
		require.NoError(t, common.Unmarshal(response.Data, &detail))
		assert.Equal(t, "peer-root", detail.Username)

		body := map[string]any{"user_id": peer.Id, "name": "root-created-for-peer", "expired_time": -1, "unlimited_quota": true, "group": "default"}
		ctx, recorder = newRootAdminContext(t, http.MethodPost, "/api/token/", body, root.Id, root.Username)
		AddToken(ctx)
		require.True(t, decodeAPIResponse(t, recorder).Success)
		var created model.Token
		require.NoError(t, db.Where("name = ?", "root-created-for-peer").First(&created).Error)
		assert.Equal(t, peer.Id, created.UserId)
	})

	t.Run("non-root user_id is ignored", func(t *testing.T) {
		ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/token/?p=1&size=10&user_id="+strconv.Itoa(other.Id), nil, owner.Id)
		GetAllTokens(ctx)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		var page tokenPageResponse
		require.NoError(t, common.Unmarshal(response.Data, &page))
		require.NotEmpty(t, page.Items)
		ids := make([]int, 0, len(page.Items))
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		assert.Contains(t, ids, ownerToken.Id)
		assert.NotContains(t, ids, otherToken.Id)

		body := map[string]any{"user_id": other.Id, "name": "non-root-created", "expired_time": -1, "unlimited_quota": true, "group": "default"}
		ctx, recorder = newAuthenticatedContext(t, http.MethodPost, "/api/token/", body, owner.Id)
		AddToken(ctx)
		require.True(t, decodeAPIResponse(t, recorder).Success)
		var created model.Token
		require.NoError(t, db.Where("name = ?", "non-root-created").First(&created).Error)
		assert.Equal(t, owner.Id, created.UserId)
	})
}

func TestRootAdminTokenAuditSingleEntry(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	require.NoError(t, model.InitLogDB())
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.AuditLog{}))

	root := &model.User{Username: "root-auditor", Password: "placeholder", Role: common.RoleRootUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "root-auditor"}
	target := &model.User{Username: "target-owner", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "target-owner"}
	require.NoError(t, db.Create(root).Error)
	require.NoError(t, db.Create(target).Error)

	router := gin.New()
	api := router.Group("/api/token", func(c *gin.Context) {
		c.Set("id", root.Id)
		c.Set("username", root.Username)
		c.Set("role", common.RoleRootUser)
		c.Set("group", root.Group)
		c.Next()
	}, middleware.TokenOperationAudit())
	api.POST("/", AddToken)
	api.PUT("/", UpdateToken)
	api.DELETE("/:id", DeleteToken)
	api.POST("/:id/key", GetTokenKey)
	api.POST("/batch", DeleteTokenBatch)
	api.POST("/batch/keys", GetTokenKeysBatch)

	do := func(t *testing.T, method, path, body string) {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
	}

	adminEntry := func(t *testing.T, adminAction, baseAction string) model.AuditLog {
		t.Helper()
		var entries []model.AuditLog
		require.NoError(t, db.Where("action = ?", adminAction).Find(&entries).Error)
		require.Len(t, entries, 1, "expected exactly one %s audit entry", adminAction)
		var baseCount int64
		require.NoError(t, db.Model(&model.AuditLog{}).Where("action = ?", baseAction).Count(&baseCount).Error)
		assert.Zero(t, baseCount, "admin token operations must not also record %s", baseAction)
		entry := entries[0]
		require.NotNil(t, entry.Other.Op)
		assert.Equal(t, adminAction, entry.Other.Op.Action)
		assert.Equal(t, root.Id, entry.UserId)
		assert.NotContains(t, entry.Content, "secret")
		return entry
	}

	decodeParams := func(t *testing.T, entry model.AuditLog) map[string]any {
		t.Helper()
		encoded, err := common.Marshal(entry.Other.Op.Params)
		require.NoError(t, err)
		var params map[string]any
		require.NoError(t, common.Unmarshal(encoded, &params))
		return params
	}

	t.Run("create", func(t *testing.T) {
		do(t, http.MethodPost, "/api/token/", fmt.Sprintf(`{"user_id":%d,"name":"admin-created","expired_time":-1,"unlimited_quota":true}`, target.Id))
		entry := adminEntry(t, "token.admin_create", "token.create")
		var created model.Token
		require.NoError(t, db.Where("name = ?", "admin-created").First(&created).Error)
		encoded, err := common.Marshal(entry.Other.Op.Params)
		require.NoError(t, err)
		assert.JSONEq(t, fmt.Sprintf(`{"name":"admin-created","id":%d,"target_user_id":%d,"target_username":"target-owner"}`, created.Id, target.Id), string(encoded))
		assert.Equal(t, fmt.Sprintf("Created API token admin-created (ID: %d) for user target-owner", created.Id), entry.Content)
	})

	t.Run("key view", func(t *testing.T) {
		token := seedToken(t, db, target.Id, "target-key-view", "target-key-secret-view")
		do(t, http.MethodPost, "/api/token/"+strconv.Itoa(token.Id)+"/key", "")
		entry := adminEntry(t, "token.admin_key_view", "token.key_view")
		assert.NotContains(t, entry.Content, token.Key)
		params := decodeParams(t, entry)
		assert.EqualValues(t, token.Id, params["id"])
		assert.EqualValues(t, target.Id, params["target_user_id"])
		assert.Equal(t, "target-owner", params["target_username"])
	})

	t.Run("update", func(t *testing.T) {
		token := seedToken(t, db, target.Id, "target-update", "target-key-secret-update")
		body := fmt.Sprintf(`{"id":%d,"name":"renamed-by-admin","expired_time":-1,"remain_quota":100,"unlimited_quota":true,"model_limits_enabled":false,"model_limits":"","allow_ips":"","group":"default"}`, token.Id)
		do(t, http.MethodPut, "/api/token/", body)
		entry := adminEntry(t, "token.admin_update", "token.update")
		params := decodeParams(t, entry)
		assert.EqualValues(t, token.Id, params["id"])
		assert.Equal(t, "renamed-by-admin", params["name"])
		assert.EqualValues(t, target.Id, params["target_user_id"])
		assert.Equal(t, "target-owner", params["target_username"])
		assert.Contains(t, params["changed_fields"], "name")
	})

	t.Run("transfer", func(t *testing.T) {
		token := seedToken(t, db, target.Id, "target-transfer", "target-key-secret-transfer")
		body := fmt.Sprintf(`{"id":%d,"user_id":%d,"name":"transferred-by-admin","expired_time":-1,"remain_quota":100,"unlimited_quota":true,"model_limits_enabled":false,"model_limits":"","allow_ips":"","group":"default"}`, token.Id, root.Id)
		do(t, http.MethodPut, "/api/token/", body)
		entry := adminEntry(t, "token.admin_transfer", "token.update")
		params := decodeParams(t, entry)
		assert.EqualValues(t, token.Id, params["id"])
		assert.Equal(t, "transferred-by-admin", params["name"])
		assert.EqualValues(t, target.Id, params["previous_user_id"])
		assert.Equal(t, "target-owner", params["previous_username"])
		assert.EqualValues(t, root.Id, params["new_user_id"])
		assert.Equal(t, "root-auditor", params["new_username"])
		assert.EqualValues(t, target.Id, params["target_user_id"])
		assert.Contains(t, params["changed_fields"], "user_id")
		assert.Equal(t, fmt.Sprintf("Transferred API token transferred-by-admin (ID: %d) from user target-owner to user root-auditor", token.Id), entry.Content)
		var stored model.Token
		require.NoError(t, db.First(&stored, token.Id).Error)
		assert.Equal(t, root.Id, stored.UserId)
	})

	t.Run("delete", func(t *testing.T) {
		token := seedToken(t, db, target.Id, "target-delete", "target-key-secret-delete")
		do(t, http.MethodDelete, "/api/token/"+strconv.Itoa(token.Id), "")
		entry := adminEntry(t, "token.admin_delete", "token.delete")
		params := decodeParams(t, entry)
		assert.EqualValues(t, token.Id, params["id"])
		assert.Equal(t, "target-delete", params["name"])
		assert.EqualValues(t, target.Id, params["target_user_id"])
		assert.Equal(t, "target-owner", params["target_username"])
	})

	t.Run("batch delete", func(t *testing.T) {
		owned := seedToken(t, db, root.Id, "root-batch", "root-key-secret-batch")
		foreign := seedToken(t, db, target.Id, "target-batch", "target-key-secret-batch")
		do(t, http.MethodPost, "/api/token/batch", fmt.Sprintf(`{"ids":[%d,%d]}`, owned.Id, foreign.Id))
		entry := adminEntry(t, "token.admin_batch_delete", "token.delete_batch")
		params := decodeParams(t, entry)
		assert.EqualValues(t, 2, params["count"])
		assert.EqualValues(t, 2, params["user_count"])
		assert.ElementsMatch(t, []any{float64(owned.Id), float64(foreign.Id)}, params["returned_ids"])
	})

	t.Run("batch key view", func(t *testing.T) {
		foreign := seedToken(t, db, target.Id, "target-batch-keys", "target-key-secret-batch-keys")
		do(t, http.MethodPost, "/api/token/batch/keys", fmt.Sprintf(`{"ids":[%d]}`, foreign.Id))
		entry := adminEntry(t, "token.admin_key_view_batch", "token.key_view_batch")
		params := decodeParams(t, entry)
		assert.EqualValues(t, 1, params["count"])
		assert.ElementsMatch(t, []any{float64(foreign.Id)}, params["returned_ids"])
		assert.ElementsMatch(t, []any{float64(target.Id)}, params["target_user_ids"])
	})
}

// openTokenAdminMatrixDB opens an isolated database for the cross-dialect
// verification of the administrator token queries and wires it into the
// package-level globals the model layer reads.
func openTokenAdminMatrixDB(t *testing.T, kind, dsn string) *gorm.DB {
	t.Helper()

	db, _ := newAuditTestDatabase(t, kind, dsn)
	if kind == "sqlite" {
		sqlDB, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = sqlDB.Close() })
	}

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster := common.IsMasterNode
	previousRedis, previousMemory := common.RedisEnabled, common.MemoryCacheEnabled
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.IsMasterNode = previousMaster
		common.RedisEnabled, common.MemoryCacheEnabled = previousRedis, previousMemory
	})

	var dbType common.DatabaseType
	switch kind {
	case "mysql":
		dbType = common.DatabaseTypeMySQL
	case "postgres":
		dbType = common.DatabaseTypePostgreSQL
	default:
		dbType = common.DatabaseTypeSQLite
	}
	common.IsMasterNode = false
	common.RedisEnabled, common.MemoryCacheEnabled = false, false
	model.DB = db
	common.SetDatabaseTypes(dbType, dbType)
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())
	model.LOG_DB = db
	return db
}

// TestTokenAdminQueriesDatabaseMatrix verifies the administrator token queries
// (owner join, soft-deleted user exclusion, quoted key column, grouped user
// options) against every supported database engine.
func TestTokenAdminQueriesDatabaseMatrix(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := openTokenAdminMatrixDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}))
			versionQuery := "SELECT version()"
			if dialect.kind == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)

			createUser := func(username string, role int) *model.User {
				user := &model.User{Username: username, Password: "placeholder", Role: role, Status: common.UserStatusEnabled, Group: "default", AffCode: username}
				require.NoError(t, db.Create(user).Error)
				return user
			}
			root := createUser("matrix-root", common.RoleRootUser)
			owner := createUser("matrix-owner", common.RoleCommonUser)
			other := createUser("matrix-other", common.RoleCommonUser)
			deleted := createUser("matrix-deleted", common.RoleCommonUser)
			require.NoError(t, db.Delete(deleted).Error)

			ownerToken := seedToken(t, db, owner.Id, "matrix-owner-token", "matrix-owner-key")
			ownerDeletedToken := seedToken(t, db, owner.Id, "matrix-owner-deleted-token", "matrix-owner-deleted-key")
			require.NoError(t, db.Delete(ownerDeletedToken).Error)
			otherToken := seedToken(t, db, other.Id, "matrix-other-token", "matrix-other-key")
			deletedToken := seedToken(t, db, deleted.Id, "matrix-deleted-token", "matrix-deleted-key")

			tokens, err := model.GetAllTokensAdmin(0, 0, 10)
			require.NoError(t, err)
			require.Len(t, tokens, 2)
			usernames := map[int]string{}
			for _, token := range tokens {
				usernames[token.Id] = token.Username
			}
			assert.Equal(t, map[int]string{ownerToken.Id: "matrix-owner", otherToken.Id: "matrix-other"}, usernames)

			tokens, err = model.GetAllTokensAdmin(other.Id, 0, 10)
			require.NoError(t, err)
			require.Len(t, tokens, 1)
			assert.Equal(t, otherToken.Id, tokens[0].Id)

			total, err := model.CountTokensAdmin(0)
			require.NoError(t, err)
			assert.EqualValues(t, 2, total)
			total, err = model.CountTokensAdmin(owner.Id)
			require.NoError(t, err)
			assert.EqualValues(t, 1, total)
			total, err = model.CountTokensAdmin(deleted.Id)
			require.NoError(t, err)
			assert.Zero(t, total)

			searchTokens, searchTotal, err := model.SearchTokensAdmin(0, "%matrix%", "", 0, 10)
			require.NoError(t, err)
			assert.EqualValues(t, 2, searchTotal)
			require.Len(t, searchTokens, 2)
			for _, token := range searchTokens {
				assert.NotEqual(t, deletedToken.Id, token.Id)
				assert.NotEmpty(t, token.Username)
			}

			searchTokens, searchTotal, err = model.SearchTokensAdmin(0, "", "matrix-owner-key", 0, 10)
			require.NoError(t, err)
			assert.EqualValues(t, 1, searchTotal)
			require.Len(t, searchTokens, 1)
			assert.Equal(t, ownerToken.Id, searchTokens[0].Id)

			detail, err := model.GetTokenByIdAdmin(otherToken.Id)
			require.NoError(t, err)
			assert.Equal(t, "matrix-other", detail.Username)
			_, err = model.GetTokenByIdAdmin(deletedToken.Id)
			assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

			keys, err := model.GetTokenKeysByIdsAdmin([]int{otherToken.Id, deletedToken.Id})
			require.NoError(t, err)
			require.Len(t, keys, 1)
			assert.Equal(t, otherToken.Key, keys[0].Key)
			assert.Equal(t, "matrix-other", keys[0].Username)

			options, _, err := model.SearchUserOptions(false)
			require.NoError(t, err)
			assert.Len(t, options, 3)

			options, optionsTotal, err := model.SearchUserOptions(true)
			require.NoError(t, err)
			assert.EqualValues(t, 2, optionsTotal)
			counts := map[string]int64{}
			for _, option := range options {
				counts[option.Username] = option.Count
			}
			assert.Equal(t, map[string]int64{"matrix-root": 0, "matrix-owner": 1, "matrix-other": 1}, counts)

			// Root ownership transfer uses the explicit conditional transfer
			// path, so verify the new owner is persisted on every engine.
			transferBody := map[string]any{
				"id": ownerToken.Id, "user_id": other.Id, "name": "matrix-owner-token", "expired_time": -1,
				"remain_quota": 0, "unlimited_quota": true, "model_limits_enabled": false, "model_limits": "",
				"allow_ips": "", "group": "default",
			}
			ctx, recorder := newRootAdminContext(t, http.MethodPut, "/api/token/", transferBody, root.Id, root.Username)
			UpdateToken(ctx)
			transferResponse := decodeAPIResponse(t, recorder)
			require.True(t, transferResponse.Success, transferResponse.Message)
			transferred, err := model.GetTokenByIdAdmin(ownerToken.Id)
			require.NoError(t, err)
			assert.Equal(t, other.Id, transferred.UserId)
			assert.Equal(t, "matrix-other", transferred.Username)
			assert.False(t, tableHasColumn(t, db, dialect.kind, "tokens", "username"))

			deletedRows, err := model.BatchDeleteTokensAdmin([]int{otherToken.Id, deletedToken.Id, 999999})
			require.NoError(t, err)
			require.Len(t, deletedRows, 1)
			assert.Equal(t, otherToken.Id, deletedRows[0].Id)
			total, err = model.CountTokensAdmin(0)
			require.NoError(t, err)
			assert.EqualValues(t, 1, total)

			rootTokens, err := model.GetAllTokensAdmin(root.Id, 0, 10)
			require.NoError(t, err)
			assert.Empty(t, rootTokens)
		})
	}
}
