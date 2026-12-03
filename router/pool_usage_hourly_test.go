package router

import (
	"bytes"
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Pool usage: the master's summary of pool_request_logs into
// pool_usage_hourly, and GET /api/supplier/usage[/export] for vendors and
// GET /api/pool/usage[/export] for admins (contract section 5.3, deploy SQL 02d).

type usageItem struct {
	PeriodStart    int64   `json:"period_start"`
	PeriodEnd      int64   `json:"period_end"`
	ChannelID      *int64  `json:"channel_id"`
	ChannelName    *string `json:"channel_name"`
	QuotaGroupID   *int64  `json:"quota_group_id"`
	QuotaGroupName *string `json:"quota_group_name"`
	CloudType      *string `json:"cloud_type"`
	Region         *string `json:"region"`
	KeyCount       *int64  `json:"key_count"`
	Model          *string `json:"model"`
	model.PoolUsageSums
	Source     string `json:"source"`
	InProgress bool   `json:"in_progress"`
}

type usageGroupTotal struct {
	ChannelID    *int64 `json:"channel_id"`
	QuotaGroupID *int64 `json:"quota_group_id"`
	model.PoolUsageSums
}

type usagePage struct {
	Items       []usageItem       `json:"items"`
	Total       int64             `json:"total"`
	Page        int               `json:"page"`
	PageSize    int               `json:"page_size"`
	GroupTotals []usageGroupTotal `json:"group_totals"`
	Totals      struct {
		model.PoolUsageSums
		SuccessRate *float64 `json:"success_rate"`
	} `json:"totals"`
	UpdatedAt    *int64  `json:"updated_at"`
	SupplierName *string `json:"supplier_name"`
	Health       *struct {
		LagSeconds    *int64 `json:"lag_seconds"`
		ZeroCostHours int64  `json:"zero_cost_hours"`
	} `json:"health"`
}

const (
	vendorUsagePath = "/api/supplier/usage"
	adminUsagePath  = "/api/pool/usage"
)

// usageZone is UTC+8, the zone days are cut in.
var usageZone = time.FixedZone("UTC+8", 8*60*60)

// createPoolUsageHourlyTable creates pool_usage_hourly with the DDL of
// contract section 5.3. SQLite reads TIMESTAMP columns back as times;
// PostgreSQL runs it as written.
func createPoolUsageHourlyTable(t *testing.T) {
	t.Helper()
	ddl := contractSQLBlock(t, "CREATE TABLE IF NOT EXISTS pool_usage_hourly")
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		ddl = strings.NewReplacer("timestamptz", "TIMESTAMP", "now()", "CURRENT_TIMESTAMP").Replace(ddl)
	}
	for _, statement := range sqlStatements(ddl) {
		require.NoError(t, model.DB.Exec(statement).Error, statement)
	}
	t.Cleanup(func() { require.NoError(t, model.DB.Exec("DROP TABLE IF EXISTS pool_usage_hourly").Error) })
}

// hourlyKey is the primary key of a pool_usage_hourly row.
type hourlyKey struct {
	hour      int64
	channelID int64
	model     string
	source    int
}

// hourlyRow is a pool_usage_hourly row as the test expects it.
type hourlyRow struct {
	hourlyKey
	supplierID, quotaGroupID int64
	cloudType, region        string
	sums                     model.PoolUsageSums
	latest                   time.Time
}

// expectHourly sums the logs as the job should, and adds the backfill rows.
// cloud maps a channel to its cloud type and region; a channel not in it is
// gone.
func expectHourly(logs []poolLogRow, backfills []hourlyRow, cloud map[int64][2]string) map[hourlyKey]*hourlyRow {
	rows := map[hourlyKey]*hourlyRow{}
	for _, log := range logs {
		key := hourlyKey{log.createdAt.UTC().Truncate(time.Hour).Unix(), int64(log.channelID), log.model, model.PoolUsageSourceLog}
		row := rows[key]
		if row == nil {
			row = &hourlyRow{hourlyKey: key, cloudType: cloud[key.channelID][0], region: cloud[key.channelID][1]}
			rows[key] = row
		}
		if !log.createdAt.Before(row.latest) {
			row.latest, row.supplierID, row.quotaGroupID = log.createdAt, int64(log.supplierID), int64(log.quotaGroupID)
		}
		row.sums.Requests++
		switch log.outcome {
		case "ok":
			row.sums.Success++
		case "rate_limited":
			row.sums.RateLimited++
		default:
			row.sums.Errors++
		}
		row.sums.Add(model.PoolUsageSums{InputTokens: log.input, OutputTokens: log.output,
			CacheReadTokens: log.cacheRead, CacheWriteTokens: log.cacheWrite, ListCostUsd: log.cost})
	}
	for i := range backfills {
		row := backfills[i]
		rows[row.hourlyKey] = &row
	}
	return rows
}

// storedHourly reads pool_usage_hourly back in key order.
func storedHourly(t *testing.T) []hourlyRow {
	t.Helper()
	var stored []struct {
		HourStart    time.Time `gorm:"column:hour_start"`
		ChannelId    int64     `gorm:"column:channel_id"`
		Model        string    `gorm:"column:model"`
		Source       int       `gorm:"column:source"`
		SupplierId   int64     `gorm:"column:supplier_id"`
		QuotaGroupId int64     `gorm:"column:quota_group_id"`
		CloudType    string    `gorm:"column:cloud_type"`
		Region       string    `gorm:"column:region"`
		model.PoolUsageSums
	}
	require.NoError(t, model.DB.Raw(`SELECT hour_start, channel_id, model, source, supplier_id, quota_group_id, cloud_type, region,
		requests, success, rate_limited, errors, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, list_cost_usd
		FROM pool_usage_hourly ORDER BY hour_start, channel_id, model, source`).Scan(&stored).Error)
	rows := make([]hourlyRow, len(stored))
	for i, row := range stored {
		rows[i] = hourlyRow{hourlyKey: hourlyKey{row.HourStart.Unix(), row.ChannelId, row.Model, row.Source},
			supplierID: row.SupplierId, quotaGroupID: row.QuotaGroupId, cloudType: row.CloudType, region: row.Region, sums: row.PoolUsageSums}
	}
	return rows
}

func sortedHourly(rows map[hourlyKey]*hourlyRow) []hourlyRow {
	list := make([]hourlyRow, 0, len(rows))
	for _, row := range rows {
		copied := *row
		copied.latest = time.Time{}
		list = append(list, copied)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i].hourlyKey, list[j].hourlyKey
		if a.hour != b.hour {
			return a.hour < b.hour
		}
		if a.channelID != b.channelID {
			return a.channelID < b.channelID
		}
		if a.model != b.model {
			return a.model < b.model
		}
		return a.source < b.source
	})
	return list
}

func assertSums(t *testing.T, want, got model.PoolUsageSums, msgAndArgs ...any) {
	t.Helper()
	assert.InDelta(t, want.ListCostUsd, got.ListCostUsd, 1e-9, msgAndArgs...)
	want.ListCostUsd, got.ListCostUsd = 0, 0
	assert.Equal(t, want, got, msgAndArgs...)
}

func assertHourlyTable(t *testing.T, want map[hourlyKey]*hourlyRow) {
	t.Helper()
	expected, stored := sortedHourly(want), storedHourly(t)
	require.Len(t, stored, len(expected))
	for i := range expected {
		e, s := expected[i], stored[i]
		assert.Equal(t, e.hourlyKey, s.hourlyKey, "row %d", i)
		assert.Equal(t, []any{e.supplierID, e.quotaGroupID, e.cloudType, e.region}, []any{s.supplierID, s.quotaGroupID, s.cloudType, s.region},
			"row %d %+v", i, e.hourlyKey)
		assertSums(t, e.sums, s.sums, "row %d %+v", i, e.hourlyKey)
	}
}

// usageExpect is one list row as the test expects it.
type usageExpect struct {
	period, dimID     int64
	model             string
	sums              model.PoolUsageSums
	minSource         int
	maxSource         int
	keys              map[int64]bool
	quotaGroupID      int64
	cloudType, region string
	// attrsFrom is the hourly row the key's attributes come from: the latest
	// hour, then the lowest source, then the first model.
	attrsFrom *hourlyKey
}

type usageSelect struct {
	supplierID int64 // 0 = every supplier
	channelIDs []int64
	day        bool
	dim        string
	split      bool
	start, end time.Time
}

// expectUsage sums the hourly rows the way the list should.
func expectUsage(rows map[hourlyKey]*hourlyRow, sel usageSelect) []*usageExpect {
	type groupKey struct {
		period, dimID int64
		model         string
	}
	groups := map[groupKey]*usageExpect{}
	for _, row := range sortedHourly(rows) {
		if row.hour < sel.start.Unix() || row.hour >= sel.end.Unix() {
			continue
		}
		if sel.supplierID > 0 && row.supplierID != sel.supplierID {
			continue
		}
		if len(sel.channelIDs) > 0 && !containsInt64(sel.channelIDs, row.channelID) {
			continue
		}
		period := row.hour
		if sel.day {
			period = (row.hour+8*3600)/86400*86400 - 8*3600
		}
		key := groupKey{period: period}
		switch sel.dim {
		case model.PoolUsageDimKey:
			key.dimID = row.channelID
		case model.PoolUsageDimGroup:
			key.dimID = row.quotaGroupID
		}
		if sel.split {
			key.model = row.model
		}
		group := groups[key]
		if group == nil {
			group = &usageExpect{period: key.period, dimID: key.dimID, model: key.model, minSource: row.source, maxSource: row.source, keys: map[int64]bool{}}
			groups[key] = group
		}
		group.sums.Add(row.sums)
		group.minSource, group.maxSource = min(group.minSource, row.source), max(group.maxSource, row.source)
		group.keys[row.channelID] = true
		if from := group.attrsFrom; from == nil || row.hour > from.hour ||
			(row.hour == from.hour && (row.source < from.source || (row.source == from.source && row.model < from.model))) {
			key := row.hourlyKey
			group.attrsFrom = &key
			group.quotaGroupID, group.cloudType, group.region = row.quotaGroupID, row.cloudType, row.region
		}
	}
	list := make([]*usageExpect, 0, len(groups))
	for _, group := range groups {
		list = append(list, group)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.dimID != b.dimID {
			return a.dimID < b.dimID
		}
		if a.period != b.period {
			return a.period < b.period
		}
		return a.model < b.model
	})
	return list
}

func containsInt64(values []int64, value int64) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func expectedSource(e *usageExpect) string {
	switch {
	case e.maxSource == model.PoolUsageSourceLog:
		return "log"
	case e.minSource == model.PoolUsageSourceBackfill:
		return "backfill"
	default:
		return "mixed"
	}
}

// assertUsageItems compares a list with the expected rows.
func assertUsageItems(t *testing.T, want []*usageExpect, items []usageItem, sel usageSelect) {
	t.Helper()
	require.Len(t, items, len(want))
	period := int64(3600)
	if sel.day {
		period = 86400
	}
	for i, e := range want {
		item := items[i]
		assert.Equal(t, e.period, item.PeriodStart, "item %d", i)
		assert.Equal(t, e.period+period, item.PeriodEnd, "item %d", i)
		switch sel.dim {
		case model.PoolUsageDimKey:
			require.NotNil(t, item.ChannelID, "item %d", i)
			assert.Equal(t, e.dimID, *item.ChannelID, "item %d", i)
			require.NotNil(t, item.QuotaGroupID)
			assert.Equal(t, e.quotaGroupID, *item.QuotaGroupID, "item %d", i)
			assert.Equal(t, e.cloudType, *item.CloudType, "item %d", i)
			assert.Equal(t, e.region, *item.Region, "item %d", i)
			assert.Nil(t, item.KeyCount)
		case model.PoolUsageDimGroup:
			assert.Nil(t, item.ChannelID)
			require.NotNil(t, item.QuotaGroupID, "item %d", i)
			assert.Equal(t, e.dimID, *item.QuotaGroupID, "item %d", i)
			require.NotNil(t, item.KeyCount)
			assert.Equal(t, int64(len(e.keys)), *item.KeyCount, "item %d", i)
		default:
			assert.Nil(t, item.ChannelID)
			assert.Nil(t, item.QuotaGroupID)
			assert.Nil(t, item.KeyCount)
		}
		if sel.split {
			require.NotNil(t, item.Model, "item %d", i)
			assert.Equal(t, e.model, *item.Model, "item %d", i)
		} else {
			assert.Nil(t, item.Model, "item %d", i)
		}
		assertSums(t, e.sums, item.PoolUsageSums, "item %d %+v", i, *e)
		assert.Equal(t, expectedSource(e), item.Source, "item %d", i)
	}
}

// assertUsageTotals checks group_totals and totals against the items of a
// full list (one page holding every row).
func assertUsageTotals(t *testing.T, page usagePage, dim string) {
	t.Helper()
	require.Equal(t, int64(len(page.Items)), page.Total)
	var all model.PoolUsageSums
	perDim := map[int64]*model.PoolUsageSums{}
	order := make([]int64, 0)
	for _, item := range page.Items {
		all.Add(item.PoolUsageSums)
		var id int64
		switch dim {
		case model.PoolUsageDimKey:
			id = *item.ChannelID
		case model.PoolUsageDimGroup:
			id = *item.QuotaGroupID
		}
		if perDim[id] == nil {
			perDim[id] = &model.PoolUsageSums{}
			order = append(order, id)
		}
		perDim[id].Add(item.PoolUsageSums)
	}
	assertSums(t, all, page.Totals.PoolUsageSums, "totals are the sum of the rows")
	if all.Requests > 0 {
		require.NotNil(t, page.Totals.SuccessRate)
		assert.InDelta(t, float64(all.Success)/float64(all.Requests), *page.Totals.SuccessRate, 1e-12)
	} else {
		assert.Nil(t, page.Totals.SuccessRate)
	}
	if dim == model.PoolUsageDimAll {
		assert.Empty(t, page.GroupTotals)
		return
	}
	require.Len(t, page.GroupTotals, len(order))
	var sum model.PoolUsageSums
	for i, id := range order {
		total := page.GroupTotals[i]
		if dim == model.PoolUsageDimKey {
			require.NotNil(t, total.ChannelID)
			assert.Equal(t, id, *total.ChannelID)
			assert.Nil(t, total.QuotaGroupID)
		} else {
			require.NotNil(t, total.QuotaGroupID)
			assert.Equal(t, id, *total.QuotaGroupID)
			assert.Nil(t, total.ChannelID)
		}
		assertSums(t, *perDim[id], total.PoolUsageSums, "group total %d", id)
		sum.Add(total.PoolUsageSums)
	}
	assertSums(t, all, sum, "group totals add up to the totals")
}

func (f *vendorFixture) usage(t *testing.T, path, token, query string) (usagePage, string) {
	t.Helper()
	recorder, response := f.call(t, http.MethodGet, path+"?"+query, token, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.True(t, response.Success, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	var page usagePage
	require.NoError(t, common.Unmarshal(response.Data, &page))
	return page, recorder.Body.String()
}

func (f *vendorFixture) usageError(t *testing.T, path, token, query string) string {
	t.Helper()
	recorder, response := f.call(t, http.MethodGet, path+"?"+query, token, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.False(t, response.Success, "%s?%s", path, query)
	return response.Message
}

// usageCSV downloads an export and returns its records (without the BOM)
// and the Content-Disposition header.
func (f *vendorFixture) usageCSV(t *testing.T, path, token, query string) ([][]string, string) {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path+"/export?"+query, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "text/csv; charset=utf-8", recorder.Header().Get("Content-Type"))
	body := recorder.Body.Bytes()
	require.True(t, bytes.HasPrefix(body, []byte("\xEF\xBB\xBF")), "UTF-8 BOM")
	assert.NotContains(t, string(body), "test-key")
	records, err := csv.NewReader(bytes.NewReader(body[3:])).ReadAll()
	require.NoError(t, err)
	return records, recorder.Header().Get("Content-Disposition")
}

func unixString(at time.Time) string { return strconv.FormatInt(at.Unix(), 10) }

func usageRange(start, end time.Time) string {
	return "start_timestamp=" + unixString(start) + "&end_timestamp=" + unixString(end)
}

func refreshUsage(t *testing.T, now time.Time) model.PoolUsageRefresh {
	t.Helper()
	result, err := model.RefreshPoolUsageHourly(now)
	require.NoError(t, err)
	return result
}

func usageOption(t *testing.T, key string) (int64, bool) {
	t.Helper()
	var options []model.Option
	require.NoError(t, model.DB.Where(&model.Option{Key: key}).Find(&options).Error)
	if len(options) == 0 {
		return 0, false
	}
	value, err := strconv.ParseInt(options[0].Value, 10, 64)
	require.NoError(t, err)
	return value, true
}

func setUsageOption(t *testing.T, key string, value int64) {
	t.Helper()
	require.NoError(t, model.DB.Where(&model.Option{Key: key}).Delete(&model.Option{}).Error)
	require.NoError(t, model.DB.Create(&model.Option{Key: key, Value: strconv.FormatInt(value, 10)}).Error)
}

func insertBackfill(t *testing.T, row hourlyRow) {
	t.Helper()
	s := row.sums
	require.NoError(t, model.DB.Exec(`INSERT INTO pool_usage_hourly (hour_start, channel_id, model, source, supplier_id, quota_group_id,
		cloud_type, region, requests, success, rate_limited, errors, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
		list_cost_usd, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		time.Unix(row.hour, 0).UTC(), row.channelID, row.model, row.source, row.supplierID, row.quotaGroupID, row.cloudType, row.region,
		s.Requests, s.Success, s.RateLimited, s.Errors, s.InputTokens, s.OutputTokens, s.CacheReadTokens, s.CacheWriteTokens,
		s.ListCostUsd, time.Now().UTC()).Error)
}

func ceilHour(at time.Time) time.Time {
	truncated := at.Truncate(time.Hour)
	if truncated.Before(at) {
		return truncated.Add(time.Hour)
	}
	return truncated
}

func TestPoolUsageHourly(t *testing.T) {
	f := setupVendorChannelTest(t)
	aIDs := f.addVendorChannels(t, f.vendorAToken, "batch", "test-key-u1|us-east-1\ntest-key-u2|us-east-1\ntest-key-u3|us-east-1", "")
	require.Len(t, aIDs, 3)
	a1, a2, a3 := aIDs[0], aIDs[1], aIDs[2] // a3 is never used
	b1 := f.addVendorChannels(t, f.vendorBToken, "single", "test-key-u4|us-east-1", "")[0]
	group := f.createGroup(t, "/api/supplier/quota_groups", f.vendorAToken, `{"name":"acct-usage","cloud_type":"aws"}`)
	otherGroup := f.createGroup(t, "/api/supplier/quota_groups", f.vendorBToken, `{"name":"acct-usage-b","cloud_type":"aws"}`)
	sA, sB := int64(f.supplierA.Id), int64(f.supplierB.Id)
	const gone = 999999
	cloud := map[int64][2]string{int64(a1): {"aws", "us-east-1"}, int64(a2): {"aws", "us-east-1"}, int64(a3): {"aws", "us-east-1"}, int64(b1): {"aws", "us-east-1"}}

	now := time.Now().UTC()
	hour := now.Truncate(time.Hour)
	local := now.In(usageZone)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, usageZone)
	day := today.AddDate(0, 0, -3) // 00:00 UTC+8, 16:00 UTC the day before

	t.Run("before deploy SQL 02c and 02d the job skips and the lists are empty", func(t *testing.T) {
		require.False(t, model.PoolUsageHourlyTableExists())
		assert.Equal(t, "table_missing", refreshUsage(t, now).Skipped)
		createPoolRequestLogsTable(t)
		assert.Equal(t, "table_missing", refreshUsage(t, now).Skipped, "pool_request_logs alone is not enough")
		_, found := usageOption(t, model.PoolUsageHourlyLastRunAtKey)
		assert.False(t, found, "a skipped run writes no options")
		for _, call := range []struct{ path, token string }{{vendorUsagePath, f.vendorAToken}, {adminUsagePath, f.adminToken}} {
			for _, dim := range []string{"key", "group", "all"} {
				page, body := f.usage(t, call.path, call.token, usageRange(day, today)+"&include_zero=true&dim="+dim)
				assert.Empty(t, page.Items)
				assert.Contains(t, body, `"items":[]`)
				assert.Contains(t, body, `"group_totals":[]`)
				assert.Zero(t, page.Total)
				assert.Equal(t, model.PoolUsageSums{}, page.Totals.PoolUsageSums)
				assert.Nil(t, page.Totals.SuccessRate)
				assert.Nil(t, page.UpdatedAt)
				assert.Equal(t, 50, page.PageSize)
			}
			records, _ := f.usageCSV(t, call.path, call.token, usageRange(day, today))
			assert.Len(t, records, 1, "only the header")
		}
	})
	if !model.PoolRequestLogsTableExists() {
		createPoolRequestLogsTable(t)
	}
	createPoolUsageHourlyTable(t)

	// UTC 15:30 is 23:30 UTC+8, the day before day; UTC 16:30 is 00:30 of day.
	logs := []poolLogRow{
		{createdAt: day.Add(-30 * time.Minute), requestID: "u-1", channelID: a1, supplierID: int(sA), model: "claude-x", outcome: "ok",
			input: 100, output: 10, cacheRead: 5, cacheWrite: 1, cost: 0.5},
		{createdAt: day.Add(30 * time.Minute), requestID: "u-2", channelID: a1, supplierID: int(sA), model: "claude-x", outcome: "rate_limited"},
		{createdAt: day.Add(40 * time.Minute), requestID: "u-3", channelID: a1, supplierID: int(sA), quotaGroupID: group.ID, model: "claude-x",
			outcome: "ok", input: 200, output: 20, cost: 1},
		{createdAt: day.Add(45 * time.Minute), requestID: "u-4", channelID: a1, supplierID: int(sA), quotaGroupID: group.ID, model: "claude-y",
			outcome: "upstream", input: 7, cost: 0.25},
		{createdAt: day.Add(10 * time.Hour), requestID: "u-5", channelID: a2, supplierID: int(sA), model: "claude-x", outcome: "auth_failed"},
		{createdAt: day.Add(10*time.Hour + 5*time.Minute), requestID: "u-6", channelID: gone, supplierID: int(sA), model: "claude-x",
			outcome: "ok", input: 3, cost: 0.125},
		// Tokens without a price.
		{createdAt: day.Add(11 * time.Hour), requestID: "u-7", channelID: a2, supplierID: int(sA), model: "claude-z", outcome: "ok", input: 50},
		{createdAt: day.Add(26 * time.Hour), requestID: "u-8", channelID: a1, supplierID: int(sA), quotaGroupID: group.ID, model: "claude-x",
			outcome: "ok", input: 1000, output: 100, cost: 2},
		{createdAt: day.Add(30 * time.Minute), requestID: "u-b", channelID: b1, supplierID: int(sB), quotaGroupID: otherGroup.ID, model: "claude-x",
			outcome: "ok", input: 1000, cost: 2},
		// The hour in progress, and 29 days ago.
		{createdAt: hour, requestID: "u-now", channelID: a1, supplierID: int(sA), quotaGroupID: group.ID, model: "claude-x", outcome: "ok", input: 1, cost: 0.01},
		{createdAt: now.Add(-29 * 24 * time.Hour), requestID: "u-29d", channelID: a2, supplierID: int(sA), model: "claude-x", outcome: "ok", cost: 3},
	}
	for _, row := range logs {
		insertPoolLog(t, row)
	}
	// Older than the 30 days pool_request_logs keeps: never summed.
	insertPoolLog(t, poolLogRow{createdAt: now.Add(-30*24*time.Hour - 2*time.Hour), requestID: "u-31d", channelID: a2, supplierID: int(sA),
		model: "claude-x", outcome: "ok", cost: 100})
	backfills := []hourlyRow{
		// The same hour, key and model as u-2 and u-3.
		{hourlyKey: hourlyKey{day.Unix(), int64(a1), "claude-x", model.PoolUsageSourceBackfill}, supplierID: sA, quotaGroupID: int64(group.ID),
			cloudType: "aws", region: "us-east-1", sums: model.PoolUsageSums{Requests: 10, Success: 10, InputTokens: 500, ListCostUsd: 5}},
		// Backfill only, a day before.
		{hourlyKey: hourlyKey{day.Add(-24 * time.Hour).Unix(), int64(a2), "claude-x", model.PoolUsageSourceBackfill}, supplierID: sA,
			cloudType: "aws", region: "us-east-1", sums: model.PoolUsageSums{Requests: 4, Success: 3, Errors: 1, OutputTokens: 40, ListCostUsd: 1.5}},
	}
	for _, row := range backfills {
		insertBackfill(t, row)
	}

	floor := ceilHour(now.Add(-30 * 24 * time.Hour))
	t.Run("the first run sums the last 30 days a day per batch", func(t *testing.T) {
		result := refreshUsage(t, now)
		assert.Empty(t, result.Skipped)
		assert.Equal(t, floor, result.From, "no watermark: 30 days back, from the first whole hour")
		assert.Equal(t, hour.Add(time.Hour), result.To, "up to the end of the hour in progress")
		assert.Equal(t, int((result.To.Sub(result.From)+23*time.Hour)/(24*time.Hour)), result.Batches)
		assert.GreaterOrEqual(t, result.Batches, 30)
		assertHourlyTable(t, expectHourly(logs, backfills, cloud))

		watermark, found := usageOption(t, model.PoolUsageHourlyWatermarkKey)
		require.True(t, found)
		assert.Equal(t, hour.Add(-2*time.Hour).Unix(), watermark, "to - 3h")
		lastRun, found := usageOption(t, model.PoolUsageHourlyLastRunAtKey)
		require.True(t, found)
		assert.Equal(t, now.Unix(), lastRun)

		stored := storedHourly(t)
		for _, row := range stored {
			if row.channelID == gone {
				assert.Equal(t, []string{"", ""}, []string{row.cloudType, row.region}, "a channel that is gone has no cloud type or region")
			}
			if row.channelID == int64(a1) && row.hour == day.Unix() && row.source == model.PoolUsageSourceLog && row.model == "claude-x" {
				assert.Equal(t, int64(group.ID), row.quotaGroupID, "the newest row of the hour gives the quota group")
			}
		}
	})

	t.Run("a second run gives the same rows", func(t *testing.T) {
		before := storedHourly(t)
		result := refreshUsage(t, now)
		assert.Empty(t, result.Skipped)
		assert.Equal(t, 1, result.Batches, "from the watermark: three hours back")
		assert.Equal(t, hour.Add(-3*time.Hour), result.From)
		assert.Equal(t, before, storedHourly(t))
		assertHourlyTable(t, expectHourly(logs, backfills, cloud))
	})

	t.Run("late rows: the lookback takes the last three hours, a stale watermark everything since", func(t *testing.T) {
		late := poolLogRow{createdAt: hour.Add(-time.Hour + 5*time.Minute), requestID: "u-late", channelID: a2, supplierID: int(sA),
			model: "claude-x", outcome: "ok", input: 9, cost: 0.75}
		stale := poolLogRow{createdAt: hour.Add(-8 * time.Hour), requestID: "u-stale", channelID: a2, supplierID: int(sA),
			model: "claude-x", outcome: "ok", input: 11, cost: 0.5}
		insertPoolLog(t, late)
		insertPoolLog(t, stale)
		refreshUsage(t, now)
		logs = append(logs, late)
		assertHourlyTable(t, expectHourly(logs, backfills, cloud))

		// A master down for ten hours left the watermark behind.
		setUsageOption(t, model.PoolUsageHourlyWatermarkKey, hour.Add(-10*time.Hour).Unix())
		result := refreshUsage(t, now)
		assert.Equal(t, hour.Add(-10*time.Hour), result.From)
		logs = append(logs, stale)
		assertHourlyTable(t, expectHourly(logs, backfills, cloud))
		watermark, _ := usageOption(t, model.PoolUsageHourlyWatermarkKey)
		assert.Equal(t, hour.Add(-2*time.Hour).Unix(), watermark)

		// A watermark older than 30 days starts at 30 days.
		setUsageOption(t, model.PoolUsageHourlyWatermarkKey, now.Add(-40*24*time.Hour).Unix())
		result = refreshUsage(t, now)
		assert.Equal(t, floor, result.From)
		assertHourlyTable(t, expectHourly(logs, backfills, cloud))
	})

	t.Run("backfill rows are never overwritten", func(t *testing.T) {
		setUsageOption(t, model.PoolUsageHourlyWatermarkKey, now.Add(-40*24*time.Hour).Unix())
		refreshUsage(t, now)
		var count int64
		require.NoError(t, model.DB.Table("pool_usage_hourly").Where("source = ?", model.PoolUsageSourceBackfill).Count(&count).Error)
		assert.Equal(t, int64(2), count)
		assertHourlyTable(t, expectHourly(logs, backfills, cloud))
	})

	t.Run("a failed run changes nothing and the next one retries", func(t *testing.T) {
		before := storedHourly(t)
		setUsageOption(t, model.PoolUsageHourlyWatermarkKey, hour.Add(-50*time.Hour).Unix())
		lastRun, _ := usageOption(t, model.PoolUsageHourlyLastRunAtKey)
		require.NoError(t, model.DB.Exec("ALTER TABLE pool_request_logs RENAME COLUMN outcome TO outcome_renamed").Error)
		_, err := model.RefreshPoolUsageHourly(now)
		require.Error(t, err)
		assert.Equal(t, before, storedHourly(t), "the batch's delete is rolled back with its insert")
		watermark, _ := usageOption(t, model.PoolUsageHourlyWatermarkKey)
		assert.Equal(t, hour.Add(-50*time.Hour).Unix(), watermark, "the watermark stays")
		after, _ := usageOption(t, model.PoolUsageHourlyLastRunAtKey)
		assert.Equal(t, lastRun, after)
		require.NoError(t, model.DB.Exec("ALTER TABLE pool_request_logs RENAME COLUMN outcome_renamed TO outcome").Error)
		result := refreshUsage(t, now)
		assert.Equal(t, hour.Add(-50*time.Hour), result.From)
		assert.Equal(t, 3, result.Batches, "51 hours, one day per batch")
		assertHourlyTable(t, expectHourly(logs, backfills, cloud))
	})

	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Run("another node holding the lock makes the run skip", func(t *testing.T) {
			tx := model.DB.Begin()
			require.NoError(t, tx.Error)
			require.NoError(t, tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(0x706f6f6c5f757361)).Error)
			before, _ := usageOption(t, model.PoolUsageHourlyLastRunAtKey)
			result := refreshUsage(t, now)
			assert.Equal(t, "locked", result.Skipped)
			after, _ := usageOption(t, model.PoolUsageHourlyLastRunAtKey)
			assert.Equal(t, before, after, "a skipped run writes no options")
			require.NoError(t, tx.Rollback().Error)
			assert.Empty(t, refreshUsage(t, now).Skipped)
		})
	}

	hourly := expectHourly(logs, backfills, cloud)
	hourStart, hourEnd := day.Add(-2*time.Hour), day.Add(12*time.Hour)
	dayStart, dayEnd := day.AddDate(0, 0, -1), today.AddDate(0, 0, 1)

	t.Run("a vendor sees its own keys by hour and by day", func(t *testing.T) {
		for _, sel := range []usageSelect{
			{supplierID: sA, dim: "key", start: hourStart, end: hourEnd},
			{supplierID: sA, dim: "key", day: true, start: dayStart, end: dayEnd},
		} {
			query := usageRange(sel.start, sel.end) + "&page_size=200&granularity=" + map[bool]string{true: "day", false: "hour"}[sel.day]
			page, body := f.usage(t, vendorUsagePath, f.vendorAToken, query)
			want := expectUsage(hourly, sel)
			require.NotEmpty(t, want)
			assertUsageItems(t, want, page.Items, sel)
			assertUsageTotals(t, page, sel.dim)
			assert.NotContains(t, body, "supplier_name", "only admins see the supplier name")
			assert.NotContains(t, body, "health")
			for _, item := range page.Items {
				assert.NotEqual(t, int64(b1), *item.ChannelID)
			}
			require.NotNil(t, page.UpdatedAt)
		}

		page, _ := f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour&channel_ids="+strconv.Itoa(a1))
		first := page.Items[0]
		assert.Equal(t, int64(a1), *first.ChannelID)
		assert.Equal(t, "vendor", *first.ChannelName)
		assert.Equal(t, int64(0), *first.QuotaGroupID, "u-1 was in no group")
		assert.Equal(t, "", *first.QuotaGroupName)
		second := page.Items[1]
		assert.Equal(t, int64(group.ID), *second.QuotaGroupID)
		assert.Equal(t, "acct-usage", *second.QuotaGroupName)
		assert.Equal(t, "mixed", second.Source, "logs and a backfill row in the same hour")
		assert.Equal(t, int64(1+1+1+10), second.Requests, "u-2, u-3, u-4 and the backfill")

		page, _ = f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour&channel_ids="+strconv.Itoa(b1))
		assert.Zero(t, page.Total, "another supplier's key finds nothing")
		page, _ = f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour&supplier_id="+strconv.FormatInt(sB, 10))
		assert.Equal(t, int64(len(expectUsage(hourly, usageSelect{supplierID: sA, dim: "key", start: hourStart, end: hourEnd}))), page.Total,
			"a vendor's supplier_id parameter is ignored")

		page, _ = f.usage(t, vendorUsagePath, f.vendorBToken, usageRange(hourStart, hourEnd)+"&granularity=hour")
		require.Len(t, page.Items, 1)
		assert.Equal(t, int64(b1), *page.Items[0].ChannelID)
		assert.Equal(t, "acct-usage-b", *page.Items[0].QuotaGroupName)
	})

	t.Run("days are cut at 00:00 UTC+8", func(t *testing.T) {
		page, _ := f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(day.AddDate(0, 0, -1), day.AddDate(0, 0, 2))+"&channel_ids="+strconv.Itoa(a1))
		byDay := map[int64]usageItem{}
		for _, item := range page.Items {
			byDay[item.PeriodStart] = item
		}
		before, ok := byDay[day.AddDate(0, 0, -1).Unix()]
		require.True(t, ok)
		assert.Equal(t, int64(1), before.Requests, "UTC 15:30 is 23:30 UTC+8 of the day before")
		assert.Equal(t, int64(100), before.InputTokens)
		first, ok := byDay[day.Unix()]
		require.True(t, ok)
		assert.Equal(t, int64(13), first.Requests, "UTC 16:00-17:00 is the next day in UTC+8")
		assert.Equal(t, day.AddDate(0, 0, 1).Unix(), first.PeriodEnd)
		second, ok := byDay[day.AddDate(0, 0, 1).Unix()]
		require.True(t, ok)
		assert.Equal(t, int64(1000), second.InputTokens)
	})

	t.Run("the totals equal sums computed straight from the tables", func(t *testing.T) {
		for _, sel := range []struct {
			path, token string
			supplier    int64
		}{{vendorUsagePath, f.vendorAToken, sA}, {adminUsagePath, f.adminToken, 0}} {
			page, _ := f.usage(t, sel.path, sel.token, usageRange(dayStart, dayEnd))
			var fromLogs, fromBackfill model.PoolUsageSums
			logQuery := model.DB.Table("pool_request_logs").Where("created_at >= ? AND created_at < ?", dayStart.UTC(), dayEnd.UTC())
			backfillQuery := model.DB.Table("pool_usage_hourly").Where("source = 1 AND hour_start >= ? AND hour_start < ?", dayStart.UTC(), dayEnd.UTC())
			if sel.supplier > 0 {
				logQuery, backfillQuery = logQuery.Where("supplier_id = ?", sel.supplier), backfillQuery.Where("supplier_id = ?", sel.supplier)
			}
			require.NoError(t, logQuery.Select(`COUNT(*) AS requests,
				COALESCE(SUM(CASE WHEN outcome = 'ok' THEN 1 ELSE 0 END), 0) AS success,
				COALESCE(SUM(CASE WHEN outcome = 'rate_limited' THEN 1 ELSE 0 END), 0) AS rate_limited,
				COALESCE(SUM(CASE WHEN outcome NOT IN ('ok', 'rate_limited') THEN 1 ELSE 0 END), 0) AS errors,
				COALESCE(SUM(input_tokens), 0) AS input_tokens, COALESCE(SUM(output_tokens), 0) AS output_tokens,
				COALESCE(SUM(cache_read_tokens), 0) AS cache_read_tokens, COALESCE(SUM(cache_write_tokens), 0) AS cache_write_tokens,
				COALESCE(SUM(list_cost_usd), 0) AS list_cost_usd`).Scan(&fromLogs).Error)
			require.NoError(t, backfillQuery.Select(poolUsageSumSelect).Scan(&fromBackfill).Error)
			fromLogs.Add(fromBackfill)
			assert.Positive(t, fromLogs.Requests)
			assertSums(t, fromLogs, page.Totals.PoolUsageSums, sel.path)
		}
	})

	t.Run("admins see every supplier and may filter by supplier_id", func(t *testing.T) {
		for _, token := range []string{f.adminToken, f.rootToken} {
			sel := usageSelect{dim: "key", start: hourStart, end: hourEnd}
			page, _ := f.usage(t, adminUsagePath, token, usageRange(hourStart, hourEnd)+"&granularity=hour&page_size=200")
			assertUsageItems(t, expectUsage(hourly, sel), page.Items, sel)
			assertUsageTotals(t, page, sel.dim)
			assert.Nil(t, page.SupplierName)
			require.NotNil(t, page.Health)
			require.NotNil(t, page.Health.LagSeconds)
			assert.GreaterOrEqual(t, *page.Health.LagSeconds, int64(0))
			assert.Equal(t, int64(1), page.Health.ZeroCostHours, "u-7 used tokens at no cost")
		}
		sel := usageSelect{supplierID: sB, dim: "key", start: hourStart, end: hourEnd}
		page, body := f.usage(t, adminUsagePath, f.adminToken, usageRange(hourStart, hourEnd)+"&granularity=hour&supplier_id="+strconv.FormatInt(sB, 10))
		assertUsageItems(t, expectUsage(hourly, sel), page.Items, sel)
		require.NotNil(t, page.SupplierName)
		assert.Equal(t, "B", *page.SupplierName)
		assert.Contains(t, body, `"zero_cost_hours":0`)
		for _, bad := range []string{"0", "-1", "abc"} {
			assert.Contains(t, f.usageError(t, adminUsagePath, f.adminToken, usageRange(hourStart, hourEnd)+"&granularity=hour&supplier_id="+bad), "invalid_parameter")
		}
	})

	t.Run("dim group and all, split by model", func(t *testing.T) {
		for _, sel := range []usageSelect{
			{supplierID: sA, dim: "group", start: hourStart, end: hourEnd},
			{supplierID: sA, dim: "group", day: true, start: dayStart, end: dayEnd, split: true},
			{supplierID: sA, dim: "all", start: hourStart, end: hourEnd},
			{supplierID: sA, dim: "all", day: true, start: dayStart, end: dayEnd, split: true},
			{supplierID: sA, dim: "key", start: hourStart, end: hourEnd, split: true},
			{supplierID: sA, dim: "key", day: true, start: dayStart, end: dayEnd, split: true},
		} {
			query := usageRange(sel.start, sel.end) + "&page_size=200&dim=" + sel.dim + "&split_model=" + strconv.FormatBool(sel.split) +
				"&granularity=" + map[bool]string{true: "day", false: "hour"}[sel.day]
			page, _ := f.usage(t, vendorUsagePath, f.vendorAToken, query)
			assertUsageItems(t, expectUsage(hourly, sel), page.Items, sel)
			assertUsageTotals(t, page, sel.dim)
		}
		page, _ := f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour&dim=group")
		names := map[int64]string{}
		for _, item := range page.Items {
			names[*item.QuotaGroupID] = *item.QuotaGroupName
		}
		assert.Equal(t, map[int64]string{0: "", int64(group.ID): "acct-usage"}, names)
	})

	t.Run("filters", func(t *testing.T) {
		count := func(query string) int64 {
			page, _ := f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour&split_model=true&"+query)
			return page.Total
		}
		assert.Equal(t, int64(4), count("model=claude-x"), "a1 x2, a2, gone")
		assert.Equal(t, int64(1), count("model=claude-y"))
		assert.Equal(t, int64(2), count("quota_group_id="+strconv.Itoa(group.ID)), "a1's claude-x and claude-y of day's first hour")
		assert.Equal(t, int64(4), count("quota_group_id=0"))
		assert.Equal(t, int64(5), count("cloud_type=aws"))
		assert.Equal(t, int64(0), count("cloud_type=azure"))
		assert.Equal(t, int64(5), count("region=us-east-1"))
		assert.Equal(t, int64(0), count("region=us-west-2"))
		assert.Equal(t, int64(5), count("channel_ids="+strconv.Itoa(a1)+","+strconv.Itoa(a2)))
		assert.Equal(t, int64(6), count("channel_ids="))
		assert.Equal(t, int64(1), count("channel_ids="+strconv.Itoa(gone)+",&model=claude-x"))
	})

	t.Run("include_zero gives each unused key one zero row in its place", func(t *testing.T) {
		query := usageRange(hourStart, hourEnd) + "&granularity=hour&include_zero=true"
		page, body := f.usage(t, vendorUsagePath, f.vendorAToken, query+"&page_size=200")
		without, _ := f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour&page_size=200")
		assert.Equal(t, without.Total+1, page.Total, "only a3 is unused")
		assertUsageTotals(t, page, "key")
		assert.NotContains(t, body, `"channel_id":`+strconv.Itoa(b1)+",", "another supplier's key is never listed")
		var zero *usageItem
		for i, item := range page.Items {
			if *item.ChannelID == int64(a3) {
				zero = &page.Items[i]
				assert.Greater(t, *page.Items[i-1].ChannelID, int64(0))
				assert.Less(t, *page.Items[i-1].ChannelID, int64(a3), "ordered by key")
				assert.Greater(t, *page.Items[i+1].ChannelID, int64(a3))
			}
		}
		require.NotNil(t, zero)
		assert.Equal(t, "none", zero.Source)
		assert.Equal(t, hourStart.Unix(), zero.PeriodStart)
		assert.Equal(t, hourEnd.Unix(), zero.PeriodEnd)
		assert.Equal(t, model.PoolUsageSums{}, zero.PoolUsageSums)
		assert.Equal(t, "aws", *zero.CloudType)
		assert.Equal(t, "us-east-1", *zero.Region)
		assert.Equal(t, "vendor", *zero.ChannelName)
		assert.False(t, zero.InProgress)

		// Every page size gives the same rows in the same order.
		for _, size := range []int{1, 2, 3, 4} {
			var all []usageItem
			for p := 1; ; p++ {
				part, _ := f.usage(t, vendorUsagePath, f.vendorAToken, query+"&page_size="+strconv.Itoa(size)+"&p="+strconv.Itoa(p))
				assert.Equal(t, page.Total, part.Total)
				if len(part.Items) == 0 {
					break
				}
				all = append(all, part.Items...)
			}
			assert.Equal(t, page.Items, all, "page_size=%d", size)
		}

		page, _ = f.usage(t, vendorUsagePath, f.vendorAToken, query+"&split_model=true&channel_ids="+strconv.Itoa(a3))
		require.Len(t, page.Items, 1)
		assert.Equal(t, "", *page.Items[0].Model)
		page, _ = f.usage(t, vendorUsagePath, f.vendorAToken, query+"&dim=group")
		for _, item := range page.Items {
			assert.NotEqual(t, "none", item.Source, "include_zero is for dim key only")
		}
		page, _ = f.usage(t, adminUsagePath, f.adminToken, query+"&page_size=200")
		ids := map[int64]bool{}
		for _, item := range page.Items {
			ids[*item.ChannelID] = true
		}
		assert.True(t, ids[int64(a3)])
		assert.True(t, ids[int64(b1)])
		assert.False(t, ids[int64(f.platformID)], "platform channels are no supplier's keys")
	})

	t.Run("in progress and the source labels", func(t *testing.T) {
		page, _ := f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(today, today.AddDate(0, 0, 1))+"&channel_ids="+strconv.Itoa(a1))
		require.Len(t, page.Items, 1)
		assert.True(t, page.Items[0].InProgress, "today is in progress")
		page, _ = f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(hour, hour.Add(time.Hour))+"&granularity=hour")
		require.Len(t, page.Items, 1)
		assert.True(t, page.Items[0].InProgress)
		assert.Equal(t, "log", page.Items[0].Source)
		page, _ = f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour")
		for _, item := range page.Items {
			assert.False(t, item.InProgress)
		}
		page, _ = f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(day.AddDate(0, 0, -1), day)+"&channel_ids="+strconv.Itoa(a2))
		require.Len(t, page.Items, 1)
		assert.Equal(t, "backfill", page.Items[0].Source)
	})

	t.Run("pages: default 50, at most 200", func(t *testing.T) {
		start := hour.Add(-30 * 24 * time.Hour)
		for i := 0; i < 250; i++ {
			insertBackfill(t, hourlyRow{hourlyKey: hourlyKey{start.Add(time.Duration(i) * time.Hour).Unix(), int64(b1), "bulk", model.PoolUsageSourceBackfill},
				supplierID: sB, sums: model.PoolUsageSums{Requests: 1}})
		}
		t.Cleanup(func() { require.NoError(t, model.DB.Exec("DELETE FROM pool_usage_hourly WHERE model = 'bulk'").Error) })
		query := usageRange(start, start.Add(31*24*time.Hour)) + "&granularity=hour&model=bulk"
		page, _ := f.usage(t, vendorUsagePath, f.vendorBToken, query)
		assert.Equal(t, int64(250), page.Total)
		assert.Len(t, page.Items, 50)
		assert.Equal(t, 50, page.PageSize)
		assert.Equal(t, int64(250), page.Totals.Requests, "the totals cover every page")
		for _, size := range []string{"201", "1000"} {
			page, _ = f.usage(t, vendorUsagePath, f.vendorBToken, query+"&page_size="+size)
			assert.Len(t, page.Items, 200)
			assert.Equal(t, 200, page.PageSize)
		}
		page, _ = f.usage(t, vendorUsagePath, f.vendorBToken, query+"&page_size=0")
		assert.Equal(t, 50, page.PageSize)
		page, _ = f.usage(t, vendorUsagePath, f.vendorBToken, query+"&page_size=200&p=2")
		assert.Equal(t, 2, page.Page)
		require.Len(t, page.Items, 50)
		assert.Equal(t, start.Add(249*time.Hour).Unix(), page.Items[49].PeriodStart, "oldest first, the newest last")
		page, _ = f.usage(t, vendorUsagePath, f.vendorBToken, query+"&page_size=1&p=0")
		assert.Equal(t, 1, page.Page)
		assert.Equal(t, start.Unix(), page.Items[0].PeriodStart)

		records, _ := f.usageCSV(t, vendorUsagePath, f.vendorBToken, query+"&page_size=1")
		assert.Len(t, records, 251, "the export ignores the page")
	})

	t.Run("parameters", func(t *testing.T) {
		hourRange := usageRange(hourStart, hourEnd) + "&granularity=hour"
		for _, ok := range []string{
			hourRange + "&tz=%2B08:00",
			hourRange + "&tz=+08:00",
			usageRange(hour.Add(-31*24*time.Hour), hour) + "&granularity=hour",
			usageRange(today.AddDate(0, 0, -366), today),
			usageRange(today.AddDate(0, 0, -1), today) + "&granularity=day",
		} {
			f.usage(t, vendorUsagePath, f.vendorAToken, ok)
		}
		cases := map[string]string{
			"": "invalid_parameter",
			"start_timestamp=" + unixString(hourStart):                                   "invalid_parameter",
			usageRange(hourStart.Add(time.Minute), hourEnd) + "&granularity=hour":        "invalid_parameter",
			usageRange(hourStart, hourEnd.Add(time.Second)) + "&granularity=hour":        "invalid_parameter",
			usageRange(hourStart, hourEnd):                                               "invalid_parameter",
			usageRange(day.Add(time.Hour), day.AddDate(0, 0, 1)):                         "invalid_parameter",
			"start_timestamp=abc&end_timestamp=1":                                        "invalid_parameter",
			usageRange(hourStart, hourEnd) + "&granularity=week":                         "invalid_parameter",
			hourRange + "&tz=%2B09:00":                                                   "invalid_parameter",
			hourRange + "&tz=UTC":                                                        "invalid_parameter",
			hourRange + "&dim=model":                                                     "invalid_parameter",
			hourRange + "&split_model=maybe":                                             "invalid_parameter",
			hourRange + "&include_zero=2":                                                "invalid_parameter",
			hourRange + "&channel_ids=a,b":                                               "invalid_parameter",
			hourRange + "&channel_ids=0":                                                 "invalid_parameter",
			hourRange + "&quota_group_id=-1":                                             "invalid_parameter",
			hourRange + "&p=x":                                                           "invalid_parameter",
			hourRange + "&page_size=x":                                                   "invalid_parameter",
			usageRange(hour.Add(-31*24*time.Hour-time.Hour), hour) + "&granularity=hour": "invalid_time_range",
			usageRange(today.AddDate(0, 0, -367), today):                                 "invalid_time_range",
			usageRange(hourEnd, hourStart) + "&granularity=hour":                         "invalid_time_range",
			usageRange(hourStart, hourStart) + "&granularity=hour":                       "invalid_time_range",
			usageRange(today, today):                                                     "invalid_time_range",
			usageRange(today.AddDate(0, 0, -366), today.AddDate(0, 0, 1)) + "&granularity=day&tz=%2B08:00": "invalid_time_range",
		}
		for query, prefix := range cases {
			for _, path := range []string{vendorUsagePath, vendorUsagePath + "/export"} {
				message := f.usageError(t, path, f.vendorAToken, query)
				assert.True(t, strings.HasPrefix(message, prefix), "%s?%s: %s", path, query, message)
			}
		}
		ids := make([]string, 1001)
		for i := range ids {
			ids[i] = strconv.Itoa(i + 1)
		}
		assert.Contains(t, f.usageError(t, vendorUsagePath, f.vendorAToken, hourRange+"&channel_ids="+strings.Join(ids, ",")), "invalid_parameter")
	})

	t.Run("export", func(t *testing.T) {
		query := usageRange(dayStart, today) + "&include_zero=true"
		page, _ := f.usage(t, vendorUsagePath, f.vendorAToken, query+"&page_size=200")
		records, disposition := f.usageCSV(t, vendorUsagePath, f.vendorAToken, query)
		assert.Equal(t, []string{"时段开始(北京时间)", "时段结束", "Key ID", "Key 名称", "配额组", "云类型", "区域",
			"请求数", "成功", "限流", "失败", "输入token", "输出token", "缓存读token", "缓存写token", "金额USD(官方标价)", "数据来源"}, records[0])
		require.Len(t, records, len(page.Items)+1, "every row, no subtotal or total rows")
		sources := map[string]string{"log": "实时", "backfill": "补录", "mixed": "实时+补录", "none": "无消耗"}
		for i, item := range page.Items {
			record := records[i+1]
			groupName := *item.QuotaGroupName
			if *item.QuotaGroupID == 0 {
				groupName = "无"
			} else if groupName == "" {
				groupName = "#" + strconv.FormatInt(*item.QuotaGroupID, 10)
			}
			assert.Equal(t, []string{
				time.Unix(item.PeriodStart, 0).In(usageZone).Format("2006-01-02 15:04"),
				time.Unix(item.PeriodEnd, 0).In(usageZone).Format("2006-01-02 15:04"),
				strconv.FormatInt(*item.ChannelID, 10), *item.ChannelName, groupName, *item.CloudType, *item.Region,
				strconv.FormatInt(item.Requests, 10), strconv.FormatInt(item.Success, 10), strconv.FormatInt(item.RateLimited, 10),
				strconv.FormatInt(item.Errors, 10), strconv.FormatInt(item.InputTokens, 10), strconv.FormatInt(item.OutputTokens, 10),
				strconv.FormatInt(item.CacheReadTokens, 10), strconv.FormatInt(item.CacheWriteTokens, 10),
				strconv.FormatFloat(item.ListCostUsd, 'f', 6, 64), sources[item.Source],
			}, record, "row %d", i)
		}
		assert.Contains(t, records[1][1], "00:00", "a day ends at the next day's 00:00, never 24:00")
		for _, record := range records[1:] {
			assert.NotContains(t, record[1], "24:00")
		}
		name := "supplier-a_按天_" + dayStart.In(usageZone).Format("20060102") + "-" + today.AddDate(0, 0, -1).Format("20060102") + "_UTC+8.csv"
		assert.Equal(t, `attachment; filename="supplier-a_day_`+dayStart.In(usageZone).Format("20060102")+"-"+today.AddDate(0, 0, -1).Format("20060102")+
			`_UTC+8.csv"; filename*=UTF-8''`+url.PathEscape(name), disposition)

		// Hour precision; an end at 00:00 is written 24:00 of the day before.
		records, disposition = f.usageCSV(t, vendorUsagePath, f.vendorAToken, usageRange(day.Add(-2*time.Hour), day)+"&granularity=hour&split_model=true")
		assert.Contains(t, disposition, "filename*=UTF-8''supplier-a_%E6%8C%89%E5%B0%8F%E6%97%B6_"+
			day.Add(-2*time.Hour).In(usageZone).Format("20060102T1504")+"-"+day.AddDate(0, 0, -1).Format("20060102")+"T2400_UTC+8.csv")
		assert.Contains(t, disposition, `filename="supplier-a_hour_`)
		assert.Equal(t, "模型", records[0][7])
		require.Len(t, records, 2)
		assert.Equal(t, []string{day.Add(-30 * time.Minute).Truncate(time.Hour).In(usageZone).Format("2006-01-02 15:04"),
			day.In(usageZone).Format("2006-01-02 15:04"), strconv.Itoa(a1), "vendor", "无", "aws", "us-east-1", "claude-x",
			"1", "1", "0", "0", "100", "10", "5", "1", "0.500000", "实时"}, records[1])

		records, _ = f.usageCSV(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour&dim=group")
		assert.Equal(t, []string{"时段开始(北京时间)", "时段结束", "配额组", "Key 数", "请求数"}, records[0][:5])
		page, _ = f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour&dim=group")
		require.Len(t, records, len(page.Items)+1)
		records, _ = f.usageCSV(t, vendorUsagePath, f.vendorAToken, usageRange(hourStart, hourEnd)+"&granularity=hour&dim=all")
		assert.Equal(t, []string{"时段开始(北京时间)", "时段结束", "请求数"}, records[0][:3])

		_, disposition = f.usageCSV(t, adminUsagePath, f.adminToken, usageRange(dayStart, today))
		assert.Contains(t, disposition, `filename="all_day_`)
		_, disposition = f.usageCSV(t, adminUsagePath, f.adminToken, usageRange(dayStart, today)+"&supplier_id="+strconv.FormatInt(sB, 10))
		assert.Contains(t, disposition, `filename="supplier-b_day_`)
		records, _ = f.usageCSV(t, adminUsagePath, f.adminToken, usageRange(dayStart, today)+"&supplier_id="+strconv.FormatInt(sB, 10))
		for _, record := range records[1:] {
			assert.Equal(t, strconv.Itoa(b1), record[2])
		}
		records, _ = f.usageCSV(t, vendorUsagePath, f.vendorBToken, usageRange(dayStart, today)+"&channel_ids="+strconv.Itoa(a1))
		assert.Len(t, records, 1, "another supplier's key exports nothing")

		// A name a spreadsheet would run as a formula is written as text.
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", a3).Update("name", "=HYPERLINK(1)").Error)
		t.Cleanup(func() {
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", a3).Update("name", "vendor").Error)
		})
		page, _ = f.usage(t, vendorUsagePath, f.vendorAToken, usageRange(dayStart, today)+"&include_zero=true&channel_ids="+strconv.Itoa(a3))
		require.Len(t, page.Items, 1)
		assert.Equal(t, "=HYPERLINK(1)", *page.Items[0].ChannelName, "the list shows the name as it is")
		records, _ = f.usageCSV(t, vendorUsagePath, f.vendorAToken, usageRange(dayStart, today)+"&include_zero=true&channel_ids="+strconv.Itoa(a3))
		require.Len(t, records, 2)
		assert.Equal(t, "'=HYPERLINK(1)", records[1][3])
		assert.Equal(t, "无消耗", records[1][16])
	})

	t.Run("permissions", func(t *testing.T) {
		query := "?" + usageRange(hourStart, hourEnd) + "&granularity=hour"
		for _, path := range []string{vendorUsagePath, vendorUsagePath + "/export"} {
			for _, token := range []string{f.plainToken, f.unboundToken, f.adminToken, f.rootToken} {
				recorder, _ := f.call(t, http.MethodGet, path+query, token, "")
				assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", path, token)
				assert.NotContains(t, recorder.Body.String(), "requests")
			}
		}
		for _, path := range []string{adminUsagePath, adminUsagePath + "/export"} {
			for _, token := range []string{f.plainToken, f.vendorAToken, f.vendorBToken, f.unboundToken} {
				recorder, _ := f.call(t, http.MethodGet, path+query, token, "")
				assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", path, token)
				assert.NotContains(t, recorder.Body.String(), "requests")
			}
		}
		for _, path := range []string{vendorUsagePath, vendorUsagePath + "/export", adminUsagePath, adminUsagePath + "/export"} {
			request := httptest.NewRequest(http.MethodGet, path+query, nil)
			recorder := httptest.NewRecorder()
			f.engine.ServeHTTP(recorder, request)
			assert.Equal(t, http.StatusUnauthorized, recorder.Code, "%s without credentials", path)
			assert.NotContains(t, recorder.Body.String(), "requests")
		}
	})
}

// poolUsageSumSelect sums pool_usage_hourly rows.
const poolUsageSumSelect = `COALESCE(SUM(requests), 0) AS requests, COALESCE(SUM(success), 0) AS success,
	COALESCE(SUM(rate_limited), 0) AS rate_limited, COALESCE(SUM(errors), 0) AS errors,
	COALESCE(SUM(input_tokens), 0) AS input_tokens, COALESCE(SUM(output_tokens), 0) AS output_tokens,
	COALESCE(SUM(cache_read_tokens), 0) AS cache_read_tokens, COALESCE(SUM(cache_write_tokens), 0) AS cache_write_tokens,
	COALESCE(SUM(list_cost_usd), 0) AS list_cost_usd`

// TestPoolUsageHourlySQLMatchesContract keeps deploy SQL 02d equal to the
// DDL of contract section 5.3, and 90_verify checking the table.
func TestPoolUsageHourlySQLMatchesContract(t *testing.T) {
	read := func(name string) string {
		raw, err := os.ReadFile("../deploy/vendor-iso/sql/" + name)
		require.NoError(t, err)
		return string(raw)
	}
	assert.Equal(t, sqlStatements(contractSQLBlock(t, "CREATE TABLE IF NOT EXISTS pool_usage_hourly")),
		sqlStatements(read("02d_pool_usage_hourly.sql")))
	assert.Contains(t, read("90_verify.sql"), "'pool_usage_hourly exists, owner'")
}
