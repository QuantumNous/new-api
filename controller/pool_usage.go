package controller

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// Pool usage (docs/vendor-pool-pg-contract.md section 5.3): sums of
// pool_usage_hourly by hour or by day of UTC+8, per key, per quota group or
// all together. Vendors read their own supplier (GET /api/supplier/usage[/export]),
// admins any (GET /api/pool/usage[/export]). Read only.

const (
	poolUsageDefaultPageSize = 50
	poolUsageMaxPageSize     = 200
	poolUsageMaxHourRange    = 31 * 24 * time.Hour
	poolUsageMaxDayRange     = 366 * 24 * time.Hour
	poolUsageMaxChannelIDs   = 1000
	// poolUsageTZ is the only time zone the routes take, for now.
	poolUsageTZ = "+08:00"
	// poolUsageLagHint is when the admin page flags the summary as behind.
	poolUsageLagHint = 15 * time.Minute
)

// poolUsageZone is UTC+8 (China has no daylight saving time).
var poolUsageZone = time.FixedZone("UTC+8", 8*60*60)

// Sources of a row as the routes name them.
const (
	poolUsageSourceLog      = "log"
	poolUsageSourceBackfill = "backfill"
	poolUsageSourceMixed    = "mixed"
	poolUsageSourceNone     = "none"
)

// poolUsageRequest is the parsed query of the four usage routes.
type poolUsageRequest struct {
	query       model.PoolUsageQuery
	includeZero bool
	page        int
	pageSize    int
}

func (request poolUsageRequest) periodSeconds() int64 {
	if request.query.Day {
		return 24 * 60 * 60
	}
	return 60 * 60
}

// parsePoolUsageRequest reads the query parameters of the usage routes. A
// vendor (supplierID > 0) is confined to that supplier and its supplier_id
// parameter is ignored; an admin (supplierID 0) may pass a positive
// supplier_id.
func parsePoolUsageRequest(c *gin.Context, supplierID int64) (poolUsageRequest, error) {
	request := poolUsageRequest{page: 1, pageSize: poolUsageDefaultPageSize}
	invalid := func(message string) error { return poolLogQueryError("invalid_parameter: " + message) }
	if raw := c.Query("p"); raw != "" {
		page, err := strconv.Atoi(raw)
		if err != nil {
			return request, invalid("p must be an integer")
		}
		request.page = max(page, 1)
	}
	if raw := c.Query("page_size"); raw != "" {
		pageSize, err := strconv.Atoi(raw)
		if err != nil {
			return request, invalid("page_size must be an integer")
		}
		if pageSize > 0 {
			request.pageSize = min(pageSize, poolUsageMaxPageSize)
		}
	}

	query := &request.query
	switch granularity := c.DefaultQuery("granularity", "day"); granularity {
	case "day":
		query.Day = true
	case "hour":
	default:
		return request, invalid("granularity must be hour or day")
	}
	// A "+" left unencoded in a query string reads as a space.
	if tz := c.Query("tz"); tz != "" && tz != poolUsageTZ && tz != " 08:00" {
		return request, invalid("tz must be +08:00")
	}
	switch dim := c.DefaultQuery("dim", model.PoolUsageDimKey); dim {
	case model.PoolUsageDimKey, model.PoolUsageDimGroup, model.PoolUsageDimAll:
		query.Dim = dim
	default:
		return request, invalid("dim must be key, group or all")
	}
	boolean := func(name string) (bool, error) {
		raw := c.Query(name)
		if raw == "" {
			return false, nil
		}
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return false, invalid(name + " must be true or false")
		}
		return value, nil
	}
	var err error
	if query.SplitModel, err = boolean("split_model"); err != nil {
		return request, err
	}
	if request.includeZero, err = boolean("include_zero"); err != nil {
		return request, err
	}
	request.includeZero = request.includeZero && query.Dim == model.PoolUsageDimKey

	if supplierID > 0 {
		query.SupplierId = supplierID
	} else if raw := c.Query("supplier_id"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			return request, invalid("supplier_id must be a positive integer")
		}
		query.SupplierId = value
	}
	if raw := strings.TrimSpace(c.Query("channel_ids")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			id, err := strconv.ParseInt(part, 10, 64)
			if err != nil || id <= 0 {
				return request, invalid("channel_ids must be positive integers separated by commas")
			}
			query.ChannelIds = append(query.ChannelIds, id)
		}
		if len(query.ChannelIds) > poolUsageMaxChannelIDs {
			return request, invalid(fmt.Sprintf("channel_ids takes at most %d ids", poolUsageMaxChannelIDs))
		}
	}
	if raw := c.Query("quota_group_id"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			return request, invalid("quota_group_id must be a non-negative integer")
		}
		query.QuotaGroupId = &value
	}
	query.Model = c.Query("model")
	query.CloudType = c.Query("cloud_type")
	query.Region = c.Query("region")

	timestamp := func(name string) (int64, error) {
		raw := c.Query(name)
		if raw == "" {
			return 0, invalid(name + " is required")
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			return 0, invalid(name + " must be unix seconds")
		}
		if value%3600 != 0 {
			return 0, invalid(name + " must be on the hour")
		}
		if query.Day && (value+8*3600)%86400 != 0 {
			return 0, invalid(name + " must be 00:00 of UTC+8 for granularity day")
		}
		return value, nil
	}
	start, err := timestamp("start_timestamp")
	if err != nil {
		return request, err
	}
	end, err := timestamp("end_timestamp")
	if err != nil {
		return request, err
	}
	query.Start, query.End = time.Unix(start, 0), time.Unix(end, 0)
	if !query.End.After(query.Start) {
		return request, poolLogQueryError("invalid_time_range: end_timestamp must be after start_timestamp")
	}
	if query.Day && query.End.Sub(query.Start) > poolUsageMaxDayRange {
		return request, poolLogQueryError("invalid_time_range: granularity day spans at most 366 days")
	}
	if !query.Day && query.End.Sub(query.Start) > poolUsageMaxHourRange {
		return request, poolLogQueryError("invalid_time_range: granularity hour spans at most 31 days")
	}
	return request, nil
}

// poolUsageItem is one row of the usage list. The key fields are set for dim
// key, the quota group fields for dim key and group, KeyCount for dim group
// and Model when split by model.
type poolUsageItem struct {
	PeriodStart    int64   `json:"period_start"`
	PeriodEnd      int64   `json:"period_end"`
	ChannelId      *int64  `json:"channel_id,omitempty"`
	ChannelName    *string `json:"channel_name,omitempty"`
	QuotaGroupId   *int64  `json:"quota_group_id,omitempty"`
	QuotaGroupName *string `json:"quota_group_name,omitempty"`
	CloudType      *string `json:"cloud_type,omitempty"`
	Region         *string `json:"region,omitempty"`
	KeyCount       *int64  `json:"key_count,omitempty"`
	Model          *string `json:"model,omitempty"`
	model.PoolUsageSums
	Source     string `json:"source"`
	InProgress bool   `json:"in_progress"`
}

// poolUsageGroupTotal sums one key (dim key) or quota group (dim group).
type poolUsageGroupTotal struct {
	ChannelId    *int64 `json:"channel_id,omitempty"`
	QuotaGroupId *int64 `json:"quota_group_id,omitempty"`
	model.PoolUsageSums
}

// poolUsageTotals sums the whole range; SuccessRate is success / requests,
// nil without requests.
type poolUsageTotals struct {
	model.PoolUsageSums
	SuccessRate *float64 `json:"success_rate"`
}

// poolUsageHealth tells the admin page when the summary is behind or a model
// seems to have no price.
type poolUsageHealth struct {
	LagSeconds    *int64 `json:"lag_seconds"`
	ZeroCostHours int64  `json:"zero_cost_hours"`
}

// poolUsageResult is everything a usage request needs besides the rows:
// totals per key or group (zero keys included), the keys without usage, and
// the names to show.
type poolUsageResult struct {
	request        poolUsageRequest
	supplierID     int64 // 0 = admin
	totals         []model.PoolUsageTotal
	zeroKeys       []model.PoolUsageKey
	channelNames   map[int64]string
	groupNames     map[int64]string
	now            time.Time
	baseRowCount   int64
	totalRowCount  int64
	allSums        model.PoolUsageSums
	groupTotalList []poolUsageGroupTotal
}

// loadPoolUsage reads the totals of the request and the keys without usage
// (include_zero), and the names of the keys and groups involved.
func loadPoolUsage(request poolUsageRequest, supplierID int64, now time.Time) (*poolUsageResult, error) {
	result := &poolUsageResult{request: request, supplierID: supplierID, now: now,
		channelNames: map[int64]string{}, groupNames: map[int64]string{}}
	totals, err := model.PoolUsageTotals(request.query)
	if err != nil {
		return nil, err
	}
	result.totals = totals
	used := make(map[int64]bool, len(totals))
	for _, total := range totals {
		used[total.DimId] = true
		result.baseRowCount += total.RowCount
		result.allSums.Add(total.PoolUsageSums)
	}
	// Before deploy SQL 02d there are no rows, zero rows included.
	if request.includeZero && model.PoolUsageReady() {
		keys, err := model.ListPoolUsageKeys(request.query.PoolUsageFilter)
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			if !used[key.Id] {
				result.zeroKeys = append(result.zeroKeys, key)
			}
		}
	}
	result.totalRowCount = result.baseRowCount + int64(len(result.zeroKeys))

	// Group totals in id order, the zero keys merged in.
	switch request.query.Dim {
	case model.PoolUsageDimKey:
		zero := 0
		for _, total := range totals {
			for zero < len(result.zeroKeys) && result.zeroKeys[zero].Id < total.DimId {
				id := result.zeroKeys[zero].Id
				result.groupTotalList = append(result.groupTotalList, poolUsageGroupTotal{ChannelId: &id})
				zero++
			}
			id := total.DimId
			result.groupTotalList = append(result.groupTotalList, poolUsageGroupTotal{ChannelId: &id, PoolUsageSums: total.PoolUsageSums})
		}
		for ; zero < len(result.zeroKeys); zero++ {
			id := result.zeroKeys[zero].Id
			result.groupTotalList = append(result.groupTotalList, poolUsageGroupTotal{ChannelId: &id})
		}
	case model.PoolUsageDimGroup:
		for _, total := range totals {
			id := total.DimId
			result.groupTotalList = append(result.groupTotalList, poolUsageGroupTotal{QuotaGroupId: &id, PoolUsageSums: total.PoolUsageSums})
		}
	}
	if result.groupTotalList == nil {
		result.groupTotalList = []poolUsageGroupTotal{}
	}
	return result, nil
}

// loadNames looks up the names of the keys and quota groups, confined to the
// vendor's own supplier.
func (result *poolUsageResult) loadNames(channelIDs, groupIDs []int64) error {
	names, err := model.ChannelNamesByID(channelIDs, result.supplierID)
	if err != nil {
		return err
	}
	for id, name := range names {
		result.channelNames[id] = name
	}
	names, err = model.QuotaGroupNamesByID(groupIDs, result.supplierID)
	if err != nil {
		return err
	}
	for id, name := range names {
		result.groupNames[id] = name
	}
	return nil
}

func poolUsageSourceOf(row model.PoolUsageRow) string {
	switch {
	case row.MinSource == model.PoolUsageSourceLog && row.MaxSource == model.PoolUsageSourceLog:
		return poolUsageSourceLog
	case row.MinSource == model.PoolUsageSourceBackfill && row.MaxSource == model.PoolUsageSourceBackfill:
		return poolUsageSourceBackfill
	default:
		return poolUsageSourceMixed
	}
}

// item is the list row of a summed row.
func (result *poolUsageResult) item(row model.PoolUsageRow) poolUsageItem {
	query := result.request.query
	end := row.PeriodStart + result.request.periodSeconds()
	item := poolUsageItem{PeriodStart: row.PeriodStart, PeriodEnd: end, PoolUsageSums: row.PoolUsageSums,
		Source: poolUsageSourceOf(row), InProgress: end > result.now.Unix()}
	switch query.Dim {
	case model.PoolUsageDimKey:
		channelID, channelName, groupID, groupName := row.ChannelId, result.channelNames[row.ChannelId], row.QuotaGroupId, result.groupNames[row.QuotaGroupId]
		cloudType, region := row.CloudType, row.Region
		item.ChannelId, item.ChannelName, item.QuotaGroupId, item.QuotaGroupName = &channelID, &channelName, &groupID, &groupName
		item.CloudType, item.Region = &cloudType, &region
	case model.PoolUsageDimGroup:
		groupID, groupName, keyCount := row.QuotaGroupId, result.groupNames[row.QuotaGroupId], row.KeyCount
		item.QuotaGroupId, item.QuotaGroupName, item.KeyCount = &groupID, &groupName, &keyCount
	}
	if query.SplitModel {
		modelName := row.Model
		item.Model = &modelName
	}
	return item
}

// zeroItem is the one all-zero row of a key without usage in the range.
func (result *poolUsageResult) zeroItem(key model.PoolUsageKey) poolUsageItem {
	query := result.request.query
	channelID, channelName, groupID := key.Id, key.Name, key.QuotaGroupId
	groupName, cloudType, region := result.groupNames[key.QuotaGroupId], model.PoolCloudType(key.Type), key.PoolRegion
	item := poolUsageItem{PeriodStart: query.Start.Unix(), PeriodEnd: query.End.Unix(),
		ChannelId: &channelID, ChannelName: &channelName, QuotaGroupId: &groupID, QuotaGroupName: &groupName,
		CloudType: &cloudType, Region: &region, Source: poolUsageSourceNone, InProgress: query.End.After(result.now)}
	if query.SplitModel {
		empty := ""
		item.Model = &empty
	}
	return item
}

// page returns the list rows from offset: the summed rows in their order,
// with each key without usage as one row in its place by id.
func (result *poolUsageResult) page(offset, limit int) ([]poolUsageItem, error) {
	pageEnd := int64(offset + limit)
	// Walk the keys in id order to find which summed rows and which zero keys
	// fall in the page.
	var baseOffset, baseCount int64 = -1, 0
	zeroInPage := make([]model.PoolUsageKey, 0)
	var position, basePosition int64
	zero := 0
	takeZero := func(key model.PoolUsageKey) {
		if position >= int64(offset) && position < pageEnd {
			zeroInPage = append(zeroInPage, key)
		}
		position++
	}
	for _, total := range result.totals {
		for zero < len(result.zeroKeys) && result.zeroKeys[zero].Id < total.DimId {
			takeZero(result.zeroKeys[zero])
			zero++
		}
		from, to := max(position, int64(offset)), min(position+total.RowCount, pageEnd)
		if from < to {
			if baseOffset < 0 {
				baseOffset = basePosition + from - position
			}
			baseCount += to - from
		}
		position += total.RowCount
		basePosition += total.RowCount
	}
	for ; zero < len(result.zeroKeys); zero++ {
		takeZero(result.zeroKeys[zero])
	}

	rows := make([]model.PoolUsageRow, 0)
	if baseCount > 0 {
		var err error
		if rows, err = model.ListPoolUsageRows(result.request.query, int(baseOffset), int(baseCount)); err != nil {
			return nil, err
		}
	}
	channelIDs, groupIDs := make([]int64, 0, len(rows)), make([]int64, 0, len(rows))
	for _, row := range rows {
		channelIDs = append(channelIDs, row.ChannelId)
		groupIDs = append(groupIDs, row.QuotaGroupId)
	}
	for _, key := range zeroInPage {
		groupIDs = append(groupIDs, key.QuotaGroupId)
	}
	if err := result.loadNames(channelIDs, groupIDs); err != nil {
		return nil, err
	}
	items := make([]poolUsageItem, 0, len(rows)+len(zeroInPage))
	zero = 0
	for _, row := range rows {
		for zero < len(zeroInPage) && zeroInPage[zero].Id < row.ChannelId {
			items = append(items, result.zeroItem(zeroInPage[zero]))
			zero++
		}
		items = append(items, result.item(row))
	}
	for ; zero < len(zeroInPage); zero++ {
		items = append(items, result.zeroItem(zeroInPage[zero]))
	}
	return items, nil
}

func VendorListPoolUsage(c *gin.Context)   { listPoolUsage(c, int64(vendorSupplierID(c))) }
func VendorExportPoolUsage(c *gin.Context) { exportPoolUsage(c, int64(vendorSupplierID(c))) }
func AdminListPoolUsage(c *gin.Context)    { listPoolUsage(c, 0) }
func AdminExportPoolUsage(c *gin.Context)  { exportPoolUsage(c, 0) }

// listPoolUsage serves one page of usage rows with the totals. supplierID >
// 0 is a vendor's own supplier; 0 is an admin, who also gets the supplier
// name and the health of the summary.
func listPoolUsage(c *gin.Context, supplierID int64) {
	request, err := parsePoolUsageRequest(c, supplierID)
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	now := time.Now()
	result, err := loadPoolUsage(request, supplierID, now)
	if err != nil {
		supplierDatabaseError(c, "list pool usage", err)
		return
	}
	items, err := result.page((request.page-1)*request.pageSize, request.pageSize)
	if err != nil {
		supplierDatabaseError(c, "list pool usage rows", err)
		return
	}
	updatedAt, err := model.PoolUsageHourlyLastRunAt()
	if err != nil {
		supplierDatabaseError(c, "pool usage updated at", err)
		return
	}
	totals := poolUsageTotals{PoolUsageSums: result.allSums}
	if totals.Requests > 0 {
		rate := float64(totals.Success) / float64(totals.Requests)
		totals.SuccessRate = &rate
	}
	data := gin.H{
		"items":        items,
		"total":        result.totalRowCount,
		"page":         request.page,
		"page_size":    request.pageSize,
		"group_totals": result.groupTotalList,
		"totals":       totals,
		"updated_at":   updatedAt,
	}
	if supplierID == 0 {
		var supplierName *string
		if request.query.SupplierId > 0 {
			if supplier, err := model.GetSupplierByID(int(request.query.SupplierId)); err == nil {
				supplierName = &supplier.Name
			}
		}
		health := poolUsageHealth{}
		if updatedAt != nil {
			lag := max(now.Unix()-*updatedAt, 0)
			health.LagSeconds = &lag
		}
		if health.ZeroCostHours, err = model.PoolUsageZeroCostHours(request.query.PoolUsageFilter); err != nil {
			supplierDatabaseError(c, "pool usage zero cost hours", err)
			return
		}
		data["supplier_name"] = supplierName
		data["health"] = health
	}
	common.ApiSuccess(c, data)
}

// poolUsageCSVTime is a period bound in UTC+8, "2006-01-02 15:04"; the end of
// a day is the next day's 00:00.
func poolUsageCSVTime(unix int64) string {
	return time.Unix(unix, 0).In(poolUsageZone).Format("2006-01-02 15:04")
}

var poolUsageCSVSources = map[string]string{
	poolUsageSourceLog:      "实时",
	poolUsageSourceBackfill: "补录",
	poolUsageSourceMixed:    "实时+补录",
	poolUsageSourceNone:     "无消耗",
}

// poolUsageFileName is <supplier_code>_<按天|按小时>_<span>_UTC+8.csv: the
// span is YYYYMMDD-YYYYMMDD (last day included) when both bounds are 00:00
// of UTC+8, else YYYYMMDDTHHMM-YYYYMMDDTHHMM with an end at 00:00 written as
// 24:00 of the day before. ascii replaces the granularity with day or hour.
func poolUsageFileName(code string, request poolUsageRequest, ascii bool) string {
	granularity := "按小时"
	if request.query.Day {
		granularity = "按天"
	}
	if ascii {
		granularity = map[bool]string{true: "day", false: "hour"}[request.query.Day]
	}
	start, end := request.query.Start.In(poolUsageZone), request.query.End.In(poolUsageZone)
	var span string
	if start.Hour() == 0 && end.Hour() == 0 {
		span = start.Format("20060102") + "-" + end.Add(-time.Hour).Format("20060102")
	} else {
		last := end.Add(-time.Hour)
		span = start.Format("20060102T1504") + "-" + last.Format("20060102") + fmt.Sprintf("T%02d00", last.Hour()+1)
	}
	return code + "_" + granularity + "_" + span + "_UTC+8.csv"
}

// asciiFileName keeps the letters, digits and ._+- of a file name for the
// plain filename= parameter and replaces every other byte with _.
func asciiFileName(name string) string {
	safe := []byte(name)
	for i, b := range safe {
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte("._+-", b) >= 0) {
			safe[i] = '_'
		}
	}
	return string(safe)
}

// csvText keeps a spreadsheet from reading a name as a formula: a cell that
// starts with = + - @, a tab or a carriage return gets a leading '.
func csvText(value string) string {
	if value != "" && strings.IndexByte("=+-@\t\r", value[0]) >= 0 {
		return "'" + value
	}
	return value
}

// rfc5987Encode percent-encodes value for a filename*= parameter: every byte
// but the attr-char of RFC 5987.
func rfc5987Encode(value string) string {
	var encoded strings.Builder
	for _, b := range []byte(value) {
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', strings.IndexByte("!#$&+-.^_`|~", b) >= 0:
			encoded.WriteByte(b)
		default:
			fmt.Fprintf(&encoded, "%%%02X", b)
		}
	}
	return encoded.String()
}

// poolUsageSupplierCode is the supplier code of the file name: the vendor's
// or the admin's supplier_id, "all" for every supplier.
func poolUsageSupplierCode(supplierID int64) string {
	if supplierID <= 0 {
		return "all"
	}
	supplier, err := model.GetSupplierByID(int(supplierID))
	if err != nil || supplier.Code == "" {
		return "supplier-" + strconv.FormatInt(supplierID, 10)
	}
	return supplier.Code
}

// exportPoolUsage writes every row of the request as CSV (UTF-8 with BOM),
// in the list's order, without subtotals or totals.
func exportPoolUsage(c *gin.Context, supplierID int64) {
	request, err := parsePoolUsageRequest(c, supplierID)
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	query := request.query
	result, err := loadPoolUsage(request, supplierID, time.Now())
	if err != nil {
		supplierDatabaseError(c, "export pool usage", err)
		return
	}
	// Every key or group of the range is in the totals, so one lookup names them all.
	channelIDs, groupIDs := make([]int64, 0), make([]int64, 0)
	switch query.Dim {
	case model.PoolUsageDimKey:
		for _, total := range result.totals {
			channelIDs = append(channelIDs, total.DimId)
		}
		groups, err := model.PoolUsageTotals(model.PoolUsageQuery{PoolUsageFilter: query.PoolUsageFilter, Dim: model.PoolUsageDimGroup, Day: query.Day})
		if err != nil {
			supplierDatabaseError(c, "export pool usage groups", err)
			return
		}
		for _, group := range groups {
			groupIDs = append(groupIDs, group.DimId)
		}
		for _, key := range result.zeroKeys {
			groupIDs = append(groupIDs, key.QuotaGroupId)
		}
	case model.PoolUsageDimGroup:
		for _, total := range result.totals {
			groupIDs = append(groupIDs, total.DimId)
		}
	}
	if err := result.loadNames(channelIDs, groupIDs); err != nil {
		supplierDatabaseError(c, "export pool usage names", err)
		return
	}

	header := []string{"时段开始(北京时间)", "时段结束"}
	switch query.Dim {
	case model.PoolUsageDimKey:
		header = append(header, "Key ID", "Key 名称", "配额组", "云类型", "区域")
	case model.PoolUsageDimGroup:
		header = append(header, "配额组", "Key 数")
	}
	if query.SplitModel {
		header = append(header, "模型")
	}
	header = append(header, "请求数", "成功", "限流", "失败", "输入token", "输出token", "缓存读token", "缓存写token", "金额USD(官方标价)", "数据来源")

	code := poolUsageSupplierCode(query.SupplierId)
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="`+asciiFileName(poolUsageFileName(code, request, true))+`"; filename*=UTF-8''`+
		rfc5987Encode(poolUsageFileName(code, request, false)))
	c.Status(http.StatusOK)
	if _, err := c.Writer.Write([]byte("\xEF\xBB\xBF")); err != nil {
		return
	}
	writer := csv.NewWriter(c.Writer)
	writer.UseCRLF = true
	groupName := func(id int64) string {
		if id == 0 {
			return "无"
		}
		if name, ok := result.groupNames[id]; ok && name != "" {
			return csvText(name)
		}
		return "#" + strconv.FormatInt(id, 10)
	}
	write := func(item poolUsageItem) error {
		record := []string{poolUsageCSVTime(item.PeriodStart), poolUsageCSVTime(item.PeriodEnd)}
		switch query.Dim {
		case model.PoolUsageDimKey:
			record = append(record, strconv.FormatInt(*item.ChannelId, 10), csvText(*item.ChannelName), groupName(*item.QuotaGroupId),
				*item.CloudType, csvText(*item.Region))
		case model.PoolUsageDimGroup:
			record = append(record, groupName(*item.QuotaGroupId), strconv.FormatInt(*item.KeyCount, 10))
		}
		if query.SplitModel {
			record = append(record, csvText(*item.Model))
		}
		sums := item.PoolUsageSums
		for _, value := range []int64{sums.Requests, sums.Success, sums.RateLimited, sums.Errors,
			sums.InputTokens, sums.OutputTokens, sums.CacheReadTokens, sums.CacheWriteTokens} {
			record = append(record, strconv.FormatInt(value, 10))
		}
		record = append(record, strconv.FormatFloat(sums.ListCostUsd, 'f', 6, 64), poolUsageCSVSources[item.Source])
		return writer.Write(record)
	}
	if err := writer.Write(header); err != nil {
		return
	}
	zero := 0
	err = model.EachPoolUsageRow(query, func(row model.PoolUsageRow) error {
		for zero < len(result.zeroKeys) && result.zeroKeys[zero].Id < row.ChannelId {
			if err := write(result.zeroItem(result.zeroKeys[zero])); err != nil {
				return err
			}
			zero++
		}
		return write(result.item(row))
	})
	for ; err == nil && zero < len(result.zeroKeys); zero++ {
		err = write(result.zeroItem(result.zeroKeys[zero]))
	}
	writer.Flush()
	if err == nil {
		err = writer.Error()
	}
	if err != nil {
		// The status is sent; the file is cut short and the error only logged.
		common.SysError(common.LogText("export pool usage failed: user_id=%d, error=%v", c.GetInt("id"), err))
	}
}
