package model

import (
	"errors"
	"fmt"
	"maps"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type TopUp struct {
	Id     int     `json:"id"`
	UserId int     `json:"user_id" gorm:"index"`
	Amount int64   `json:"amount"`
	Money  float64 `json:"money"`
	// CreditedQuota is the wallet quota promised when the order was created,
	// computed with the pricing-group recharge multiplier then in effect, and
	// credited unchanged at settlement. Settlement never recomputes it, so a
	// later multiplier change cannot alter what the order records. Zero for
	// legacy orders created before the value was stored at creation time.
	CreditedQuota int64 `json:"credited_quota"`
	// QuotaBefore is the wallet quota snapshot taken when the order was
	// created, so the billing history can show the balance before and after
	// the top-up even after the user spends quota while the order is pending.
	// Zero for legacy orders created before the value was stored.
	QuotaBefore     int64  `json:"quota_before"`
	TradeNo         string `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	TransactionId   string `json:"transaction_id" gorm:"type:varchar(64);default:''"`
	PaymentMethod   string `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string `json:"payment_provider" gorm:"type:varchar(50);default:''"`
	CreateTime      int64  `json:"create_time"`
	CompleteTime    int64  `json:"complete_time"`
	Status          string `json:"status"`
}

const (
	PaymentMethodWechatPay = "wechatpay"
	PaymentMethodBalance   = "balance"
)

const (
	PaymentProviderEpay      = "epay"
	PaymentProviderWechatPay = "wechatpay"
	PaymentProviderBalance   = "balance"
)

var (
	ErrPaymentMethodMismatch = errors.New("payment method mismatch")
	ErrTopUpNotFound         = errors.New("topup not found")
	ErrTopUpStatusInvalid    = errors.New("topup status invalid")
	ErrTopUpAmountMismatch   = errors.New("topup amount mismatch")
	// The quota errors reach the web console, so they carry message keys.
	ErrInvalidTopUpQuota        error = common.NewMessage("Invalid top-up quota")
	ErrTopUpQuotaLimitExceeded  error = common.NewMessage("Top-up quota limit exceeded")
	ErrWalletQuotaLimitExceeded error = common.NewMessage("Wallet quota limit exceeded")
)

func (topUp *TopUp) Insert() error {
	var err error
	err = DB.Create(topUp).Error
	return err
}

func topUpQuotaMaxCurrent(creditedQuota int) (int, error) {
	if creditedQuota <= 0 || creditedQuota > common.MaxWalletQuota {
		return 0, ErrInvalidTopUpQuota
	}
	return common.MaxWalletQuota - creditedQuota, nil
}

// ValidateTopUpQuotaCapacity performs the user-facing pre-payment check. The
// settlement path repeats the same invariant with an atomic conditional
// update, because the wallet balance can change after checkout creation.
func ValidateTopUpQuotaCapacity(userId int, creditedQuota int) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	var user User
	if err := DB.Select("quota").Where("id = ?", userId).First(&user).Error; err != nil {
		return err
	}
	if user.Quota > maxCurrentQuota {
		return ErrTopUpQuotaLimitExceeded
	}
	return nil
}

// creditTopUpQuota atomically enforces the wallet ceiling while adding quota.
// Keeping the predicate and increment in one UPDATE prevents two
// concurrent callbacks from both passing a separate read/check.
func creditTopUpQuota(tx *gorm.DB, userId int, creditedQuota int, updates map[string]any) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	updateFields := make(map[string]any, len(updates)+1)
	maps.Copy(updateFields, updates)
	updateFields["quota"] = gorm.Expr("quota + ?", creditedQuota)

	result := tx.Model(&User{}).
		Where("id = ? AND quota <= ?", userId, maxCurrentQuota).
		Updates(updateFields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}

	var count int64
	if err := tx.Model(&User{}).Where("id = ?", userId).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return ErrTopUpQuotaLimitExceeded
}

func (topUp *TopUp) Update() error {
	var err error
	err = DB.Save(topUp).Error
	return err
}

func GetTopUpById(id int) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("id = ?", id).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func GetTopUpByTradeNo(tradeNo string) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("trade_no = ?", tradeNo).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func UpdatePendingTopUpStatus(tradeNo string, expectedPaymentProvider string, targetStatus string) error {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	return DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if expectedPaymentProvider != "" && topUp.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}

		topUp.Status = targetStatus
		return tx.Save(topUp).Error
	})
}

// lockPendingTopUp locks a pending top-up order row inside tx and verifies it
// belongs to provider. alreadyDone reports an idempotent duplicate (the order
// was settled earlier); the returned row stays locked for the rest of the
// transaction.
func lockPendingTopUp(tx *gorm.DB, tradeNo string, provider string) (topUp *TopUp, alreadyDone bool, err error) {
	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}
	topUp = &TopUp{}
	if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
		return nil, false, ErrTopUpNotFound
	}
	if topUp.PaymentProvider != provider {
		return nil, false, ErrPaymentMethodMismatch
	}
	if topUp.Status == common.TopUpStatusSuccess {
		return topUp, true, nil
	}
	if topUp.Status != common.TopUpStatusPending {
		return nil, false, ErrTopUpStatusInvalid
	}
	return topUp, false, nil
}

// completeTopUp marks a pending top-up order complete and credits its quota
// inside tx. Callers set provider-specific fields on topUp first. For orders
// with a quota stored at creation the write below is idempotent; legacy
// orders get their computed fallback recorded here.
func completeTopUp(tx *gorm.DB, topUp *TopUp, quotaToAdd int) error {
	topUp.CompleteTime = common.GetTimestamp()
	topUp.Status = common.TopUpStatusSuccess
	topUp.CreditedQuota = int64(quotaToAdd)
	if err := tx.Save(topUp).Error; err != nil {
		return err
	}
	return creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil)
}

// topUpGroupRatioForUser returns the recharge multiplier of the user's
// current pricing group, defaulting to 1 when the user, its group, or the
// configured ratio is unknown or invalid. The read goes through tx so the
// ratio stays stable under the order row lock and single-connection
// databases cannot deadlock on a second connection. It is only used to settle
// legacy orders that predate the stored credited quota.
func topUpGroupRatioForUser(tx *gorm.DB, userId int) float64 {
	var group string
	if err := tx.Model(&User{}).Where("id = ?", userId).Select(commonGroupCol).Find(&group).Error; err != nil {
		return 1
	}
	ratio := common.GetTopupGroupRatio(group)
	if ratio <= 0 {
		return 1
	}
	return ratio
}

// topUpCreditedQuota returns the wallet quota credited for a stored top-up
// amount under the user's current pricing-group recharge multiplier. The
// stored amount is already normalized to display units at order creation.
// It is only used for legacy orders without a quota stored at creation time.
func topUpCreditedQuota(tx *gorm.DB, userId int, amount int64) (int, error) {
	quota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(amount).
			Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
			Mul(decimal.NewFromFloat(topUpGroupRatioForUser(tx, userId))),
	)
	if err != nil || quota <= 0 {
		return 0, ErrInvalidTopUpQuota
	}
	return quota, nil
}

// RechargeEpay 原子完成易支付订单：订单行锁、状态校验、成功更新与用户额度增加
// 在同一个事务内完成，因此同一订单的并发/重复回调（包括多实例部署下）最多充值一次。
// alreadyDone=true 表示订单此前已完成，本次为幂等重复回调。
// 进程内的 LockOrder 只是优化，正确性由本函数的数据库行锁保证。
func RechargeEpay(tradeNo string, actualPaymentMethod string, callerIp string) (alreadyDone bool, err error) {
	if tradeNo == "" {
		return false, errors.New("payment order number not provided")
	}

	var quotaToAdd int
	topUp := &TopUp{}
	err = DB.Transaction(func(tx *gorm.DB) error {
		locked, done, settleErr := lockPendingTopUp(tx, tradeNo, PaymentProviderEpay)
		if settleErr != nil {
			return settleErr
		}
		topUp = locked
		if done {
			alreadyDone = true
			return nil
		}
		if actualPaymentMethod != "" && topUp.PaymentMethod != actualPaymentMethod {
			topUp.PaymentMethod = actualPaymentMethod
		}
		// Credit the quota promised at order creation. Only legacy orders
		// without a stored quote fall back to the group ratio in effect now.
		quotaToAdd = int(topUp.CreditedQuota)
		if quotaToAdd <= 0 {
			var quotaErr error
			quotaToAdd, quotaErr = topUpCreditedQuota(tx, topUp.UserId, topUp.Amount)
			if quotaErr != nil {
				return quotaErr
			}
		}
		return completeTopUp(tx, topUp, quotaToAdd)
	})
	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) && !errors.Is(err, ErrPaymentMethodMismatch) && !errors.Is(err, ErrTopUpStatusInvalid) {
			common.SysError(common.LogText("epay topup failed: %s", err.Error()))
		}
		return false, err
	}
	if alreadyDone {
		return true, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("epay topup"))

	common.SysLog(common.LogText("Epay top-up succeeded trade_no=%s user_id=%d quota_to_add=%d money=%.2f", topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money))
	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentProviderEpay)
	return false, nil
}

// topUpQueryWindowSeconds 限制充值记录查询的时间窗口（秒）。
const topUpQueryWindowSeconds int64 = 30 * 24 * 60 * 60

// topUpQueryCutoff 返回允许查询的最早 create_time（秒级 Unix 时间戳）。
func topUpQueryCutoff() int64 {
	return common.GetTimestamp() - topUpQueryWindowSeconds
}

func GetUserTopUps(userId int, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	cutoff := topUpQueryCutoff()

	// Get total count within transaction
	err = tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, cutoff).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated topups within same transaction
	err = tx.Where("user_id = ? AND create_time >= ?", userId, cutoff).Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// GetAllTopUps 获取全平台的充值记录（管理员使用，不限制时间窗口）
func GetAllTopUps(pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	if err = tx.Model(&TopUp{}).Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// searchTopUpCountHardLimit 搜索充值记录时 COUNT 的安全上限，
// 防止对超大表执行无界 COUNT 触发 DoS。
const searchTopUpCountHardLimit = 10000

// SearchUserTopUps 按订单号搜索某用户的充值记录
func SearchUserTopUps(userId int, keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, topUpQueryCutoff())
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to count search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// SearchAllTopUps 按订单号搜索全平台充值记录（管理员使用，不限制时间窗口）
func SearchAllTopUps(keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{})
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to count search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// ManualCompleteTopUp 管理员手动完成订单并给用户充值
func ManualCompleteTopUp(tradeNo string, callerIp string) error {
	if tradeNo == "" {
		return common.NewMessage("Order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var userId int
	var quotaToAdd int
	var payMoney float64
	var paymentMethod string

	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		// 行级锁，避免并发补单
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return common.NewMessage("Top-up order does not exist")
		}

		// 幂等处理：已成功直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return common.NewMessage("Order is not pending payment and cannot be completed")
		}

		// 应充值额度优先使用下单时记录的承诺额度；仅历史遗留订单（无记录）
		// 才按当前倍率换算：
		// - 微信支付订单：Amount 为支付金额（分），按 wechatPayQuotaForAmount 换算
		// - 易支付订单：Amount 为额度数量，* QuotaPerUnit 后再乘定价分组充值倍率
		quotaToAdd = int(topUp.CreditedQuota)
		if quotaToAdd <= 0 {
			var quotaErr error
			if topUp.PaymentProvider == PaymentProviderWechatPay {
				quotaToAdd, quotaErr = wechatPayQuotaForAmount(topUp.Amount, topUpGroupRatioForUser(tx, topUp.UserId))
			} else {
				quotaToAdd, quotaErr = topUpCreditedQuota(tx, topUp.UserId, topUp.Amount)
			}
			if quotaErr != nil || quotaToAdd <= 0 {
				return ErrInvalidTopUpQuota
			}
		}

		// 标记完成
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		topUp.CreditedQuota = int64(quotaToAdd)
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		// 增加用户额度（立即写库，保持一致性）
		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}

		userId = topUp.UserId
		payMoney = topUp.Money
		paymentMethod = topUp.PaymentMethod
		return nil
	})

	if err != nil {
		return err
	}

	// 事务外记录日志，避免阻塞
	syncCreditUserQuotaCache(userId, quotaToAdd, common.LogText("manual topup"))
	RecordTopupLog(userId, common.NewMessage("Administrator completed the order, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", payMoney)}), callerIp, paymentMethod, "admin")
	return nil
}

// wechatPayQuotaForAmount converts a WeChat Pay top-up amount in cents into
// the credited wallet quota (guantou coins). Top-up amounts are whole CNY
// yuan (an integer multiple of 100 cents) and one yuan credits one coin, so
// the conversion is exact: quota = yuan * groupRatio.
func wechatPayQuotaForAmount(amountCents int64, groupRatio float64) (int, error) {
	if amountCents <= 0 || amountCents%100 != 0 {
		return 0, ErrInvalidTopUpQuota
	}
	quota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(amountCents).Div(decimal.NewFromInt(100)).
			Mul(decimal.NewFromFloat(groupRatio)),
	)
	if err != nil || quota <= 0 {
		return 0, ErrInvalidTopUpQuota
	}
	return quota, nil
}

// RechargeWechatPay atomically completes a WeChat Pay top-up order. The
// database row lock plus the pending-status check guarantee a single credit
// per order across duplicate callbacks and concurrent query sweeps, in the
// same way as RechargeEpay. paidAmountCents is the amount WeChat Pay reports
// (callback resource or order query) and must match the locally stored amount,
// so a mismatched notification cannot credit the wrong quota. alreadyDone
// reports an idempotent duplicate.
func RechargeWechatPay(tradeNo string, transactionId string, paidAmountCents int64, callerIp string) (alreadyDone bool, err error) {
	if tradeNo == "" {
		return false, errors.New("payment order number not provided")
	}

	var quotaToAdd int
	topUp := &TopUp{}
	err = DB.Transaction(func(tx *gorm.DB) error {
		locked, done, settleErr := lockPendingTopUp(tx, tradeNo, PaymentProviderWechatPay)
		if settleErr != nil {
			return settleErr
		}
		topUp = locked
		if done {
			alreadyDone = true
			return nil
		}
		if paidAmountCents != topUp.Amount {
			return ErrTopUpAmountMismatch
		}

		// Credit the quota promised at order creation. Only legacy orders
		// without a stored quote fall back to the group ratio in effect now.
		quotaToAdd = int(topUp.CreditedQuota)
		if quotaToAdd <= 0 {
			var quotaErr error
			quotaToAdd, quotaErr = wechatPayQuotaForAmount(topUp.Amount, topUpGroupRatioForUser(tx, topUp.UserId))
			if quotaErr != nil {
				return quotaErr
			}
		}

		topUp.TransactionId = transactionId
		return completeTopUp(tx, topUp, quotaToAdd)
	})
	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) && !errors.Is(err, ErrPaymentMethodMismatch) && !errors.Is(err, ErrTopUpStatusInvalid) {
			common.SysError(common.LogText("wechatpay topup failed trade_no=%s: %s", tradeNo, err.Error()))
		}
		return false, err
	}
	if alreadyDone {
		return true, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("wechatpay topup"))

	common.SysLog(common.LogText("WeChat Pay top-up succeeded trade_no=%s transaction_id=%s user_id=%d quota_to_add=%d money=%.2f", topUp.TradeNo, transactionId, topUp.UserId, quotaToAdd, topUp.Money))
	RecordTopupLog(topUp.UserId, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "WeChat Pay", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentProviderWechatPay)
	return false, nil
}

// ListPendingWechatPayTopUps returns pending WeChat Pay top-up orders created
// inside the given window, oldest first, capped at limit. It feeds the
// background query sweep.
func ListPendingWechatPayTopUps(createdAfter int64, createdBefore int64, limit int) ([]*TopUp, error) {
	var topUps []*TopUp
	err := DB.Where("payment_provider = ? AND status = ? AND create_time > ? AND create_time < ?",
		PaymentProviderWechatPay, common.TopUpStatusPending, createdAfter, createdBefore).
		Order("id asc").
		Limit(limit).
		Find(&topUps).Error
	return topUps, err
}
