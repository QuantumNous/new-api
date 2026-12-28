package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupManageQuotaMultiConnTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	require.NoError(t, i18n.Init())
	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevRedis, prevSecret := common.RedisEnabled, common.SessionSecret
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()

	dsn := filepath.Join(t.TempDir(), "manage_quota.db") + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.IdempotencyKey{}, &model.Log{}, &model.AuditLog{}))

	model.DB, model.LOG_DB = db, db
	common.RedisEnabled = false
	common.SessionSecret = "manage-user-test-secret"
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)

	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.RedisEnabled, common.SessionSecret = prevRedis, prevSecret
		common.SetDatabaseTypes(prevMainType, prevLogType)
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func performManageQuotaWithHeaders(role int, body string, headers map[string][]string, reqID string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/manage", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	for k, vals := range headers {
		for _, v := range vals {
			c.Request.Header.Add(k, v)
		}
	}
	c.Set("id", 9999)
	c.Set("role", role)
	c.Set("username", "root-operator")
	c.Set(common.RequestIdKey, reqID)
	ManageUser(c)
	return recorder
}

func TestParseIdempotencyKeyHeaderStrict(t *testing.T) {
	cases := []struct {
		name    string
		values  []string
		want    string
		wantErr bool
	}{
		{"absent", nil, "", false},
		{"single empty", []string{""}, "", false},
		{"single whitespace", []string{"   "}, "", false},
		{"single valid trimmed", []string{"  key-123  "}, "key-123", false},
		{"duplicate non-empty", []string{"k1", "k2"}, "", true},
		{"duplicate empty then value", []string{"", "k1"}, "", true},
		{"duplicate value then whitespace", []string{"k1", "   "}, "", true},
		{"duplicate whitespace", []string{" ", " "}, "", true},
		{"too long 129 bytes", []string{strings.Repeat("a", 129)}, "", true},
		{"leading tab control char", []string{"\tk1"}, "", true},
		{"trailing newline control char", []string{"k1\n"}, "", true},
		{"embedded nul control char", []string{"abc\x00def"}, "", true},
		{"embedded del control char", []string{"abc\x7fdef"}, "", true},
		{"unicode c1 control char", []string{"abc\u0081def"}, "", true},
		{"leading nel control char", []string{"\u0085key"}, "", true},
		{"trailing nel control char", []string{"key\u0085"}, "", true},
		{"only nel control char", []string{"\u0085"}, "", true},
		{"invalid utf8", []string{"abc\xffdef"}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseIdempotencyKeyHeader(tc.values)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestManageUserQuotaIdempotencyBlankHeadersSkipTable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupManageQuotaMultiConnTestDB(t)
	user := model.User{Username: "blank-hdr", Role: common.RoleCommonUser, Quota: 0, AffCode: "blank-hdr"}
	require.NoError(t, db.Create(&user).Error)

	body := fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"add","value":50}`, user.Id)
	r1 := performManageQuotaWithHeaders(common.RoleRootUser, body, nil, "blank-1")
	require.Equal(t, http.StatusOK, r1.Code)
	assert.Empty(t, r1.Header().Get("Idempotent-Replayed"))

	r2 := performManageQuotaWithHeaders(common.RoleRootUser, body, map[string][]string{"Idempotency-Key": {"   "}}, "blank-2")
	require.Equal(t, http.StatusOK, r2.Code)
	assert.Empty(t, r2.Header().Get("Idempotent-Replayed"))

	var got model.User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 100, got.Quota)

	var count int64
	require.NoError(t, db.Model(&model.IdempotencyKey{}).Count(&count).Error)
	assert.Equal(t, int64(0), count)
}

func TestManageUserQuotaIdempotencySerialReplayAndAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupManageQuotaMultiConnTestDB(t)
	user := model.User{Username: "replay-user", Role: common.RoleCommonUser, Quota: 0, AffCode: "replay-user"}
	require.NoError(t, db.Create(&user).Error)

	body := fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"add","value":100}`, user.Id)
	hdr := map[string][]string{"Idempotency-Key": {"serial-001"}}

	r1 := performManageQuotaWithHeaders(common.RoleRootUser, body, hdr, "serial-req-1")
	require.Equal(t, http.StatusOK, r1.Code)
	assert.Empty(t, r1.Header().Get("Idempotent-Replayed"))

	r2 := performManageQuotaWithHeaders(common.RoleRootUser, body, hdr, "serial-req-2")
	require.Equal(t, http.StatusOK, r2.Code)
	assert.Equal(t, "true", r2.Header().Get("Idempotent-Replayed"))
	var resp map[string]any
	require.NoError(t, common.Unmarshal(r2.Body.Bytes(), &resp))
	assert.Equal(t, true, resp["success"])
	assert.Equal(t, "", resp["message"])

	var got model.User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 100, got.Quota)

	var topupLogs int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeTopup).Count(&topupLogs).Error)
	assert.Equal(t, int64(1), topupLogs)

	var audits []model.AuditLog
	require.NoError(t, model.LOG_DB.Order("id asc").Find(&audits).Error)
	require.Len(t, audits, 2)
	assert.Empty(t, audits[0].Other.Op.Params["replayed"])
	assert.Equal(t, json.RawMessage("true"), audits[1].Other.Op.Params["replayed"])
}

func TestManageUserQuotaIdempotencyConcurrent50MultiConn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupManageQuotaMultiConnTestDB(t)

	user := model.User{Username: "conc-user", Role: common.RoleCommonUser, Quota: 0, AffCode: "conc-user"}
	require.NoError(t, db.Create(&user).Error)

	body := fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"add","value":100}`, user.Id)
	hdr := map[string][]string{"Idempotency-Key": {"conc-http-50"}}

	const n = 50
	var wg sync.WaitGroup
	var okCount, replayCount atomic.Int64
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			r := performManageQuotaWithHeaders(common.RoleRootUser, body, hdr, fmt.Sprintf("conc-req-%d", idx))
			if r.Code == http.StatusOK {
				okCount.Add(1)
			}
			if r.Header().Get("Idempotent-Replayed") == "true" {
				replayCount.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	assert.Equal(t, int64(n), okCount.Load())
	assert.Equal(t, int64(n-1), replayCount.Load())

	var got model.User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 100, got.Quota)

	var topupLogs int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeTopup).Count(&topupLogs).Error)
	assert.Equal(t, int64(1), topupLogs)
}

func TestManageUserQuotaIdempotencyConflictAndInvalidHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupManageQuotaMultiConnTestDB(t)
	user := model.User{Username: "invalid-hdr", Role: common.RoleCommonUser, Quota: 0, AffCode: "invalid-hdr"}
	require.NoError(t, db.Create(&user).Error)

	body100 := fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"add","value":100}`, user.Id)
	body200 := fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"add","value":200}`, user.Id)

	r := performManageQuotaWithHeaders(common.RoleRootUser, body100, map[string][]string{"Idempotency-Key": {"dup-key"}}, "ok-1")
	require.Equal(t, http.StatusOK, r.Code)

	rConflict := performManageQuotaWithHeaders(common.RoleRootUser, body200, map[string][]string{"Idempotency-Key": {"dup-key"}}, "conflict-1")
	require.Equal(t, http.StatusConflict, rConflict.Code)
	var conflictResp map[string]any
	require.NoError(t, common.Unmarshal(rConflict.Body.Bytes(), &conflictResp))
	assert.Equal(t, false, conflictResp["success"])
	assert.Contains(t, conflictResp["message"], "Idempotency-Key")

	invalidCases := []struct {
		name   string
		values []string
	}{
		{"multiple non-empty", []string{"k1", "k2"}},
		{"empty then value", []string{"", "k1"}},
		{"value then whitespace", []string{"k1", "   "}},
		{"too long 129 bytes", []string{strings.Repeat("a", 129)}},
		{"control char nul", []string{"abc\x00def"}},
		{"control char unit sep", []string{"abc\x1fdef"}},
		{"control char del", []string{"abc\x7fdef"}},
		{"unicode c1 control char", []string{"abc\u0081def"}},
		{"leading nel control char", []string{"\u0085key"}},
		{"trailing nel control char", []string{"key\u0085"}},
		{"only nel control char", []string{"\u0085"}},
		{"invalid utf8", []string{"abc\xffdef"}},
	}
	for i, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := performManageQuotaWithHeaders(common.RoleRootUser, body100, map[string][]string{"Idempotency-Key": tc.values}, fmt.Sprintf("invalid-%d", i))
			require.Equal(t, http.StatusBadRequest, rec.Code)
			var resp map[string]any
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, false, resp["success"])
		})
	}

	var got model.User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 100, got.Quota)

	var conflictAudits int64
	require.NoError(t, model.LOG_DB.Model(&model.AuditLog{}).Where("other LIKE ?", `%"failure_reason":"idempotency_key_conflict"%`).Count(&conflictAudits).Error)
	assert.Equal(t, int64(1), conflictAudits)

	var invalidAudits int64
	require.NoError(t, model.LOG_DB.Model(&model.AuditLog{}).Where("other LIKE ?", `%"failure_reason":"invalid_idempotency_key"%`).Count(&invalidAudits).Error)
	assert.Equal(t, int64(len(invalidCases)), invalidAudits)
}

func TestManageUserQuotaIdempotencyExpiredKeyAndRoleDeny(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupManageQuotaMultiConnTestDB(t)
	user := model.User{Username: "exp-user", Role: common.RoleCommonUser, Quota: 0, AffCode: "exp-user"}
	admin := model.User{Username: "admin-user", Role: common.RoleAdminUser, Quota: 0, AffCode: "admin-user"}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&admin).Error)

	body := fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"add","value":100}`, user.Id)
	r1 := performManageQuotaWithHeaders(common.RoleRootUser, body, map[string][]string{"Idempotency-Key": {"exp-1"}}, "exp-req-1")
	require.Equal(t, http.StatusOK, r1.Code)

	require.NoError(t, db.Model(&model.IdempotencyKey{}).Where("scope = ?", model.IdempotencyScopeUserManageQuota).Update("expires_at", time.Now().Unix()-1).Error)

	r2 := performManageQuotaWithHeaders(common.RoleRootUser, body, map[string][]string{"Idempotency-Key": {"exp-1"}}, "exp-req-2")
	require.Equal(t, http.StatusOK, r2.Code)
	assert.Empty(t, r2.Header().Get("Idempotent-Replayed"))

	var got model.User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 200, got.Quota)

	// Lower-privileged admin cannot replay or probe root's key on a common user.
	rProbeSame := performManageQuotaWithHeaders(common.RoleAdminUser, body, map[string][]string{"Idempotency-Key": {"exp-1"}}, "probe-same")
	assert.Empty(t, rProbeSame.Header().Get("Idempotent-Replayed"))
	var probeSameResp map[string]any
	require.NoError(t, common.Unmarshal(rProbeSame.Body.Bytes(), &probeSameResp))
	assert.Equal(t, false, probeSameResp["success"])
	assert.NotEqual(t, http.StatusConflict, rProbeSame.Code)

	diffBody := fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"add","value":999}`, user.Id)
	rProbeDiff := performManageQuotaWithHeaders(common.RoleAdminUser, diffBody, map[string][]string{"Idempotency-Key": {"exp-1"}}, "probe-diff")
	assert.Empty(t, rProbeDiff.Header().Get("Idempotent-Replayed"))
	assert.NotEqual(t, http.StatusConflict, rProbeDiff.Code)
	var probeDiffResp map[string]any
	require.NoError(t, common.Unmarshal(rProbeDiff.Body.Bytes(), &probeDiffResp))
	assert.Equal(t, false, probeDiffResp["success"])

	adminBody := fmt.Sprintf(`{"id":%d,"action":"add_quota","mode":"add","value":100}`, admin.Id)
	rAdmin1 := performManageQuotaWithHeaders(common.RoleRootUser, adminBody, map[string][]string{"Idempotency-Key": {"adm-1"}}, "adm-req-1")
	require.Equal(t, http.StatusOK, rAdmin1.Code)

	rAdmin2 := performManageQuotaWithHeaders(common.RoleAdminUser, adminBody, map[string][]string{"Idempotency-Key": {"adm-1"}}, "adm-req-2")
	assert.Empty(t, rAdmin2.Header().Get("Idempotent-Replayed"))
	var denyResp map[string]any
	require.NoError(t, common.Unmarshal(rAdmin2.Body.Bytes(), &denyResp))
	assert.Equal(t, false, denyResp["success"])
}
