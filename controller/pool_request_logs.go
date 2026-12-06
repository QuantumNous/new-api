package controller

import (
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// Pool request logs (docs/vendor-pool-pg-contract.md, pool_request_logs): the
// gateway writes one row per attempt on a pool key; vendors read their own
// (GET /api/supplier/logs[/stat]) and admins every supplier's
// (GET /api/pool/logs[/stat]). Read only, and never the billing logs table.

const (
	poolLogDefaultPageSize = 20
	poolLogMaxPageSize     = 100
	poolLogDefaultRange    = 24 * time.Hour
	poolLogMaxRange        = 31 * 24 * time.Hour
)

// poolRequestLogView is one attempt as the logs pages show it. SupplierName
// is set for admins only.
type poolRequestLogView struct {
	Id               int64   `json:"id"`
	CreatedAt        int64   `json:"created_at"`
	RequestId        string  `json:"request_id"`
	Attempt          int     `json:"attempt"`
	ChannelId        int64   `json:"channel_id"`
	ChannelName      string  `json:"channel_name"`
	SupplierId       int64   `json:"supplier_id"`
	SupplierName     *string `json:"supplier_name,omitempty"`
	QuotaGroupId     int64   `json:"quota_group_id"`
	QuotaGroupName   string  `json:"quota_group_name"`
	Pool             string  `json:"pool"`
	Model            string  `json:"model"`
	UpstreamModel    string  `json:"upstream_model"`
	Stream           bool    `json:"stream"`
	Outcome          string  `json:"outcome"`
	ErrorType        string  `json:"error_type"`
	UpstreamStatus   int     `json:"upstream_status"`
	LatencyMs        int     `json:"latency_ms"`
	TtftMs           int     `json:"ttft_ms"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	ListCostUsd      float64 `json:"list_cost_usd"`
	FinishReason     string  `json:"finish_reason"`
	// Kind is request or admit (an admission test); ErrorSource,
	// ErrorMessage and UpstreamRequestId describe a failed attempt in the
	// upstream's own words (contract section 5.2). Empty before deploy SQL
	// 02e, when every row is a request.
	Kind              string `json:"kind"`
	ErrorSource       string `json:"error_source"`
	ErrorMessage      string `json:"error_message"`
	UpstreamRequestId string `json:"upstream_request_id"`
}

// poolLogQuery is the parsed query of the four logs routes.
type poolLogQuery struct {
	filter   model.PoolRequestLogFilter
	page     int
	pageSize int
}

// poolLogQueryError is a query parameter the logs routes refuse.
type poolLogQueryError string

func (e poolLogQueryError) Error() string { return string(e) }

// parsePoolLogQuery reads the query parameters of the logs routes. A vendor
// (supplierID > 0) is confined to that supplier and its supplier_id parameter
// is ignored; an admin (supplierID 0) may pass a positive supplier_id.
func parsePoolLogQuery(c *gin.Context, supplierID int64, now time.Time) (poolLogQuery, error) {
	query := poolLogQuery{page: 1, pageSize: poolLogDefaultPageSize}
	positive := func(name string) (int64, error) {
		raw := c.Query(name)
		if raw == "" {
			return 0, nil
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			return 0, poolLogQueryError("invalid_parameter: " + name + " must be a positive integer")
		}
		return value, nil
	}
	var err error
	if raw := c.Query("p"); raw != "" {
		page, parseErr := strconv.Atoi(raw)
		if parseErr != nil {
			return query, poolLogQueryError("invalid_parameter: p must be an integer")
		}
		query.page = max(page, 1)
	}
	if raw := c.Query("page_size"); raw != "" {
		pageSize, parseErr := strconv.Atoi(raw)
		if parseErr != nil {
			return query, poolLogQueryError("invalid_parameter: page_size must be an integer")
		}
		if pageSize > 0 {
			query.pageSize = min(pageSize, poolLogMaxPageSize)
		}
	}

	filter := &query.filter
	if supplierID > 0 {
		filter.SupplierId = supplierID
	} else if filter.SupplierId, err = positive("supplier_id"); err != nil {
		return query, err
	}
	if filter.ChannelId, err = positive("channel_id"); err != nil {
		return query, err
	}
	if raw := c.Query("quota_group_id"); raw != "" {
		value, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || value < 0 {
			return query, poolLogQueryError("invalid_parameter: quota_group_id must be a non-negative integer")
		}
		filter.QuotaGroupId = &value
	}
	filter.ModelName = c.Query("model_name")
	filter.Outcome = c.Query("outcome")
	filter.RequestId = c.Query("request_id")
	switch kind := c.DefaultQuery("type", model.PoolRequestLogTypeAll); kind {
	case "", model.PoolRequestLogTypeAll, model.PoolRequestLogTypeSuccess, model.PoolRequestLogTypeError:
		filter.Type = kind
	default:
		return query, poolLogQueryError("invalid_parameter: type must be all, success or error")
	}
	switch kind := c.Query("kind"); kind {
	case "", model.PoolRequestLogKindRequest, model.PoolRequestLogKindAdmit:
		filter.Kind = kind
	default:
		return query, poolLogQueryError("invalid_parameter: kind must be request or admit")
	}

	// Timestamps are unix seconds; empty or 0 is not given.
	timestamp := func(name string) (int64, error) {
		raw := c.Query(name)
		if raw == "" {
			return 0, nil
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			return 0, poolLogQueryError("invalid_parameter: " + name + " must be unix seconds")
		}
		return value, nil
	}
	start, err := timestamp("start_timestamp")
	if err != nil {
		return query, err
	}
	end, err := timestamp("end_timestamp")
	if err != nil {
		return query, err
	}
	switch {
	case start == 0 && end == 0:
		filter.End = now
		filter.Start = now.Add(-poolLogDefaultRange)
	case end == 0:
		filter.Start = time.Unix(start, 0)
		filter.End = now
	case start == 0:
		filter.End = time.Unix(end, 0)
		filter.Start = filter.End.Add(-poolLogDefaultRange)
	default:
		filter.Start, filter.End = time.Unix(start, 0), time.Unix(end, 0)
	}
	if filter.End.Before(filter.Start) {
		return query, poolLogQueryError("invalid_time_range: start_timestamp is after end_timestamp")
	}
	if filter.End.Sub(filter.Start) > poolLogMaxRange {
		return query, poolLogQueryError("invalid_time_range: the time range is at most 31 days")
	}
	return query, nil
}

func VendorListPoolRequestLogs(c *gin.Context) {
	listPoolRequestLogs(c, int64(vendorSupplierID(c)))
}

func VendorStatPoolRequestLogs(c *gin.Context) {
	statPoolRequestLogs(c, int64(vendorSupplierID(c)))
}

func AdminListPoolRequestLogs(c *gin.Context) {
	listPoolRequestLogs(c, 0)
}

func AdminStatPoolRequestLogs(c *gin.Context) {
	statPoolRequestLogs(c, 0)
}

// listPoolRequestLogs serves one page of logs. supplierID > 0 is a vendor's
// own supplier; 0 is an admin, who also sees supplier names.
func listPoolRequestLogs(c *gin.Context, supplierID int64) {
	query, err := parsePoolLogQuery(c, supplierID, time.Now())
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	rows, total, err := model.ListPoolRequestLogs(query.filter, (query.page-1)*query.pageSize, query.pageSize)
	if err != nil {
		supplierDatabaseError(c, "list pool request logs", err)
		return
	}
	items, err := poolRequestLogViews(rows, supplierID)
	if err != nil {
		supplierDatabaseError(c, "pool request log names", err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":     items,
		"total":     total,
		"page":      query.page,
		"page_size": query.pageSize,
	})
}

func statPoolRequestLogs(c *gin.Context, supplierID int64) {
	now := time.Now()
	query, err := parsePoolLogQuery(c, supplierID, now)
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	stat, err := model.StatPoolRequestLogs(query.filter, now)
	if err != nil {
		supplierDatabaseError(c, "stat pool request logs", err)
		return
	}
	common.ApiSuccess(c, stat)
}

// poolRequestLogViews joins the channel, quota group and (for admins)
// supplier names; a name that cannot be found is an empty string. A vendor's
// lookups are confined to its own supplier.
func poolRequestLogViews(rows []model.PoolRequestLog, supplierID int64) ([]poolRequestLogView, error) {
	views := make([]poolRequestLogView, len(rows))
	if len(rows) == 0 {
		return views, nil
	}
	channelIDs, groupIDs := make([]int64, 0, len(rows)), make([]int64, 0, len(rows))
	for _, row := range rows {
		channelIDs = append(channelIDs, row.ChannelId)
		if row.QuotaGroupId > 0 {
			groupIDs = append(groupIDs, row.QuotaGroupId)
		}
	}
	channelNames, err := model.ChannelNamesByID(channelIDs, supplierID)
	if err != nil {
		return nil, err
	}
	groupNames, err := model.QuotaGroupNamesByID(groupIDs, supplierID)
	if err != nil {
		return nil, err
	}
	var supplierNames map[int64]string
	if supplierID == 0 {
		suppliers, err := model.ListSuppliers()
		if err != nil {
			return nil, err
		}
		supplierNames = make(map[int64]string, len(suppliers))
		for _, supplier := range suppliers {
			supplierNames[int64(supplier.Id)] = supplier.Name
		}
	}
	for i, row := range rows {
		views[i] = poolRequestLogView{
			Id: row.Id, CreatedAt: row.CreatedAt.Unix(), RequestId: row.RequestId, Attempt: row.Attempt,
			ChannelId: row.ChannelId, ChannelName: channelNames[row.ChannelId],
			SupplierId: row.SupplierId, QuotaGroupId: row.QuotaGroupId, QuotaGroupName: groupNames[row.QuotaGroupId],
			Pool: row.Pool, Model: row.Model, UpstreamModel: row.UpstreamModel, Stream: row.Stream,
			Outcome: row.Outcome, ErrorType: row.ErrorType, UpstreamStatus: row.UpstreamStatus,
			LatencyMs: row.LatencyMs, TtftMs: row.TtftMs,
			InputTokens: row.InputTokens, OutputTokens: row.OutputTokens,
			CacheReadTokens: row.CacheReadTokens, CacheWriteTokens: row.CacheWriteTokens,
			ListCostUsd: row.ListCostUsd, FinishReason: row.FinishReason,
			Kind: row.Kind, ErrorSource: row.ErrorSource, ErrorMessage: row.ErrorMessage,
			UpstreamRequestId: row.UpstreamRequestId,
		}
		if views[i].Kind == "" {
			views[i].Kind = model.PoolRequestLogKindRequest
		}
		if supplierNames != nil {
			name := supplierNames[row.SupplierId]
			views[i].SupplierName = &name
		}
	}
	return views, nil
}
