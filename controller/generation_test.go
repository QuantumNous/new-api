package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

func setupGenerationTest(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.Task{}))
	previousDB, previousLogDB := model.DB, model.LOG_DB
	model.DB, model.LOG_DB = db, db
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		_ = sqlDB.Close()
	})
	return db
}

func getGeneration(userID int, id string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/generation?id="+id, nil)
	c.Set("id", userID)
	GetGeneration(c)
	return rec
}

// A task is stored before its submission log, so a fast settlement can be logged first.
func TestGetGenerationCountsSettlementLoggedBeforeSubmission(t *testing.T) {
	db := setupGenerationTest(t)
	other := `{"task_id":"task_abc"}`
	require.NoError(t, db.Create(&model.Task{TaskID: "task_abc", UserId: 7, CreatedAt: 99}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 7, Type: model.LogTypeConsume, CreatedAt: 100, Quota: 50, Other: other},
		{UserId: 7, Type: model.LogTypeConsume, CreatedAt: 101, Quota: 100, Other: other, ResponseId: "resp_abc"},
		{UserId: 7, Type: model.LogTypeRefund, CreatedAt: 102, Quota: 30, Other: other},
		{UserId: 8, Type: model.LogTypeConsume, CreatedAt: 102, Quota: 999, Other: other},
	}).Error)

	rec := getGeneration(7, "resp_abc")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.InDelta(t, 120/common.QuotaPerUnit, gjson.Get(rec.Body.String(), "data.total_cost").Float(), 1e-12)
}

func TestGetGenerationFailsWhenTaskChargeIsUnknown(t *testing.T) {
	db := setupGenerationTest(t)
	require.NoError(t, db.Create(&model.Log{UserId: 7, Type: model.LogTypeConsume, CreatedAt: 101, Quota: 100,
		Other: `{"task_id":"task_abc"}`, ResponseId: "resp_abc"}).Error)
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:fail_tasks", func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Table == "tasks" {
			_ = tx.AddError(errors.New("tasks unavailable"))
		}
	}))

	rec := getGeneration(7, "resp_abc")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "database_error", gjson.Get(rec.Body.String(), "error.code").String())
}

func TestSetTaskResponseID(t *testing.T) {
	for _, responses := range []bool{true, false} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		want := ""
		if responses {
			common.SetContextKey(c, constant.ContextKeyCostDeferred, true)
			want = "resp_abc"
		}
		setTaskResponseID(c, &model.Task{TaskID: "task_abc"})
		assert.Equal(t, want, c.GetString(common.ResponseIdKey))
	}
}
