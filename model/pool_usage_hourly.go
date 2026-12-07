package model

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// pool_usage_hourly (docs/vendor-pool-pg-contract.md section 5.3) sums
// pool_request_logs by (hour, key, model). Deploy SQL 02d creates it; New API
// never creates or migrates it. The master node rewrites the rows of source 0
// from pool_request_logs every five minutes; rows of source 1 are written once
// by a backfill script and never touched here. Nothing here ever deletes old
// rows: the table keeps five years and is cleaned up by hand.
const poolUsageHourlyTable = "pool_usage_hourly"

// Sources of pool_usage_hourly rows.
const (
	PoolUsageSourceLog      = 0
	PoolUsageSourceBackfill = 1
)

// Options of the summary job (unix seconds).
const (
	// PoolUsageHourlyWatermarkKey is where the next run starts at the latest:
	// the end of the last successful run minus the lookback.
	PoolUsageHourlyWatermarkKey = "PoolUsageHourlyWatermark"
	// PoolUsageHourlyLastRunAtKey is when the last run succeeded, shown as
	// "data updated at".
	PoolUsageHourlyLastRunAtKey = "PoolUsageHourlyLastRunAt"
)

const (
	// poolUsageLookback is how far back every run recounts, for late rows.
	poolUsageLookback = 3 * time.Hour
	// poolUsageRetention is how long pool_request_logs keeps rows; a run never
	// starts before it.
	poolUsageRetention = 30 * 24 * time.Hour
	poolUsageBatch     = 24 * time.Hour
	// poolUsageAdvisoryLock keeps two masters from summing at once (PostgreSQL).
	poolUsageAdvisoryLock int64 = 0x706f6f6c5f757361 // "pool_usa"
)

// Cloud types of supplier channels, as the gateway and pool_model_map name them.
const (
	PoolCloudAWS       = "aws"
	PoolCloudAzure     = "azure"
	PoolCloudGCP       = "gcp"
	PoolCloudAnthropic = "anthropic"
	PoolCloudVercel    = "vercel"
	// PoolCloudOpenRouter is an OpenRouter API key; the upstream model of its
	// pool_model_map rows is an OpenRouter model slug.
	PoolCloudOpenRouter = "openrouter"
)

// poolCloudTypes maps the channel types of supplier keys to their cloud type.
var poolCloudTypes = []struct {
	channelType int
	cloudType   string
}{
	{constant.ChannelTypeAws, PoolCloudAWS},
	{constant.ChannelTypeAzure, PoolCloudAzure},
	{constant.ChannelTypeVertexAi, PoolCloudGCP},
	{constant.ChannelTypeAnthropic, PoolCloudAnthropic},
	{constant.ChannelTypeVercelAIGateway, PoolCloudVercel},
	{constant.ChannelTypeOpenRouter, PoolCloudOpenRouter},
}

// PoolCloudType is the cloud type of a supplier key's channel type, or "".
func PoolCloudType(channelType int) string {
	for _, entry := range poolCloudTypes {
		if entry.channelType == channelType {
			return entry.cloudType
		}
	}
	return ""
}

// poolCloudTypeSQL is PoolCloudType of column in SQL; NULL is "".
func poolCloudTypeSQL(column string) string {
	var sql strings.Builder
	sql.WriteString("CASE " + column)
	for _, entry := range poolCloudTypes {
		fmt.Fprintf(&sql, " WHEN %d THEN '%s'", entry.channelType, entry.cloudType)
	}
	sql.WriteString(" ELSE '' END")
	return sql.String()
}

// poolChannelTypesOf returns the channel types of a cloud type.
func poolChannelTypesOf(cloudType string) []int {
	types := make([]int, 0, 1)
	for _, entry := range poolCloudTypes {
		if entry.cloudType == cloudType {
			types = append(types, entry.channelType)
		}
	}
	return types
}

// PoolUsageHourlyTableExists reports whether deploy SQL 02d has created
// pool_usage_hourly.
func PoolUsageHourlyTableExists() bool {
	return DB.Migrator().HasTable(poolUsageHourlyTable)
}

// PoolUsageReady reports whether the usage routes can read
// pool_usage_hourly: the table is there and the main database is one the SQL
// is written for. Otherwise they answer as if it were empty.
func PoolUsageReady() bool {
	_, supported := poolUsageHourSQL()
	return supported && PoolUsageHourlyTableExists()
}

// PoolUsageRefresh is what one run of the summary job did.
type PoolUsageRefresh struct {
	// Skipped is "" for a run that summed, "table_missing" when
	// pool_usage_hourly or pool_request_logs is not there, "locked" when
	// another node holds the lock, or "unsupported_database".
	Skipped  string
	From, To time.Time
	Batches  int
}

// poolUsageHourSQL truncates pool_request_logs.created_at to the UTC hour.
// SQLite stores times as text in the driver's format; the result is the text
// the driver writes for a whole UTC hour, so it compares and reads back as
// the parameters and rows written from Go.
func poolUsageHourSQL() (string, bool) {
	switch common.MainDatabaseType() {
	case common.DatabaseTypePostgreSQL:
		return "date_trunc('hour', created_at, 'UTC')", true
	case common.DatabaseTypeSQLite:
		return "strftime('%Y-%m-%d %H:00:00+00:00', created_at)", true
	default:
		return "", false
	}
}

// RefreshPoolUsageHourly recounts the rows of source 0 of [from, to): to is
// the hour after now's (the hour in progress is counted too), from is the
// earlier of three hours before now's hour and the watermark, but never more
// than 30 days back; with no watermark yet it is 30 days back. A range of
// more than a day is done one day per transaction. Each transaction deletes
// the rows of source 0 in its range and sums pool_request_logs into it again;
// rows of source 1 are never touched. On success the watermark becomes
// to - 3h and the last run time now.
func RefreshPoolUsageHourly(now time.Time) (PoolUsageRefresh, error) {
	var result PoolUsageRefresh
	hourSQL, ok := poolUsageHourSQL()
	if !ok {
		result.Skipped = "unsupported_database"
		return result, nil
	}
	if !PoolUsageHourlyTableExists() || !PoolRequestLogsTableExists() {
		result.Skipped = "table_missing"
		return result, nil
	}
	now = now.UTC()
	hour := now.Truncate(time.Hour)
	result.To = hour.Add(time.Hour)
	result.From = hour.Add(-poolUsageLookback)
	// The oldest hour pool_request_logs still holds in full.
	floor := now.Add(-poolUsageRetention)
	if truncated := floor.Truncate(time.Hour); truncated.Before(floor) {
		floor = truncated.Add(time.Hour)
	}
	watermark, found, err := readPoolUsageOption(PoolUsageHourlyWatermarkKey)
	if err != nil {
		return result, err
	}
	if !found {
		result.From = floor
	} else if mark := time.Unix(watermark, 0).UTC().Truncate(time.Hour); mark.Before(result.From) {
		result.From = mark
	}
	if result.From.Before(floor) {
		result.From = floor
	}

	insert := poolUsageInsertSQL(hourSQL)
	for start := result.From; start.Before(result.To); {
		end := start.Add(poolUsageBatch)
		if end.After(result.To) {
			end = result.To
		}
		locked := true
		err := DB.Transaction(func(tx *gorm.DB) error {
			if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
				if err := tx.Raw("SELECT pg_try_advisory_xact_lock(?)", poolUsageAdvisoryLock).Scan(&locked).Error; err != nil {
					return err
				}
				if !locked {
					return nil
				}
			}
			if err := tx.Exec("DELETE FROM pool_usage_hourly WHERE source = ? AND hour_start >= ? AND hour_start < ?",
				PoolUsageSourceLog, start, end).Error; err != nil {
				return err
			}
			return tx.Exec(insert, start, end).Error
		})
		if err != nil {
			return result, fmt.Errorf("sum pool usage of [%s, %s): %w", start.Format(time.RFC3339), end.Format(time.RFC3339), err)
		}
		if !locked {
			result.Skipped = "locked"
			return result, nil
		}
		result.Batches++
		start = end
	}
	err = writePoolUsageOptions(map[string]int64{
		PoolUsageHourlyWatermarkKey: result.To.Add(-poolUsageLookback).Unix(),
		PoolUsageHourlyLastRunAtKey: now.Unix(),
	})
	return result, err
}

// poolUsageInsertSQL sums pool_request_logs of created_at in [?, ?) by
// (hour, channel_id, model); updated_at is the database clock. supplier_id
// and quota_group_id are those of the group's newest row; cloud_type and
// region come from the key's channel (empty when it is gone).
func poolUsageInsertSQL(hourSQL string) string {
	clock := "CURRENT_TIMESTAMP"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		clock = "now()"
	}
	return `INSERT INTO pool_usage_hourly (hour_start, channel_id, model, source, supplier_id, quota_group_id,
	cloud_type, region, requests, success, rate_limited, errors, input_tokens, output_tokens,
	cache_read_tokens, cache_write_tokens, list_cost_usd, updated_at)
SELECT g.hour_start, g.channel_id, g.model, ` + strconv.Itoa(PoolUsageSourceLog) + `, g.supplier_id, g.quota_group_id,
	` + poolCloudTypeSQL("c.type") + `, COALESCE(c.pool_region, ''),
	g.requests, g.success, g.rate_limited, g.errors, g.input_tokens, g.output_tokens,
	g.cache_read_tokens, g.cache_write_tokens, g.list_cost_usd, ` + clock + `
FROM (
	SELECT t.hour_start, t.channel_id, t.model,
		MAX(CASE WHEN t.rn = 1 THEN t.supplier_id END) AS supplier_id,
		MAX(CASE WHEN t.rn = 1 THEN t.quota_group_id END) AS quota_group_id,
		COUNT(*) AS requests,
		SUM(CASE WHEN t.outcome = 'ok' THEN 1 ELSE 0 END) AS success,
		SUM(CASE WHEN t.outcome = 'rate_limited' THEN 1 ELSE 0 END) AS rate_limited,
		SUM(CASE WHEN t.outcome = 'ok' OR t.outcome = 'rate_limited' THEN 0 ELSE 1 END) AS errors,
		SUM(t.input_tokens) AS input_tokens, SUM(t.output_tokens) AS output_tokens,
		SUM(t.cache_read_tokens) AS cache_read_tokens, SUM(t.cache_write_tokens) AS cache_write_tokens,
		SUM(t.list_cost_usd) AS list_cost_usd
	FROM (
		SELECT ` + hourSQL + ` AS hour_start, channel_id, model, supplier_id, quota_group_id, outcome,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, list_cost_usd,
			ROW_NUMBER() OVER (PARTITION BY ` + hourSQL + `, channel_id, model ORDER BY created_at DESC, id DESC) AS rn
		FROM pool_request_logs
		WHERE created_at >= ? AND created_at < ?
	) t
	GROUP BY t.hour_start, t.channel_id, t.model
) g
LEFT JOIN channels c ON c.id = g.channel_id`
}

// readPoolUsageOption reads an integer option of the summary job straight
// from the options table, so every node sees what the master wrote.
func readPoolUsageOption(key string) (int64, bool, error) {
	var options []Option
	if err := DB.Where(&Option{Key: key}).Limit(1).Find(&options).Error; err != nil {
		return 0, false, err
	}
	if len(options) == 0 {
		return 0, false, nil
	}
	value, err := strconv.ParseInt(strings.TrimSpace(options[0].Value), 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("invalid %s option value", key)
	}
	return value, true, nil
}

func writePoolUsageOptions(values map[string]int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		for key, value := range values {
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "key"}},
				DoUpdates: clause.AssignmentColumns([]string{"value"}),
			}).Create(&Option{Key: key, Value: strconv.FormatInt(value, 10)}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// PoolUsageHourlyLastRunAt is when the summary job last succeeded (unix
// seconds), or nil before its first run.
func PoolUsageHourlyLastRunAt() (*int64, error) {
	value, found, err := readPoolUsageOption(PoolUsageHourlyLastRunAtKey)
	if err != nil || !found {
		return nil, err
	}
	return &value, nil
}

// Summary levels of the usage routes (the dim parameter).
const (
	PoolUsageDimKey   = "key"
	PoolUsageDimGroup = "group"
	PoolUsageDimAll   = "all"
)

// PoolUsageFilter selects pool_usage_hourly rows. Zero values do not filter,
// except QuotaGroupId: nil does not filter and 0 selects the rows of no
// group. Start and End bound hour_start, [Start, End).
type PoolUsageFilter struct {
	SupplierId   int64
	ChannelIds   []int64
	QuotaGroupId *int64
	Model        string
	CloudType    string
	Region       string
	Start, End   time.Time
}

// PoolUsageQuery is a filter summed by period (an hour, or a day of UTC+8)
// at one level: per key, per quota group or all together, and by model when
// SplitModel.
type PoolUsageQuery struct {
	PoolUsageFilter
	Day        bool
	Dim        string
	SplitModel bool
}

// PoolUsageSums are the summed columns of pool_usage_hourly.
type PoolUsageSums struct {
	Requests         int64   `json:"requests" gorm:"column:requests"`
	Success          int64   `json:"success" gorm:"column:success"`
	RateLimited      int64   `json:"rate_limited" gorm:"column:rate_limited"`
	Errors           int64   `json:"errors" gorm:"column:errors"`
	InputTokens      int64   `json:"input_tokens" gorm:"column:input_tokens"`
	OutputTokens     int64   `json:"output_tokens" gorm:"column:output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens" gorm:"column:cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens" gorm:"column:cache_write_tokens"`
	ListCostUsd      float64 `json:"list_cost_usd" gorm:"column:list_cost_usd"`
}

// Add adds other to sums.
func (sums *PoolUsageSums) Add(other PoolUsageSums) {
	sums.Requests += other.Requests
	sums.Success += other.Success
	sums.RateLimited += other.RateLimited
	sums.Errors += other.Errors
	sums.InputTokens += other.InputTokens
	sums.OutputTokens += other.OutputTokens
	sums.CacheReadTokens += other.CacheReadTokens
	sums.CacheWriteTokens += other.CacheWriteTokens
	sums.ListCostUsd += other.ListCostUsd
}

// PoolUsageRow is one period of one key (dim key), one quota group (dim
// group) or everything (dim all), and of one model when SplitModel. For dim
// key, QuotaGroupId, CloudType and Region are those of the key's latest hour
// in the period. KeyCount (dim group and all) counts the distinct keys.
type PoolUsageRow struct {
	PeriodStart  int64  `gorm:"column:period_start"`
	ChannelId    int64  `gorm:"column:channel_id"`
	QuotaGroupId int64  `gorm:"column:quota_group_id"`
	CloudType    string `gorm:"column:cloud_type"`
	Region       string `gorm:"column:region"`
	Model        string `gorm:"column:model"`
	KeyCount     int64  `gorm:"column:key_count"`
	PoolUsageSums
	MinSource int `gorm:"column:min_source"`
	MaxSource int `gorm:"column:max_source"`
}

// PoolUsageTotal sums the rows of one key (dim key), one quota group (dim
// group) or all of them (dim all, DimId 0). RowCount is how many rows.
type PoolUsageTotal struct {
	DimId    int64 `gorm:"column:dim_id"`
	RowCount int64 `gorm:"column:row_count"`
	PoolUsageSums
}

const poolUsageSumColumns = "requests, success, rate_limited, errors, input_tokens, output_tokens, " +
	"cache_read_tokens, cache_write_tokens, list_cost_usd"

func poolUsageSumsSQL(prefix string) string {
	columns := strings.Split(poolUsageSumColumns, ", ")
	for i, column := range columns {
		columns[i] = "COALESCE(SUM(" + prefix + column + "), 0) AS " + column
	}
	return strings.Join(columns, ", ")
}

// poolUsagePeriodSQL is the start of the period of hour_start in unix
// seconds: the hour, or the day of UTC+8 (China has no daylight saving time,
// so Asia/Shanghai and a fixed +8 hours agree).
func poolUsagePeriodSQL(day bool) string {
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		if day {
			return "CAST(EXTRACT(EPOCH FROM (date_trunc('day', h.hour_start AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai')) AS BIGINT)"
		}
		return "CAST(EXTRACT(EPOCH FROM h.hour_start) AS BIGINT)"
	}
	if day {
		return "((CAST(strftime('%s', h.hour_start) AS INTEGER) + 28800) / 86400) * 86400 - 28800"
	}
	return "CAST(strftime('%s', h.hour_start) AS INTEGER)"
}

// where is the filter's condition on pool_usage_hourly h. Times are passed in
// UTC so SQLite, which stores them as text, compares them in order.
func (filter PoolUsageFilter) where() (string, []any) {
	conditions := []string{"h.hour_start >= ?", "h.hour_start < ?"}
	args := []any{filter.Start.UTC(), filter.End.UTC()}
	if filter.SupplierId > 0 {
		conditions, args = append(conditions, "h.supplier_id = ?"), append(args, filter.SupplierId)
	}
	if len(filter.ChannelIds) > 0 {
		conditions, args = append(conditions, "h.channel_id IN ?"), append(args, filter.ChannelIds)
	}
	if filter.QuotaGroupId != nil {
		conditions, args = append(conditions, "h.quota_group_id = ?"), append(args, *filter.QuotaGroupId)
	}
	if filter.Model != "" {
		conditions, args = append(conditions, "h.model = ?"), append(args, filter.Model)
	}
	if filter.CloudType != "" {
		conditions, args = append(conditions, "h.cloud_type = ?"), append(args, filter.CloudType)
	}
	if filter.Region != "" {
		conditions, args = append(conditions, "h.region = ?"), append(args, filter.Region)
	}
	return strings.Join(conditions, " AND "), args
}

// dimColumn is the column the query sums by, besides the period and model.
func (query PoolUsageQuery) dimColumn() string {
	switch query.Dim {
	case PoolUsageDimGroup:
		return "quota_group_id"
	case PoolUsageDimAll:
		return ""
	default:
		return "channel_id"
	}
}

// grouped is the SQL of the query's rows, unordered.
func (query PoolUsageQuery) grouped() (string, []any) {
	where, args := query.where()
	period := poolUsagePeriodSQL(query.Day)
	groupBy := []string{"t.period_start"}
	if column := query.dimColumn(); column != "" {
		groupBy = append(groupBy, "t."+column)
	}
	if query.SplitModel {
		groupBy = append(groupBy, "t.model")
	}
	inner := "SELECT h.*, " + period + " AS period_start"
	selects := append([]string{}, groupBy...)
	if query.Dim == PoolUsageDimKey {
		partition := "h.channel_id, " + period
		if query.SplitModel {
			partition += ", h.model"
		}
		inner += ", ROW_NUMBER() OVER (PARTITION BY " + partition + " ORDER BY h.hour_start DESC, h.source, h.model) AS rn"
		selects = append(selects,
			"MAX(CASE WHEN t.rn = 1 THEN t.quota_group_id END) AS quota_group_id",
			"MAX(CASE WHEN t.rn = 1 THEN t.cloud_type END) AS cloud_type",
			"MAX(CASE WHEN t.rn = 1 THEN t.region END) AS region")
	} else {
		selects = append(selects, "COUNT(DISTINCT t.channel_id) AS key_count")
	}
	selects = append(selects, poolUsageSumsSQL("t."), "MIN(t.source) AS min_source", "MAX(t.source) AS max_source")
	inner += " FROM " + poolUsageHourlyTable + " h WHERE " + where
	return "SELECT " + strings.Join(selects, ", ") + " FROM (" + inner + ") t GROUP BY " + strings.Join(groupBy, ", "), args
}

func (query PoolUsageQuery) orderBy() string {
	order := make([]string, 0, 3)
	if column := query.dimColumn(); column != "" {
		order = append(order, "g."+column)
	}
	order = append(order, "g.period_start")
	if query.SplitModel {
		order = append(order, "g.model")
	}
	return strings.Join(order, ", ")
}

// PoolUsageTotals sums the query's rows per key (dim key) or quota group (dim
// group), ordered by its id, or all together in one total (dim all). Before
// deploy SQL 02d creates the table there are no totals.
func PoolUsageTotals(query PoolUsageQuery) ([]PoolUsageTotal, error) {
	totals := make([]PoolUsageTotal, 0)
	if !PoolUsageReady() {
		return totals, nil
	}
	grouped, args := query.grouped()
	dim, tail := "0", ""
	if column := query.dimColumn(); column != "" {
		dim, tail = "g."+column, " GROUP BY g."+column+" ORDER BY g."+column
	}
	sql := "SELECT " + dim + " AS dim_id, COUNT(*) AS row_count, " + poolUsageSumsSQL("g.") + " FROM (" + grouped + ") g" + tail
	if err := DB.Raw(sql, args...).Scan(&totals).Error; err != nil {
		return nil, err
	}
	if query.dimColumn() == "" && len(totals) == 1 && totals[0].RowCount == 0 {
		return totals[:0], nil
	}
	return totals, nil
}

// ListPoolUsageRows returns limit of the query's rows from offset, ordered by
// the key or quota group, the period and the model.
func ListPoolUsageRows(query PoolUsageQuery, offset, limit int) ([]PoolUsageRow, error) {
	rows := make([]PoolUsageRow, 0)
	if limit <= 0 || !PoolUsageReady() {
		return rows, nil
	}
	grouped, args := query.grouped()
	sql := "SELECT g.* FROM (" + grouped + ") g ORDER BY " + query.orderBy() + " LIMIT ? OFFSET ?"
	if err := DB.Raw(sql, append(args, limit, offset)...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// EachPoolUsageRow calls each with every row of the query, in the order of
// ListPoolUsageRows, without holding them all in memory.
func EachPoolUsageRow(query PoolUsageQuery, each func(PoolUsageRow) error) error {
	if !PoolUsageReady() {
		return nil
	}
	grouped, args := query.grouped()
	result, err := DB.Raw("SELECT g.* FROM ("+grouped+") g ORDER BY "+query.orderBy(), args...).Rows()
	if err != nil {
		return err
	}
	defer result.Close()
	for result.Next() {
		var row PoolUsageRow
		if err := DB.ScanRows(result, &row); err != nil {
			return err
		}
		if err := each(row); err != nil {
			return err
		}
	}
	return result.Err()
}

// PoolUsageZeroCostHours counts the (hour, key) pairs of the filter that
// used tokens but cost nothing, a hint of a model without a price.
func PoolUsageZeroCostHours(filter PoolUsageFilter) (int64, error) {
	var count int64
	if !PoolUsageReady() {
		return 0, nil
	}
	where, args := filter.where()
	sql := "SELECT COUNT(*) FROM (SELECT h.hour_start, h.channel_id FROM " + poolUsageHourlyTable + " h WHERE " + where +
		" GROUP BY h.hour_start, h.channel_id" +
		" HAVING SUM(h.input_tokens + h.output_tokens + h.cache_read_tokens + h.cache_write_tokens) > 0" +
		" AND SUM(h.list_cost_usd) = 0) z"
	if err := DB.Raw(sql, args...).Scan(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// PoolUsageKey is a supplier key as the usage routes show it.
type PoolUsageKey struct {
	Id           int64  `gorm:"column:id"`
	Name         string `gorm:"column:name"`
	Type         int    `gorm:"column:type"`
	QuotaGroupId int64  `gorm:"column:quota_group_id"`
	PoolRegion   string `gorm:"column:pool_region"`
}

// ListPoolUsageKeys returns the supplier keys of the filter by their current
// channel: the filter's supplier (every supplier when 0), channel ids, quota
// group, cloud type and region; Model and the time range do not apply.
// Ordered by id.
func ListPoolUsageKeys(filter PoolUsageFilter) ([]PoolUsageKey, error) {
	keys := make([]PoolUsageKey, 0)
	query := DB.Model(&Channel{}).Select("id, name, type, quota_group_id, pool_region")
	if filter.SupplierId > 0 {
		query = query.Where("supplier_id = ?", filter.SupplierId)
	} else {
		query = query.Where("supplier_id > 0")
	}
	if len(filter.ChannelIds) > 0 {
		query = query.Where("id IN ?", filter.ChannelIds)
	}
	if filter.QuotaGroupId != nil {
		query = query.Where("quota_group_id = ?", *filter.QuotaGroupId)
	}
	if filter.CloudType != "" {
		types := poolChannelTypesOf(filter.CloudType)
		if len(types) == 0 {
			return keys, nil
		}
		query = query.Where("type IN ?", types)
	}
	if filter.Region != "" {
		query = query.Where("pool_region = ?", filter.Region)
	}
	if err := query.Order("id").Scan(&keys).Error; err != nil {
		return nil, err
	}
	return keys, nil
}
