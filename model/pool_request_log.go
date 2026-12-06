package model

import (
	"time"

	"gorm.io/gorm"
)

// poolRequestLogsTable is written by the gateway, one row per attempt on a
// pool candidate, and created by deploy SQL 02c. New API only reads it; it is
// not the billing logs table.
const poolRequestLogsTable = "pool_request_logs"

// Pool request log types (the type query parameter).
const (
	PoolRequestLogTypeAll     = "all"
	PoolRequestLogTypeSuccess = "success"
	PoolRequestLogTypeError   = "error"
	// PoolRequestOutcomeOK is the outcome of a successful attempt.
	PoolRequestOutcomeOK = "ok"
)

// Pool request log kinds (pool_request_logs.kind, deploy SQL 02e): a real
// request, or one admission test of a key.
const (
	PoolRequestLogKindRequest = "request"
	PoolRequestLogKindAdmit   = "admit"
)

// poolRequestLogKindColumn came with deploy SQL 02e, together with
// error_source, error_message and upstream_request_id.
const poolRequestLogKindColumn = "kind"

// PoolRequestLog is one pool_request_logs row.
type PoolRequestLog struct {
	Id               int64     `gorm:"column:id"`
	CreatedAt        time.Time `gorm:"column:created_at"`
	RequestId        string    `gorm:"column:request_id"`
	Attempt          int       `gorm:"column:attempt"`
	ChannelId        int64     `gorm:"column:channel_id"`
	SupplierId       int64     `gorm:"column:supplier_id"`
	QuotaGroupId     int64     `gorm:"column:quota_group_id"`
	Pool             string    `gorm:"column:pool"`
	Model            string    `gorm:"column:model"`
	UpstreamModel    string    `gorm:"column:upstream_model"`
	Stream           bool      `gorm:"column:stream"`
	Outcome          string    `gorm:"column:outcome"`
	ErrorType        string    `gorm:"column:error_type"`
	UpstreamStatus   int       `gorm:"column:upstream_status"`
	LatencyMs        int       `gorm:"column:latency_ms"`
	TtftMs           int       `gorm:"column:ttft_ms"`
	InputTokens      int64     `gorm:"column:input_tokens"`
	OutputTokens     int64     `gorm:"column:output_tokens"`
	CacheReadTokens  int64     `gorm:"column:cache_read_tokens"`
	CacheWriteTokens int64     `gorm:"column:cache_write_tokens"`
	ListCostUsd      float64   `gorm:"column:list_cost_usd"`
	FinishReason     string    `gorm:"column:finish_reason"`
	// Kind, ErrorSource, ErrorMessage and UpstreamRequestId came with deploy
	// SQL 02e; a table without them reads them as empty.
	Kind              string `gorm:"column:kind"`
	ErrorSource       string `gorm:"column:error_source"`
	ErrorMessage      string `gorm:"column:error_message"`
	UpstreamRequestId string `gorm:"column:upstream_request_id"`
}

// PoolRequestLogFilter selects pool_request_logs rows. Zero values do not
// filter, except QuotaGroupId: nil does not filter and 0 selects the attempts
// made while the key was in no quota group.
type PoolRequestLogFilter struct {
	SupplierId   int64
	ChannelId    int64
	QuotaGroupId *int64
	ModelName    string // matches model or upstream_model
	Type         string // all (or empty), success (outcome ok), error (any other outcome)
	Outcome      string
	RequestId    string
	// Kind is request or admit; empty, or a table without the kind column
	// (before deploy SQL 02e), does not filter.
	Kind string
	// Start and End bound created_at (inclusive); zero values leave that side open.
	Start, End time.Time
}

// PoolRequestLogStat sums the rows of a filter.
type PoolRequestLogStat struct {
	ListCostUsd float64 `json:"list_cost_usd"`
	Requests    int64   `json:"requests"`
	RPM         int64   `json:"rpm"`
	TPM         int64   `json:"tpm"`
}

// PoolRequestLogsTableExists reports whether deploy SQL 02c has created
// pool_request_logs.
func PoolRequestLogsTableExists() bool {
	return DB.Migrator().HasTable(poolRequestLogsTable)
}

// withKnownColumns drops the conditions on columns the table does not have
// yet: Kind before deploy SQL 02e.
func (filter PoolRequestLogFilter) withKnownColumns() PoolRequestLogFilter {
	if filter.Kind != "" && !DB.Migrator().HasColumn(poolRequestLogsTable, poolRequestLogKindColumn) {
		filter.Kind = ""
	}
	return filter
}

// scope builds the query of the filter; withTime false ignores Start and End.
// Times are passed in UTC so SQLite, which stores them as text, compares them
// in order. The filter has been through withKnownColumns.
func (filter PoolRequestLogFilter) scope(withTime bool) *gorm.DB {
	query := DB.Table(poolRequestLogsTable)
	if filter.SupplierId > 0 {
		query = query.Where("supplier_id = ?", filter.SupplierId)
	}
	if filter.ChannelId > 0 {
		query = query.Where("channel_id = ?", filter.ChannelId)
	}
	if filter.QuotaGroupId != nil {
		query = query.Where("quota_group_id = ?", *filter.QuotaGroupId)
	}
	if filter.ModelName != "" {
		query = query.Where("(model = ? OR upstream_model = ?)", filter.ModelName, filter.ModelName)
	}
	switch filter.Type {
	case PoolRequestLogTypeSuccess:
		query = query.Where("outcome = ?", PoolRequestOutcomeOK)
	case PoolRequestLogTypeError:
		query = query.Where("outcome <> ?", PoolRequestOutcomeOK)
	}
	if filter.Outcome != "" {
		query = query.Where("outcome = ?", filter.Outcome)
	}
	if filter.RequestId != "" {
		query = query.Where("request_id = ?", filter.RequestId)
	}
	if filter.Kind != "" {
		query = query.Where("kind = ?", filter.Kind)
	}
	if withTime {
		if !filter.Start.IsZero() {
			query = query.Where("created_at >= ?", filter.Start.UTC())
		}
		if !filter.End.IsZero() {
			query = query.Where("created_at <= ?", filter.End.UTC())
		}
	}
	return query
}

// ListPoolRequestLogs returns one page of the filter's rows, newest first
// (created_at DESC, id DESC), and the number of rows. Before deploy SQL 02c
// creates the table the page is empty and the total 0; before deploy SQL 02e
// adds its columns they read as empty (Scan leaves a field the result has no
// column for as it is).
func ListPoolRequestLogs(filter PoolRequestLogFilter, offset, limit int) ([]PoolRequestLog, int64, error) {
	rows := make([]PoolRequestLog, 0)
	if !PoolRequestLogsTableExists() {
		return rows, 0, nil
	}
	filter = filter.withKnownColumns()
	var total int64
	if err := filter.scope(true).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return rows, 0, nil
	}
	if err := filter.scope(true).Order("created_at DESC").Order("id DESC").
		Offset(offset).Limit(limit).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// StatPoolRequestLogs sums list_cost_usd and counts the filter's rows, and
// counts the requests (rpm) and tokens (tpm: input + output + cache read +
// cache write) of the 60 seconds up to now under the same filter without its
// time range. All zero before deploy SQL 02c creates the table.
func StatPoolRequestLogs(filter PoolRequestLogFilter, now time.Time) (PoolRequestLogStat, error) {
	var stat PoolRequestLogStat
	if !PoolRequestLogsTableExists() {
		return stat, nil
	}
	filter = filter.withKnownColumns()
	var total struct {
		ListCostUsd float64
		Requests    int64
	}
	if err := filter.scope(true).
		Select("COALESCE(SUM(list_cost_usd), 0) AS list_cost_usd, COUNT(*) AS requests").
		Scan(&total).Error; err != nil {
		return stat, err
	}
	var recent struct {
		Requests int64
		Tokens   int64
	}
	if err := filter.scope(false).Where("created_at >= ?", now.Add(-time.Minute).UTC()).
		Select("COUNT(*) AS requests, " +
			"COALESCE(SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens), 0) AS tokens").
		Scan(&recent).Error; err != nil {
		return stat, err
	}
	stat.ListCostUsd, stat.Requests = total.ListCostUsd, total.Requests
	stat.RPM, stat.TPM = recent.Requests, recent.Tokens
	return stat, nil
}

// ChannelNamesByID returns the names of the channels, by id. supplierID > 0
// only looks at that supplier's channels, so a vendor never learns another
// supplier's key name.
func ChannelNamesByID(ids []int64, supplierID int64) (map[int64]string, error) {
	return namesByID(DB.Model(&Channel{}), ids, supplierID)
}

// QuotaGroupNamesByID returns the names of the quota groups, by id, confined
// to one supplier when supplierID > 0.
func QuotaGroupNamesByID(ids []int64, supplierID int64) (map[int64]string, error) {
	return namesByID(DB.Model(&QuotaGroup{}), ids, supplierID)
}

func namesByID(query *gorm.DB, ids []int64, supplierID int64) (map[int64]string, error) {
	names := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}
	query = query.Select("id, name").Where("id IN ?", ids)
	if supplierID > 0 {
		query = query.Where("supplier_id = ?", supplierID)
	}
	var rows []struct {
		Id   int64
		Name string
	}
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		names[row.Id] = row.Name
	}
	return names, nil
}
