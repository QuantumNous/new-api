package model

import (
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func insertUserForPaymentGuardTest(t *testing.T, id int, quota int) *User {
	t.Helper()
	user := &User{
		Id:       id,
		Username: "payment_guard_user",
		Status:   common.UserStatusEnabled,
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func insertSubscriptionPlanForPaymentGuardTest(t *testing.T, id int) *SubscriptionPlan {
	t.Helper()
	plan := &SubscriptionPlan{
		Id:            id,
		Title:         "Guard Plan",
		PriceAmount:   9.99,
		Currency:      "USD",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		Enabled:       true,
		TotalAmount:   1000,
	}
	require.NoError(t, DB.Create(plan).Error)
	return plan
}

func insertSubscriptionOrderForPaymentGuardTest(t *testing.T, tradeNo string, userID int, planID int, paymentProvider string) {
	t.Helper()
	order := &SubscriptionOrder{
		UserId:          userID,
		PlanId:          planID,
		Money:           9.99,
		TradeNo:         tradeNo,
		PaymentMethod:   paymentProvider,
		PaymentProvider: paymentProvider,
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}
	require.NoError(t, order.Insert())
}

func insertTopUpForPaymentGuardTest(t *testing.T, tradeNo string, userID int, paymentProvider string) {
	t.Helper()
	topUp := &TopUp{
		UserId:          userID,
		Amount:          2,
		Money:           9.99,
		TradeNo:         tradeNo,
		PaymentMethod:   paymentProvider,
		PaymentProvider: paymentProvider,
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}
	require.NoError(t, topUp.Insert())
}

func getTopUpStatusForPaymentGuardTest(t *testing.T, tradeNo string) string {
	t.Helper()
	topUp := GetTopUpByTradeNo(tradeNo)
	require.NotNil(t, topUp)
	return topUp.Status
}

func countUserSubscriptionsForPaymentGuardTest(t *testing.T, userID int) int64 {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&UserSubscription{}).Where("user_id = ?", userID).Count(&count).Error)
	return count
}

func getUserQuotaForPaymentGuardTest(t *testing.T, userID int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").Where("id = ?", userID).First(&user).Error)
	return user.Quota
}

func TestRechargeWaffoPancake_RejectsMismatchedPaymentMethod(t *testing.T) {
	truncateTables(t)

	insertUserForPaymentGuardTest(t, 101, 0)
	insertTopUpForPaymentGuardTest(t, "waffo-pancake-guard", 101, PaymentProviderStripe)

	err := RechargeWaffoPancake("waffo-pancake-guard")
	require.Error(t, err)

	topUp := GetTopUpByTradeNo("waffo-pancake-guard")
	require.NotNil(t, topUp)
	assert.Equal(t, common.TopUpStatusPending, topUp.Status)
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 101))
}

func TestUpdatePendingTopUpStatus_RejectsMismatchedPaymentProvider(t *testing.T) {
	testCases := []struct {
		name                    string
		tradeNo                 string
		storedPaymentProvider   string
		expectedPaymentProvider string
		targetStatus            string
	}{
		{
			name:                    "stripe expire",
			tradeNo:                 "stripe-expire-guard",
			storedPaymentProvider:   PaymentProviderCreem,
			expectedPaymentProvider: PaymentProviderStripe,
			targetStatus:            common.TopUpStatusExpired,
		},
		{
			name:                    "waffo failed",
			tradeNo:                 "waffo-failed-guard",
			storedPaymentProvider:   PaymentProviderStripe,
			expectedPaymentProvider: PaymentProviderWaffo,
			targetStatus:            common.TopUpStatusFailed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			insertUserForPaymentGuardTest(t, 150, 0)
			insertTopUpForPaymentGuardTest(t, tc.tradeNo, 150, tc.storedPaymentProvider)

			err := UpdatePendingTopUpStatus(tc.tradeNo, tc.expectedPaymentProvider, tc.targetStatus)
			require.ErrorIs(t, err, ErrPaymentMethodMismatch)
			assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, tc.tradeNo))
		})
	}
}

func TestCompleteSubscriptionOrder_RejectsMismatchedPaymentProvider(t *testing.T) {
	truncateTables(t)

	insertUserForPaymentGuardTest(t, 202, 0)
	plan := insertSubscriptionPlanForPaymentGuardTest(t, 301)
	insertSubscriptionOrderForPaymentGuardTest(t, "sub-guard-order", 202, plan.Id, PaymentProviderStripe)

	err := CompleteSubscriptionOrder("sub-guard-order", `{"provider":"epay"}`, PaymentProviderEpay, "alipay")
	require.ErrorIs(t, err, ErrPaymentMethodMismatch)

	order := GetSubscriptionOrderByTradeNo("sub-guard-order")
	require.NotNil(t, order)
	assert.Equal(t, common.TopUpStatusPending, order.Status)
	assert.Zero(t, countUserSubscriptionsForPaymentGuardTest(t, 202))

	topUp := GetTopUpByTradeNo("sub-guard-order")
	assert.Nil(t, topUp)
}

func TestExpireSubscriptionOrder_RejectsMismatchedPaymentProvider(t *testing.T) {
	truncateTables(t)

	insertUserForPaymentGuardTest(t, 303, 0)
	plan := insertSubscriptionPlanForPaymentGuardTest(t, 401)
	insertSubscriptionOrderForPaymentGuardTest(t, "sub-expire-guard", 303, plan.Id, PaymentProviderStripe)

	err := ExpireSubscriptionOrder("sub-expire-guard", PaymentProviderCreem)
	require.ErrorIs(t, err, ErrPaymentMethodMismatch)

	order := GetSubscriptionOrderByTradeNo("sub-expire-guard")
	require.NotNil(t, order)
	assert.Equal(t, common.TopUpStatusPending, order.Status)
}

func createEpayTestOrder(t *testing.T, userId int, tradeNo string, provider string, status string) TopUp {
	t.Helper()
	topUp := TopUp{
		UserId:          userId,
		Amount:          2,
		Money:           10.0,
		TradeNo:         tradeNo,
		PaymentMethod:   "alipay",
		PaymentProvider: provider,
		CreateTime:      common.GetTimestamp(),
		Status:          status,
	}
	require.NoError(t, DB.Create(&topUp).Error)
	return topUp
}

func TestRechargeEpayCreditsQuotaExactlyOnce(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 501, 0)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTONCE", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
	assert.NotZero(t, reloaded.CompleteTime)
	assert.Equal(t, new(0), reloaded.QuotaBefore)
	assert.Equal(t, new(1000000), reloaded.QuotaAfter)
	assert.Equal(t, new(500000.0), reloaded.QuotaPerUnit)

	alreadyDone, err = RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeEpayKeepsRedisAndDatabaseCreditInSync(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 5
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 502, 7)
	require.NoError(t, populateUserCache(*user))
	order := createEpayTestOrder(t, user.Id, "EPAYTESTREDISSYNC", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 17, getUserQuotaForPaymentGuardTest(t, user.Id))
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 17, cached.Quota)

	alreadyDone, err = RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	cached, err = cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 17, cached.Quota)
}

func TestRechargeEpayUpdatesPaymentMethodToActual(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 503, 0)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTMETHOD", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "wxpay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, "wxpay", reloaded.PaymentMethod)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeEpayRejectsForeignAndNonPendingOrders(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 504, 7)

	t.Run("order from another payment provider", func(t *testing.T) {
		order := createEpayTestOrder(t, user.Id, "EPAYTESTSTRIPE", PaymentProviderStripe, common.TopUpStatusPending)
		_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
		assert.ErrorIs(t, err, ErrPaymentMethodMismatch)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("order that is not pending", func(t *testing.T) {
		order := createEpayTestOrder(t, user.Id, "EPAYTESTEXPIRED", PaymentProviderEpay, common.TopUpStatusExpired)
		_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpStatusInvalid)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("missing order", func(t *testing.T) {
		_, err := RechargeEpay("EPAYTESTMISSING", "alipay", "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpNotFound)
	})
}

func TestRechargeEpayRejectsQuotaOverflowBeforeCompletingOrder(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = float64(common.MaxWalletQuota + 1)
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 505, 3)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTOVERFLOW", PaymentProviderEpay, common.TopUpStatusPending)

	_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.Error(t, err)
	assert.Equal(t, 3, getUserQuotaForPaymentGuardTest(t, user.Id))
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
}

func TestRechargeEpayEnforcesFinalWalletQuotaLimit(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	testCases := []struct {
		name         string
		currentQuota int
		wantErr      bool
		wantQuota    int
		wantStatus   string
	}{
		{
			name:         "allows exact highest representable wallet balance",
			currentQuota: common.MaxWalletQuota - 1_000_000,
			wantQuota:    common.MaxWalletQuota,
			wantStatus:   common.TopUpStatusSuccess,
		},
		{
			name:         "rejects balance above wallet quota domain",
			currentQuota: common.MaxWalletQuota - 999_999,
			wantErr:      true,
			wantQuota:    common.MaxWalletQuota - 999_999,
			wantStatus:   common.TopUpStatusPending,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			user := insertUserForPaymentGuardTest(t, 506, tc.currentQuota)
			order := createEpayTestOrder(t, user.Id, "EPAYTESTWALLETLIMIT", PaymentProviderEpay, common.TopUpStatusPending)

			_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
			if tc.wantErr {
				require.ErrorIs(t, err, ErrTopUpQuotaLimitExceeded)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantQuota, getUserQuotaForPaymentGuardTest(t, user.Id))
			assert.Equal(t, tc.wantStatus, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
			if tc.wantErr {
				failed := GetTopUpByTradeNo(order.TradeNo)
				require.NotNil(t, failed)
				assert.Nil(t, failed.QuotaBefore)
				assert.Nil(t, failed.QuotaAfter)
			}
		})
	}
}

func TestWalletOrderSnapshotMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		for _, scenario := range []string{"fresh", "upgrade"} {
			t.Run(dialect+"/"+scenario, func(t *testing.T) {
				var driver gorm.Dialector
				switch dialect {
				case "sqlite":
					driver = sqliteDialector{sqlite.Dialector{DSN: filepath.Join(t.TempDir(), common.SQLitePath)}}
				case "mysql":
					dsn := os.Getenv("TEST_MYSQL_DSN")
					if dsn == "" {
						t.Skip("TEST_MYSQL_DSN is not configured")
					}
					driver = mysqlMigrationDialector{mysql.Dialector{Config: &mysql.Config{DSN: dsn}}}
				case "postgres":
					dsn := os.Getenv("TEST_POSTGRES_DSN")
					if dsn == "" {
						t.Skip("TEST_POSTGRES_DSN is not configured")
					}
					driver = postgresMigrationDialector{postgres.Dialector{Config: &postgres.Config{DSN: dsn, PreferSimpleProtocol: true}}}
				}
				db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "wallet_history_test_"}})
				require.NoError(t, err)
				sqlDB, err := db.DB()
				require.NoError(t, err)
				previous, previousLog := DB, LOG_DB
				mainType, logType, unit := common.MainDatabaseType(), common.LogDatabaseType(), common.QuotaPerUnit
				DB, LOG_DB = db, db
				common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
				common.QuotaPerUnit = 500000
				initCol()
				t.Cleanup(func() {
					DB, LOG_DB = previous, previousLog
					common.SetDatabaseTypes(mainType, logType)
					common.QuotaPerUnit = unit
					initCol()
					assert.NoError(t, sqlDB.Close())
				})
				versionQuery := "SELECT version()"
				if dialect == "sqlite" {
					versionQuery = "SELECT sqlite_version()"
				}
				var version string
				require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
				t.Logf("database version: %s", version)
				require.False(t, db.Migrator().HasTable(&TopUp{}))
				require.False(t, db.Migrator().HasTable(&User{}))
				require.False(t, db.Migrator().HasTable(&Log{}))
				t.Cleanup(func() {
					assert.NoError(t, db.Migrator().DropTable(&TopUp{}, &Log{}, &User{}))
				})
				require.NoError(t, db.AutoMigrate(&User{}, &Log{}))
				if scenario == "upgrade" {
					// Order schema from v1.0.0-rc.53.
					type originalOrder struct {
						Id              int
						UserId          int `gorm:"index"`
						Amount          int64
						Money           float64
						TradeNo         string `gorm:"unique;type:varchar(255);index"`
						PaymentMethod   string `gorm:"type:varchar(50)"`
						PaymentProvider string `gorm:"type:varchar(50);default:''"`
						CreateTime      int64
						CompleteTime    int64
						Status          string
					}
					table := db.NamingStrategy.TableName("TopUp")
					require.NoError(t, db.Table(table).AutoMigrate(&originalOrder{}))
					require.NoError(t, db.Table(table).Create(&originalOrder{TradeNo: "previous", UserId: 502, Amount: 3, Status: common.TopUpStatusSuccess}).Error)
				}
				require.NoError(t, db.AutoMigrate(&TopUp{}))
				recorder := &migrationSQLRecorder{}
				require.NoError(t, db.Session(&gorm.Session{Logger: recorder}).AutoMigrate(&TopUp{}))
				assert.Empty(t, recorder.schemaMutations())
				require.True(t, db.Migrator().HasIndex(&TopUp{}, "UserId"))
				require.True(t, db.Migrator().HasIndex(&TopUp{}, "TradeNo"))
				if scenario == "upgrade" {
					old := GetTopUpByTradeNo("previous")
					require.NotNil(t, old)
					assert.Nil(t, old.QuotaBefore)
					assert.Nil(t, old.QuotaAfter)
					assert.Nil(t, old.QuotaPerUnit)
					assert.Equal(t, int64(3), old.Amount)
					assert.Error(t, db.Create(&TopUp{TradeNo: "previous"}).Error)
				}
				testConcurrentWalletCredits(t, db)
			})
		}
	}
}

// Manual completion must credit the same quota as the provider callback for
// each order shape, including orders created before PaymentProvider existed.
func TestManualCompleteTopUpCreditsProviderQuota(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	const quotaPerUnit = 500000.0
	testCases := []struct {
		name            string
		tradeNo         string
		paymentProvider string
		paymentMethod   string
		amount          int64
		money           float64
		quotaPerUnit    float64
		wantQuota       int
		wantErr         error
	}{
		{name: "creem amount is raw quota", tradeNo: "ref_creem", paymentProvider: PaymentProviderCreem, paymentMethod: PaymentMethodCreem, amount: 500000, money: 9.99, quotaPerUnit: quotaPerUnit, wantQuota: 500000},
		{name: "legacy creem amount is raw quota", tradeNo: "ref_legacy_creem", paymentMethod: PaymentMethodCreem, amount: 500000, money: 9.99, quotaPerUnit: quotaPerUnit, wantQuota: 500000},
		{name: "stripe uses money", tradeNo: "ref_stripe", paymentProvider: PaymentProviderStripe, paymentMethod: PaymentMethodStripe, amount: 2, money: 3.5, quotaPerUnit: quotaPerUnit, wantQuota: 1750000},
		{name: "legacy stripe uses money", tradeNo: "ref_legacy_stripe", paymentMethod: PaymentMethodStripe, amount: 2, money: 3.5, quotaPerUnit: quotaPerUnit, wantQuota: 1750000},
		{name: "epay uses amount units", tradeNo: "USR1NOepay", paymentProvider: PaymentProviderEpay, paymentMethod: "alipay", amount: 2, money: 14, quotaPerUnit: quotaPerUnit, wantQuota: 1000000},
		{name: "waffo uses amount units", tradeNo: "WAFFO1", paymentProvider: PaymentProviderWaffo, paymentMethod: PaymentMethodWaffo, amount: 3, money: 3, quotaPerUnit: quotaPerUnit, wantQuota: 1500000},
		{name: "legacy epay with stripe method uses amount units", tradeNo: "USR1NOstripe", paymentMethod: PaymentMethodStripe, amount: 2, money: 14, quotaPerUnit: quotaPerUnit, wantQuota: 1000000},
		{name: "legacy epay with creem method uses amount units", tradeNo: "USR1NOcreem", paymentMethod: PaymentMethodCreem, amount: 2, money: 14, quotaPerUnit: quotaPerUnit, wantQuota: 1000000},
		{name: "ambiguous legacy ref order fails closed", tradeNo: "ref_ambiguous", amount: 500000, money: 9.99, quotaPerUnit: quotaPerUnit, wantErr: ErrInvalidTopUpQuota},
		{name: "zero creem quota", tradeNo: "ref_zero", paymentProvider: PaymentProviderCreem, paymentMethod: PaymentMethodCreem, amount: 0, money: 9.99, quotaPerUnit: quotaPerUnit, wantErr: ErrInvalidTopUpQuota},
		{name: "negative epay amount", tradeNo: "USR1NOnegative", paymentProvider: PaymentProviderEpay, paymentMethod: "alipay", amount: -1, money: 7, quotaPerUnit: quotaPerUnit, wantErr: ErrInvalidTopUpQuota},
		{name: "oversized creem quota", tradeNo: "ref_oversized", paymentProvider: PaymentProviderCreem, paymentMethod: PaymentMethodCreem, amount: int64(common.MaxWalletQuota) + 1, money: 9.99, quotaPerUnit: quotaPerUnit, wantErr: ErrInvalidTopUpQuota},
		{name: "negative stripe money with negative quota per unit", tradeNo: "ref_negative", paymentProvider: PaymentProviderStripe, paymentMethod: PaymentMethodStripe, amount: 2, money: -3.5, quotaPerUnit: -quotaPerUnit, wantErr: ErrInvalidTopUpQuota},
		{name: "negative epay amount with negative quota per unit", tradeNo: "USR1NOdoubleneg", paymentProvider: PaymentProviderEpay, paymentMethod: "alipay", amount: -2, money: 14, quotaPerUnit: -quotaPerUnit, wantErr: ErrInvalidTopUpQuota},
		{name: "stripe with NaN quota per unit", tradeNo: "ref_nan_qpu", paymentProvider: PaymentProviderStripe, paymentMethod: PaymentMethodStripe, amount: 2, money: 3.5, quotaPerUnit: math.NaN(), wantErr: ErrInvalidTopUpQuota},
		{name: "epay with infinite quota per unit", tradeNo: "USR1NOinf", paymentProvider: PaymentProviderEpay, paymentMethod: "alipay", amount: 2, money: 14, quotaPerUnit: math.Inf(1), wantErr: ErrInvalidTopUpQuota},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			common.QuotaPerUnit = tc.quotaPerUnit
			user := insertUserForPaymentGuardTest(t, 601, 5)
			topUp := &TopUp{
				UserId:          user.Id,
				Amount:          tc.amount,
				Money:           tc.money,
				TradeNo:         tc.tradeNo,
				PaymentMethod:   tc.paymentMethod,
				PaymentProvider: tc.paymentProvider,
				CreateTime:      common.GetTimestamp(),
				Status:          common.TopUpStatusPending,
			}
			require.NoError(t, topUp.Insert())

			err := ManualCompleteTopUp(topUp.TradeNo, "127.0.0.1")
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.Equal(t, 5, getUserQuotaForPaymentGuardTest(t, user.Id))
				assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, topUp.TradeNo))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 5+tc.wantQuota, getUserQuotaForPaymentGuardTest(t, user.Id))
			assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, topUp.TradeNo))
		})
	}
}

// Non-finite Money cannot round-trip through every database, so it is checked
// on the order value directly. decimal.NewFromFloat panics on these inputs.
func TestTopUpCreditedQuotaRejectsNonFiniteStripeMoney(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	for _, money := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		topUp := &TopUp{TradeNo: "ref_nonfinite", PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe, Money: money}
		require.NotPanics(t, func() {
			quota, err := topUp.creditedQuota()
			assert.ErrorIs(t, err, ErrInvalidTopUpQuota)
			assert.Zero(t, quota)
		})
	}
}

func TestRechargeCreemAndManualCompletionCreditSameQuota(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 602, 0)
	for _, tradeNo := range []string{"CREEMCALLBACK", "CREEMMANUAL"} {
		topUp := &TopUp{
			UserId:          user.Id,
			Amount:          500000,
			Money:           9.99,
			TradeNo:         tradeNo,
			PaymentMethod:   PaymentMethodCreem,
			PaymentProvider: PaymentProviderCreem,
			CreateTime:      common.GetTimestamp(),
			Status:          common.TopUpStatusPending,
		}
		require.NoError(t, topUp.Insert())
	}

	require.NoError(t, RechargeCreem("CREEMCALLBACK", "", "", "127.0.0.1"))
	assert.Equal(t, 500000, getUserQuotaForPaymentGuardTest(t, user.Id))

	require.NoError(t, ManualCompleteTopUp("CREEMMANUAL", "127.0.0.1"))
	assert.Equal(t, 1000000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func testConcurrentWalletCredits(t *testing.T, db *gorm.DB) {
	t.Helper()
	user := insertUserForPaymentGuardTest(t, 501, 17)
	a := createEpayTestOrder(t, user.Id, "wallet-a", PaymentProviderEpay, common.TopUpStatusPending)
	b := createEpayTestOrder(t, user.Id, "wallet-b", PaymentProviderEpay, common.TopUpStatusPending)
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for _, trade := range []string{a.TradeNo, b.TradeNo, a.TradeNo} {
		wg.Go(func() {
			_, err := RechargeEpay(trade, "alipay", "127.0.0.1")
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, 2000017, getUserQuotaForPaymentGuardTest(t, user.Id))
	require.NoError(t, db.Model(&User{}).Where("id = ?", user.Id).Update("quota", 12).Error)
	page := &common.PageInfo{Page: 1, PageSize: 10}
	records, total, err := GetUserTopUps(user.Id, page)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, records, 2)
	first, second := records[0], records[1]
	require.NotNil(t, first.QuotaBefore)
	require.NotNil(t, second.QuotaBefore)
	if *first.QuotaBefore > *second.QuotaBefore {
		first, second = second, first
	}
	assert.Equal(t, new(17), first.QuotaBefore)
	assert.Equal(t, new(1000017), first.QuotaAfter)
	assert.Equal(t, first.QuotaAfter, second.QuotaBefore)
	assert.Equal(t, new(2000017), second.QuotaAfter)
	records, total, err = SearchUserTopUps(502, "wallet-a", page)
	require.NoError(t, err)
	assert.Empty(t, records)
	assert.Zero(t, total)
	records, _, err = SearchAllTopUps("wallet-%", page)
	require.NoError(t, err)
	require.Len(t, records, 2)
	assert.Equal(t, new(500000.0), records[0].QuotaPerUnit)
	c := createEpayTestOrder(t, user.Id, "wallet-manual", PaymentProviderEpay, common.TopUpStatusPending)
	require.NoError(t, ManualCompleteTopUp(c.TradeNo, "127.0.0.1"))
	paid := GetTopUpByTradeNo(c.TradeNo)
	require.NotNil(t, paid)
	assert.Equal(t, new(12), paid.QuotaBefore)
	assert.Equal(t, new(1000012), paid.QuotaAfter)
}
