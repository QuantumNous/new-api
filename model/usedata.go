package model

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// QuotaData 柱状图数据
type QuotaData struct {
	Id                  int    `json:"id"`
	UserID              int    `json:"user_id" gorm:"index"`
	Username            string `json:"username" gorm:"index:idx_qdt_model_user_name,priority:2;size:64;default:''"`
	ModelName           string `json:"model_name" gorm:"index:idx_qdt_model_user_name,priority:1;size:64;default:''"`
	CreatedAt           int64  `json:"created_at" gorm:"bigint;index:idx_qdt_created_at,priority:2"`
	UseGroup            string `json:"use_group" gorm:"index;size:64;default:''"`
	TokenID             int    `json:"token_id" gorm:"index;default:0"`
	ChannelID           int    `json:"channel_id" gorm:"index;default:0"`
	NodeName            string `json:"node_name" gorm:"index;size:64;default:''"`
	TokenUsed           int    `json:"token_used" gorm:"default:0"`
	Count               int    `json:"count" gorm:"default:0"`
	Quota               int    `json:"quota" gorm:"default:0"`
	CacheReadTokens     int64  `json:"cache_read_tokens" gorm:"default:0"`
	CacheCreationTokens int64  `json:"cache_creation_tokens" gorm:"default:0"`
	// Keep the numerator paired with its denominator. A rolling upgrade can
	// append to an hourly row whose older cache reads have no input count.
	InputTokens         int64 `json:"input_tokens" gorm:"default:0"`
	CacheRateReadTokens int64 `json:"cache_rate_read_tokens" gorm:"default:0"`
}

type QuotaDataLogParams struct {
	UserID              int
	Username            string
	ModelName           string
	Quota               int
	CreatedAt           int64
	TokenUsed           int
	InputTokens         int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	UseGroup            string
	TokenID             int
	ChannelID           int
	NodeName            string
}

// StartQuotaDataUpdater uses one writer for periodic and final saves. Its
// shutdown budget includes a write that was already running at SIGTERM.
func StartQuotaDataUpdater() func(context.Context) error {
	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			saveQuotaDataCache(ctx)
			select {
			case <-stop:
				saveQuotaDataCache(ctx)
				return
			case <-time.After(time.Duration(max(1, common.DataExportInterval)) * time.Minute):
			}
		}
	}()
	return func(deadline context.Context) error {
		defer cancel()
		close(stop)
		return common.WaitForShutdown(deadline, done)
	}
}

var CacheQuotaData = make(map[string]*QuotaData)
var CacheQuotaDataLock = sync.Mutex{}

func logQuotaDataCache(quotaData *QuotaData) {
	key := fmt.Sprintf("%d\x00%s\x00%s\x00%d\x00%s\x00%d\x00%d\x00%s",
		quotaData.UserID,
		quotaData.Username,
		quotaData.ModelName,
		quotaData.CreatedAt,
		quotaData.UseGroup,
		quotaData.TokenID,
		quotaData.ChannelID,
		quotaData.NodeName,
	)
	count := quotaData.Count
	quota := quotaData.Quota
	tokenUsed := quotaData.TokenUsed
	cachedQuotaData, ok := CacheQuotaData[key]
	if ok {
		cachedQuotaData.Count += count
		cachedQuotaData.Quota += quota
		cachedQuotaData.TokenUsed += tokenUsed
		cachedQuotaData.CacheReadTokens += quotaData.CacheReadTokens
		cachedQuotaData.CacheCreationTokens += quotaData.CacheCreationTokens
		cachedQuotaData.InputTokens += quotaData.InputTokens
		cachedQuotaData.CacheRateReadTokens += quotaData.CacheRateReadTokens
		quotaData = cachedQuotaData
	}
	CacheQuotaData[key] = quotaData
}

func LogQuotaData(params QuotaDataLogParams) {
	// 只精确到小时
	createdAt := params.CreatedAt - (params.CreatedAt % 3600)
	quotaData := &QuotaData{
		UserID:              params.UserID,
		Username:            params.Username,
		ModelName:           params.ModelName,
		CreatedAt:           createdAt,
		UseGroup:            params.UseGroup,
		TokenID:             params.TokenID,
		ChannelID:           params.ChannelID,
		NodeName:            params.NodeName,
		Count:               1,
		Quota:               params.Quota,
		TokenUsed:           params.TokenUsed,
		CacheReadTokens:     max(0, params.CacheReadTokens),
		CacheCreationTokens: max(0, params.CacheCreationTokens),
	}
	if params.InputTokens > 0 && params.CacheReadTokens >= 0 && params.CacheReadTokens <= params.InputTokens {
		quotaData.InputTokens = params.InputTokens
		quotaData.CacheRateReadTokens = params.CacheReadTokens
	}

	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	logQuotaDataCache(quotaData)
}

func saveQuotaDataCache(ctx context.Context) {
	if ctx.Err() != nil || !common.DataExportEnabled {
		return
	}
	// A blocked save must not hold up request completion during HTTP drain.
	CacheQuotaDataLock.Lock()
	pending := CacheQuotaData
	CacheQuotaData = make(map[string]*QuotaData)
	CacheQuotaDataLock.Unlock()

	saved := 0
	for _, quotaData := range pending {
		if ctx.Err() != nil {
			return
		}
		db := DB.WithContext(ctx)
		// Each entry increments count, so an unchanged row cannot be a match.
		result := db.Table("quota_data").
			Where("user_id = ? and username = ? and model_name = ? and created_at = ? and use_group = ? and token_id = ? and channel_id = ? and node_name = ?",
				quotaData.UserID, quotaData.Username, quotaData.ModelName, quotaData.CreatedAt, quotaData.UseGroup, quotaData.TokenID, quotaData.ChannelID, quotaData.NodeName).
			Updates(map[string]any{
				"count":                  gorm.Expr("count + ?", quotaData.Count),
				"quota":                  gorm.Expr("quota + ?", quotaData.Quota),
				"token_used":             gorm.Expr("token_used + ?", quotaData.TokenUsed),
				"cache_read_tokens":      gorm.Expr("cache_read_tokens + ?", quotaData.CacheReadTokens),
				"cache_creation_tokens":  gorm.Expr("cache_creation_tokens + ?", quotaData.CacheCreationTokens),
				"input_tokens":           gorm.Expr("input_tokens + ?", quotaData.InputTokens),
				"cache_rate_read_tokens": gorm.Expr("cache_rate_read_tokens + ?", quotaData.CacheRateReadTokens),
			})
		if result.Error == nil && result.RowsAffected == 0 {
			result = db.Table("quota_data").Create(quotaData)
		}
		if result.Error != nil {
			common.SysError(common.LogText("failed to save dashboard data: %v", result.Error))
			continue
		}
		saved++
	}
	if saved > 0 {
		common.SysLog(common.LogText("saved dashboard data, %d records", saved))
	}
}

const quotaDataTotals = "sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, " +
	"sum(cache_read_tokens) as cache_read_tokens, sum(cache_creation_tokens) as cache_creation_tokens, " +
	"sum(input_tokens) as input_tokens, sum(cache_rate_read_tokens) as cache_rate_read_tokens"

func GetQuotaDataByUsername(username string, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	err = DB.Table("quota_data").
		Select("user_id, username, model_name, created_at, "+quotaDataTotals).
		Where("username = ? and created_at >= ? and created_at <= ?", username, startTime, endTime).
		Group("user_id, username, model_name, created_at").
		Find(&quotaData).Error
	return quotaData, err
}

func GetQuotaDataByUserId(userId int, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	err = DB.Table("quota_data").
		Select("user_id, username, model_name, created_at, "+quotaDataTotals).
		Where("user_id = ? and created_at >= ? and created_at <= ?", userId, startTime, endTime).
		Group("user_id, username, model_name, created_at").
		Find(&quotaData).Error
	return quotaData, err
}

func GetQuotaDataGroupByUser(startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	err = DB.Table("quota_data").
		Select("username, created_at, "+quotaDataTotals).
		Where("created_at >= ? and created_at <= ?", startTime, endTime).
		Group("username, created_at").
		Find(&quotaData).Error
	return quotaData, err
}

func GetAllQuotaDates(startTime int64, endTime int64, username string) (quotaData []*QuotaData, err error) {
	if username != "" {
		return GetQuotaDataByUsername(username, startTime, endTime)
	}
	err = DB.Table("quota_data").
		Select("model_name, created_at, "+quotaDataTotals).
		Where("created_at >= ? and created_at <= ?", startTime, endTime).
		Group("model_name, created_at").
		Find(&quotaData).Error
	return quotaData, err
}
