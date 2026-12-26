package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupSubscriptionPlanOverflowTest(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster, previousCache, previousRedis, previousSQLite := common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath = previousMaster, previousCache, previousRedis, previousSQLite
		_ = model.PurgeSubscriptionPlanCache()
	})
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled = false, false, false
	common.SQLitePath = filepath.Join(t.TempDir(), "subscription_plan.db")
	require.NoError(t, model.InitDB())
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &model.Option{}, &model.SystemTask{}))
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	_ = model.PurgeSubscriptionPlanCache()
	return model.DB
}

func updateSubscriptionPlanViaHandler(t *testing.T, planID int, payload string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/subscription/admin/plans/"+strconv.Itoa(planID), bytes.NewBufferString(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(planID)}}
	AdminUpdateSubscriptionPlan(c)
	return w
}

func seedOverflowPlan(t *testing.T, allowOverflow bool) *model.SubscriptionPlan {
	t.Helper()
	plan := &model.SubscriptionPlan{
		Title:               "overflow-plan",
		PriceAmount:         9.9,
		Currency:            "USD",
		DurationUnit:        model.SubscriptionDurationMonth,
		DurationValue:       1,
		TotalAmount:         1000,
		QuotaResetPeriod:    model.SubscriptionResetNever,
		Enabled:             true,
		AllowBalancePay:     common.GetPointer(true),
		AllowWalletOverflow: common.GetPointer(allowOverflow),
	}
	require.NoError(t, model.DB.Create(plan).Error)
	return plan
}

func seedPlanSubscription(t *testing.T, userID int, planID int, allowOverflow bool, status string, endOffset time.Duration) *model.UserSubscription {
	t.Helper()
	now := model.GetDBTimestamp()
	sub := &model.UserSubscription{
		UserId:              userID,
		PlanId:              planID,
		AmountTotal:         1000,
		AmountUsed:          0,
		StartTime:           now - 3600,
		EndTime:             now + int64(endOffset.Seconds()),
		Status:              status,
		Source:              "order",
		AllowWalletOverflow: allowOverflow,
	}
	require.NoError(t, model.DB.Create(sub).Error)
	return sub
}

func readSubAllowOverflow(t *testing.T, subID int) bool {
	t.Helper()
	var sub model.UserSubscription
	require.NoError(t, model.DB.Select("allow_wallet_overflow").Where("id = ?", subID).First(&sub).Error)
	return sub.AllowWalletOverflow
}

// Issue #8600: toggling allow_wallet_overflow on a plan must reach the active
// subscriptions created from it, otherwise the pre-consume fallback stays off
// for existing subscribers and requests fail with "subscription quota insufficient".
func TestAdminUpdatePlanSyncsAllowWalletOverflowToActiveSubscriptions(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	setupSubscriptionPlanOverflowTest(t)

	plan := seedOverflowPlan(t, true)
	// Active subscription whose snapshot is stale (created while overflow was disabled).
	stale := seedPlanSubscription(t, 950, plan.Id, false, "active", time.Hour)
	// Active subscription that already follows the plan.
	fresh := seedPlanSubscription(t, 951, plan.Id, true, "active", time.Hour)
	// Expired subscription keeps its historical snapshot.
	expired := seedPlanSubscription(t, 952, plan.Id, true, "active", -time.Hour)
	// Another plan's active subscription must not be touched.
	otherPlan := seedOverflowPlan(t, true)
	other := seedPlanSubscription(t, 953, otherPlan.Id, true, "active", time.Hour)

	// Saving the plan without changing the switch leaves per-subscription overrides alone.
	w := updateSubscriptionPlanViaHandler(t, plan.Id, `{"plan":{"title":"overflow-plan","price_amount":9.9,"duration_unit":"month","duration_value":1,"total_amount":1000,"quota_reset_period":"never","allow_wallet_overflow":true}}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.False(t, readSubAllowOverflow(t, stale.Id), "unchanged switch must not rewrite subscriptions")

	// Turning the switch off propagates to active subscriptions only.
	w = updateSubscriptionPlanViaHandler(t, plan.Id, `{"plan":{"title":"overflow-plan","price_amount":9.9,"duration_unit":"month","duration_value":1,"total_amount":1000,"quota_reset_period":"never","allow_wallet_overflow":false}}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.False(t, readSubAllowOverflow(t, stale.Id))
	assert.False(t, readSubAllowOverflow(t, fresh.Id))
	assert.True(t, readSubAllowOverflow(t, expired.Id), "expired subscription keeps its snapshot")
	assert.True(t, readSubAllowOverflow(t, other.Id), "other plan's subscription must stay untouched")

	// Turning it back on re-enables the fallback for every active subscription.
	w = updateSubscriptionPlanViaHandler(t, plan.Id, `{"plan":{"title":"overflow-plan","price_amount":9.9,"duration_unit":"month","duration_value":1,"total_amount":1000,"quota_reset_period":"never","allow_wallet_overflow":true}}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.True(t, readSubAllowOverflow(t, stale.Id))
	assert.True(t, readSubAllowOverflow(t, fresh.Id))
}
