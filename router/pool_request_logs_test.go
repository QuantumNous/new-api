package router

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Pool request logs: GET /api/supplier/logs[/stat] for vendors and
// GET /api/pool/logs[/stat] for admins, reading the gateway's
// pool_request_logs (contract section 5.2, deploy SQL 02c).

type poolLogItem struct {
	ID               int64   `json:"id"`
	CreatedAt        int64   `json:"created_at"`
	RequestID        string  `json:"request_id"`
	Attempt          int     `json:"attempt"`
	ChannelID        int64   `json:"channel_id"`
	ChannelName      string  `json:"channel_name"`
	SupplierID       int64   `json:"supplier_id"`
	SupplierName     *string `json:"supplier_name"`
	QuotaGroupID     int64   `json:"quota_group_id"`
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
}

type poolLogPage struct {
	Items    []poolLogItem `json:"items"`
	Total    int64         `json:"total"`
	Page     int           `json:"page"`
	PageSize int           `json:"page_size"`
}

type poolLogStat struct {
	ListCostUsd float64 `json:"list_cost_usd"`
	Requests    int64   `json:"requests"`
	RPM         int64   `json:"rpm"`
	TPM         int64   `json:"tpm"`
}

// poolLogRow is a pool_request_logs row to insert.
type poolLogRow struct {
	createdAt                                time.Time
	requestID                                string
	attempt                                  int
	channelID, supplierID, quotaGroupID      int
	model, upstreamModel, outcome, errorType string
	stream                                   bool
	upstreamStatus, latencyMs, ttftMs        int
	input, output, cacheRead, cacheWrite     int64
	cost                                     float64
	finishReason                             string
}

// createPoolRequestLogsTable creates pool_request_logs with the DDL of
// contract section 5.2. SQLite only auto-increments an INTEGER PRIMARY KEY
// and reads TIMESTAMP columns back as times; PostgreSQL runs it as written.
func createPoolRequestLogsTable(t *testing.T) {
	t.Helper()
	ddl := contractSQLBlock(t, "CREATE TABLE IF NOT EXISTS pool_request_logs")
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		ddl = strings.NewReplacer("bigserial PRIMARY KEY", "INTEGER PRIMARY KEY AUTOINCREMENT", "timestamptz", "TIMESTAMP").Replace(ddl)
		// SQLite has no ADD COLUMN IF NOT EXISTS; CREATE TABLE above already has log_id.
		ddl = strings.Replace(ddl, "ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS log_id uuid;", "", 1)
	}
	require.NoError(t, model.DB.Exec(ddl).Error)
	t.Cleanup(func() { require.NoError(t, model.DB.Exec("DROP TABLE IF EXISTS pool_request_logs").Error) })
}

func insertPoolLog(t *testing.T, row poolLogRow) {
	t.Helper()
	if row.attempt == 0 {
		row.attempt = 1
	}
	require.NoError(t, model.DB.Exec(`INSERT INTO pool_request_logs (created_at, request_id, attempt, channel_id, supplier_id,
		quota_group_id, pool, model, upstream_model, stream, outcome, error_type, upstream_status, latency_ms, ttft_ms,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, list_cost_usd, finish_reason)
		VALUES (?, ?, ?, ?, ?, ?, 'claude', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.createdAt.UTC(), row.requestID, row.attempt, row.channelID, row.supplierID, row.quotaGroupID,
		row.model, row.upstreamModel, row.stream, row.outcome, row.errorType, row.upstreamStatus, row.latencyMs, row.ttftMs,
		row.input, row.output, row.cacheRead, row.cacheWrite, row.cost, row.finishReason).Error)
}

func (f *vendorFixture) poolLogs(t *testing.T, path, token, query string) (poolLogPage, string) {
	t.Helper()
	recorder, response := f.call(t, http.MethodGet, path+"?"+query, token, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.True(t, response.Success, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	var page poolLogPage
	require.NoError(t, common.Unmarshal(response.Data, &page))
	return page, recorder.Body.String()
}

func (f *vendorFixture) poolLogStat(t *testing.T, path, token, query string) poolLogStat {
	t.Helper()
	recorder, response := f.call(t, http.MethodGet, path+"/stat?"+query, token, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.True(t, response.Success, recorder.Body.String())
	var stat poolLogStat
	require.NoError(t, common.Unmarshal(response.Data, &stat))
	return stat
}

func poolLogRequestIDs(page poolLogPage) []string {
	ids := make([]string, len(page.Items))
	for i, item := range page.Items {
		ids[i] = item.RequestID
	}
	return ids
}

const (
	vendorLogsPath = "/api/supplier/logs"
	adminLogsPath  = "/api/pool/logs"
)

func TestPoolRequestLogs(t *testing.T) {
	f := setupVendorChannelTest(t)
	aIDs := f.addVendorChannels(t, f.vendorAToken, "batch", "test-key-l1|us-east-1\ntest-key-l2|us-east-1", "")
	require.Len(t, aIDs, 2)
	a1, a2 := aIDs[0], aIDs[1]
	b1 := f.addVendorChannels(t, f.vendorBToken, "single", "test-key-l3|us-east-1", "")[0]
	group := f.createGroup(t, "/api/supplier/quota_groups", f.vendorAToken, `{"name":"acct-logs","cloud_type":"aws"}`)
	otherGroup := f.createGroup(t, "/api/supplier/quota_groups", f.vendorBToken, `{"name":"acct-b","cloud_type":"aws"}`)
	sA, sB := f.supplierA.Id, f.supplierB.Id
	missingChannel := 999999

	t.Run("before deploy SQL 02c the lists are empty and the stats zero", func(t *testing.T) {
		require.False(t, model.PoolRequestLogsTableExists())
		for _, call := range []struct{ path, token string }{{vendorLogsPath, f.vendorAToken}, {adminLogsPath, f.adminToken}} {
			page, body := f.poolLogs(t, call.path, call.token, "")
			assert.Empty(t, page.Items)
			assert.Contains(t, body, `"items":[]`)
			assert.Zero(t, page.Total)
			assert.Equal(t, 1, page.Page)
			assert.Equal(t, 20, page.PageSize)
			assert.Equal(t, poolLogStat{}, f.poolLogStat(t, call.path, call.token, ""))
		}
	})

	createPoolRequestLogsTable(t)
	now := time.Now().UTC().Truncate(time.Second)
	rows := []poolLogRow{
		// Supplier A, last 24 hours.
		{createdAt: now.Add(-10 * time.Second), requestID: "req-1", channelID: a1, supplierID: sA, quotaGroupID: group.ID,
			model: "claude-x", upstreamModel: "us.anthropic.claude-x", outcome: "ok", stream: true, upstreamStatus: 200,
			latencyMs: 2300, ttftMs: 400, input: 100, output: 50, cacheRead: 10, cacheWrite: 5, cost: 0.5, finishReason: "end_turn"},
		{createdAt: now.Add(-5 * time.Minute), requestID: "req-1", attempt: 2, channelID: a2, supplierID: sA,
			model: "claude-x", upstreamModel: "us.anthropic.claude-x", outcome: "upstream", errorType: "server_error",
			upstreamStatus: 503, input: 7, cost: 0.25},
		{createdAt: now.Add(-2 * time.Hour), requestID: "req-2", channelID: a1, supplierID: sA,
			model: "claude-y", upstreamModel: "us.anthropic.claude-y", outcome: "rate_limited", errorType: "rate_limit", upstreamStatus: 429},
		{createdAt: now.Add(-3 * time.Hour), requestID: "req-3", channelID: missingChannel, supplierID: sA, quotaGroupID: 424242,
			model: "claude-x", upstreamModel: "us.anthropic.claude-x", outcome: "ok", cost: 0.125},
		// Supplier A, older than 24 hours.
		{createdAt: now.Add(-30 * time.Hour), requestID: "req-old", channelID: a2, supplierID: sA,
			model: "claude-x", upstreamModel: "us.anthropic.claude-x", outcome: "ok", cost: 1},
		// Supplier B.
		{createdAt: now.Add(-20 * time.Second), requestID: "req-b", channelID: b1, supplierID: sB, quotaGroupID: otherGroup.ID,
			model: "claude-x", upstreamModel: "us.anthropic.claude-x", outcome: "ok", input: 1000, cost: 2},
	}
	for _, row := range rows {
		insertPoolLog(t, row)
	}
	a1Name := loadChannel(t, a1).Name
	require.NotEmpty(t, a1Name)

	t.Run("a vendor only sees its own supplier's attempts", func(t *testing.T) {
		page, body := f.poolLogs(t, vendorLogsPath, f.vendorAToken, "")
		assert.Equal(t, int64(4), page.Total, "the last 24 hours by default")
		assert.Equal(t, []string{"req-1", "req-1", "req-2", "req-3"}, poolLogRequestIDs(page), "newest first")
		assert.NotContains(t, body, "supplier_name", "only admins see supplier names")
		assert.NotContains(t, body, "req-b")

		first := page.Items[0]
		assert.Equal(t, now.Add(-10*time.Second).Unix(), first.CreatedAt)
		assert.Equal(t, int64(a1), first.ChannelID)
		assert.Equal(t, a1Name, first.ChannelName)
		assert.Equal(t, int64(sA), first.SupplierID)
		assert.Nil(t, first.SupplierName)
		assert.Equal(t, int64(group.ID), first.QuotaGroupID)
		assert.Equal(t, "acct-logs", first.QuotaGroupName)
		assert.Equal(t, "claude", first.Pool)
		assert.Equal(t, "claude-x", first.Model)
		assert.Equal(t, "us.anthropic.claude-x", first.UpstreamModel)
		assert.True(t, first.Stream)
		assert.Equal(t, "ok", first.Outcome)
		assert.Equal(t, 200, first.UpstreamStatus)
		assert.Equal(t, 2300, first.LatencyMs)
		assert.Equal(t, 400, first.TtftMs)
		assert.Equal(t, []int64{100, 50, 10, 5}, []int64{first.InputTokens, first.OutputTokens, first.CacheReadTokens, first.CacheWriteTokens})
		assert.InDelta(t, 0.5, first.ListCostUsd, 1e-9)
		assert.Equal(t, "end_turn", first.FinishReason)
		assert.Equal(t, 1, first.Attempt)
		assert.Equal(t, 2, page.Items[1].Attempt)
		assert.Equal(t, "server_error", page.Items[1].ErrorType)
		assert.Equal(t, "", page.Items[1].QuotaGroupName, "not in a group")

		unknown := page.Items[3]
		assert.Equal(t, int64(missingChannel), unknown.ChannelID)
		assert.Equal(t, "", unknown.ChannelName, "a channel that cannot be found has an empty name")
		assert.Equal(t, "", unknown.QuotaGroupName, "a group that cannot be found has an empty name")

		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorAToken, "channel_id="+strconv.Itoa(b1))
		assert.Zero(t, page.Total, "another supplier's channel_id finds nothing")
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorAToken, "supplier_id="+strconv.Itoa(sB))
		assert.Equal(t, int64(4), page.Total, "a vendor's supplier_id parameter is ignored")
		assert.NotContains(t, poolLogRequestIDs(page), "req-b")

		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorBToken, "")
		assert.Equal(t, []string{"req-b"}, poolLogRequestIDs(page))
		assert.Equal(t, "acct-b", page.Items[0].QuotaGroupName)
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorBToken, "channel_id="+strconv.Itoa(a1))
		assert.Zero(t, page.Total)
	})

	t.Run("a vendor's names come from its own supplier only", func(t *testing.T) {
		// A row the gateway snapshotted under supplier A but naming B's key and group.
		insertPoolLog(t, poolLogRow{createdAt: now.Add(-4 * time.Hour), requestID: "req-cross", channelID: b1, supplierID: sA,
			quotaGroupID: otherGroup.ID, model: "claude-x", outcome: "ok"})
		t.Cleanup(func() {
			require.NoError(t, model.DB.Exec("DELETE FROM pool_request_logs WHERE request_id = 'req-cross'").Error)
		})
		page, _ := f.poolLogs(t, vendorLogsPath, f.vendorAToken, "request_id=req-cross")
		require.Len(t, page.Items, 1)
		assert.Equal(t, "", page.Items[0].ChannelName)
		assert.Equal(t, "", page.Items[0].QuotaGroupName)
		page, _ = f.poolLogs(t, adminLogsPath, f.adminToken, "request_id=req-cross")
		require.Len(t, page.Items, 1)
		assert.Equal(t, loadChannel(t, b1).Name, page.Items[0].ChannelName)
		assert.Equal(t, "acct-b", page.Items[0].QuotaGroupName)
	})

	t.Run("admins see every supplier and may filter by supplier_id", func(t *testing.T) {
		for _, token := range []string{f.adminToken, f.rootToken} {
			page, _ := f.poolLogs(t, adminLogsPath, token, "")
			assert.Equal(t, int64(5), page.Total)
			assert.Equal(t, []string{"req-1", "req-b", "req-1", "req-2", "req-3"}, poolLogRequestIDs(page))
			for _, item := range page.Items {
				require.NotNil(t, item.SupplierName, item.RequestID)
				if item.SupplierID == int64(sA) {
					assert.Equal(t, "A", *item.SupplierName)
				} else {
					assert.Equal(t, "B", *item.SupplierName)
				}
			}
		}
		page, _ := f.poolLogs(t, adminLogsPath, f.adminToken, "supplier_id="+strconv.Itoa(sB))
		assert.Equal(t, []string{"req-b"}, poolLogRequestIDs(page))
		page, _ = f.poolLogs(t, adminLogsPath, f.adminToken, "supplier_id="+strconv.Itoa(sA))
		assert.Equal(t, int64(4), page.Total)
		for _, bad := range []string{"0", "-1", "abc"} {
			_, response := f.call(t, http.MethodGet, adminLogsPath+"?supplier_id="+bad, f.adminToken, "")
			assert.False(t, response.Success, "supplier_id=%s", bad)
			assert.Contains(t, response.Message, "invalid_parameter")
		}
	})

	t.Run("every filter", func(t *testing.T) {
		cases := []struct {
			path, token, query string
			want               []string
		}{
			{vendorLogsPath, f.vendorAToken, "channel_id=" + strconv.Itoa(a1), []string{"req-1", "req-2"}},
			{vendorLogsPath, f.vendorAToken, "channel_id=" + strconv.Itoa(a2), []string{"req-1"}},
			{vendorLogsPath, f.vendorAToken, "model_name=claude-y", []string{"req-2"}},
			{vendorLogsPath, f.vendorAToken, "model_name=us.anthropic.claude-y", []string{"req-2"}},
			{vendorLogsPath, f.vendorAToken, "model_name=claude", []string{}},
			{vendorLogsPath, f.vendorAToken, "quota_group_id=" + strconv.Itoa(group.ID), []string{"req-1"}},
			{vendorLogsPath, f.vendorAToken, "quota_group_id=0", []string{"req-1", "req-2"}},
			{vendorLogsPath, f.vendorAToken, "type=all", []string{"req-1", "req-1", "req-2", "req-3"}},
			{vendorLogsPath, f.vendorAToken, "type=success", []string{"req-1", "req-3"}},
			{vendorLogsPath, f.vendorAToken, "type=error", []string{"req-1", "req-2"}},
			{vendorLogsPath, f.vendorAToken, "outcome=rate_limited", []string{"req-2"}},
			{vendorLogsPath, f.vendorAToken, "outcome=upstream&type=error", []string{"req-1"}},
			{vendorLogsPath, f.vendorAToken, "outcome=upstream&type=success", []string{}},
			{vendorLogsPath, f.vendorAToken, "request_id=req-1", []string{"req-1", "req-1"}},
			{vendorLogsPath, f.vendorAToken, "request_id=req", []string{}},
			{vendorLogsPath, f.vendorAToken, "channel_id=" + strconv.Itoa(a1) + "&type=success", []string{"req-1"}},
			{adminLogsPath, f.adminToken, "type=success", []string{"req-1", "req-b", "req-3"}},
			{adminLogsPath, f.adminToken, "channel_id=" + strconv.Itoa(b1), []string{"req-b"}},
			{adminLogsPath, f.adminToken, "quota_group_id=" + strconv.Itoa(otherGroup.ID), []string{"req-b"}},
			{adminLogsPath, f.adminToken, "supplier_id=" + strconv.Itoa(sB) + "&type=error", []string{}},
		}
		for _, tc := range cases {
			page, _ := f.poolLogs(t, tc.path, tc.token, tc.query)
			assert.Equal(t, tc.want, poolLogRequestIDs(page), "%s?%s", tc.path, tc.query)
			assert.Equal(t, int64(len(tc.want)), page.Total, "%s?%s", tc.path, tc.query)
		}
		for _, bad := range []string{"type=ok", "channel_id=abc", "channel_id=-3", "quota_group_id=-1", "p=x", "page_size=x", "start_timestamp=abc"} {
			_, response := f.call(t, http.MethodGet, vendorLogsPath+"?"+bad, f.vendorAToken, "")
			assert.False(t, response.Success, bad)
			assert.Contains(t, response.Message, "invalid_parameter", bad)
		}
	})

	t.Run("time range: default 24 hours, explicit bounds inclusive, at most 31 days", func(t *testing.T) {
		unix := func(d time.Duration) string { return strconv.FormatInt(now.Add(d).Unix(), 10) }
		page, _ := f.poolLogs(t, vendorLogsPath, f.vendorAToken, "start_timestamp="+unix(-31*time.Hour)+"&end_timestamp="+unix(-29*time.Hour))
		assert.Equal(t, []string{"req-old"}, poolLogRequestIDs(page))
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorAToken, "start_timestamp="+unix(-30*time.Hour)+"&end_timestamp="+unix(-30*time.Hour))
		assert.Equal(t, []string{"req-old"}, poolLogRequestIDs(page), "both bounds are inclusive")
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorAToken, "start_timestamp="+unix(-31*time.Hour))
		assert.Equal(t, int64(5), page.Total, "start only runs to now")
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorAToken, "end_timestamp="+unix(-time.Hour))
		assert.Equal(t, []string{"req-2", "req-3"}, poolLogRequestIDs(page), "end only goes back 24 hours")
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorAToken, "start_timestamp=0&end_timestamp=0")
		assert.Equal(t, int64(4), page.Total, "0 is not given")
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorAToken, "start_timestamp="+unix(-31*24*time.Hour)+"&end_timestamp="+unix(0))
		assert.Equal(t, int64(5), page.Total, "31 days is allowed")

		for _, bad := range []string{
			"start_timestamp=" + unix(-31*24*time.Hour-time.Second) + "&end_timestamp=" + unix(0),
			"start_timestamp=" + unix(-40*24*time.Hour),
			"start_timestamp=" + unix(0) + "&end_timestamp=" + unix(-time.Hour),
		} {
			for _, path := range []string{vendorLogsPath, vendorLogsPath + "/stat"} {
				_, response := f.call(t, http.MethodGet, path+"?"+bad, f.vendorAToken, "")
				assert.False(t, response.Success, "%s?%s", path, bad)
				assert.Contains(t, response.Message, "invalid_time_range", bad)
			}
		}
	})

	t.Run("stat sums the filter and counts the last 60 seconds ignoring the time range", func(t *testing.T) {
		stat := f.poolLogStat(t, vendorLogsPath, f.vendorAToken, "")
		assert.Equal(t, int64(4), stat.Requests)
		assert.InDelta(t, 0.875, stat.ListCostUsd, 1e-9)
		assert.Equal(t, int64(1), stat.RPM, "only req-1 attempt 1 is within 60 seconds")
		assert.Equal(t, int64(165), stat.TPM, "input + output + cache read + cache write")

		unix := func(d time.Duration) string { return strconv.FormatInt(now.Add(d).Unix(), 10) }
		stat = f.poolLogStat(t, vendorLogsPath, f.vendorAToken, "start_timestamp="+unix(-31*time.Hour)+"&end_timestamp="+unix(-29*time.Hour))
		assert.Equal(t, poolLogStat{ListCostUsd: 1, Requests: 1, RPM: 1, TPM: 165}, stat, "rpm and tpm ignore the time range")

		stat = f.poolLogStat(t, vendorLogsPath, f.vendorAToken, "type=error")
		assert.Equal(t, int64(2), stat.Requests)
		assert.InDelta(t, 0.25, stat.ListCostUsd, 1e-9)
		assert.Zero(t, stat.RPM, "the other filters still apply")
		assert.Zero(t, stat.TPM)

		stat = f.poolLogStat(t, vendorLogsPath, f.vendorAToken, "channel_id="+strconv.Itoa(b1))
		assert.Equal(t, poolLogStat{}, stat, "another supplier's key counts nothing")
		stat = f.poolLogStat(t, vendorLogsPath, f.vendorBToken, "")
		assert.Equal(t, poolLogStat{ListCostUsd: 2, Requests: 1, RPM: 1, TPM: 1000}, stat)

		stat = f.poolLogStat(t, adminLogsPath, f.adminToken, "")
		assert.Equal(t, int64(5), stat.Requests)
		assert.InDelta(t, 2.875, stat.ListCostUsd, 1e-9)
		assert.Equal(t, int64(2), stat.RPM)
		assert.Equal(t, int64(1165), stat.TPM)
		stat = f.poolLogStat(t, adminLogsPath, f.adminToken, "supplier_id="+strconv.Itoa(sB))
		assert.Equal(t, poolLogStat{ListCostUsd: 2, Requests: 1, RPM: 1, TPM: 1000}, stat)
	})

	t.Run("pages: default 20, at most 100", func(t *testing.T) {
		for i := 0; i < 120; i++ {
			insertPoolLog(t, poolLogRow{createdAt: now.Add(-6*time.Hour - time.Duration(i)*time.Second), requestID: "bulk-" + strconv.Itoa(i),
				channelID: b1, supplierID: sB, model: "claude-x", outcome: "ok"})
		}
		page, _ := f.poolLogs(t, vendorLogsPath, f.vendorBToken, "")
		assert.Equal(t, int64(121), page.Total)
		assert.Len(t, page.Items, 20)
		assert.Equal(t, 20, page.PageSize)
		for _, query := range []string{"page_size=1000", "page_size=101"} {
			page, _ = f.poolLogs(t, vendorLogsPath, f.vendorBToken, query)
			assert.Len(t, page.Items, 100, query)
			assert.Equal(t, 100, page.PageSize, query)
		}
		page, _ = f.poolLogs(t, adminLogsPath, f.adminToken, "page_size=500")
		assert.Len(t, page.Items, 100)
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorBToken, "page_size=0")
		assert.Equal(t, 20, page.PageSize)

		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorBToken, "p=2&page_size=100")
		assert.Equal(t, 2, page.Page)
		assert.Len(t, page.Items, 21)
		assert.Equal(t, "bulk-119", page.Items[20].RequestID, "the oldest comes last")
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorBToken, "p=2&page_size=2")
		assert.Equal(t, []string{"bulk-1", "bulk-2"}, poolLogRequestIDs(page))
		page, _ = f.poolLogs(t, vendorLogsPath, f.vendorBToken, "p=0&page_size=1")
		assert.Equal(t, 1, page.Page)
		assert.Equal(t, []string{"req-b"}, poolLogRequestIDs(page))
	})

	t.Run("equal created_at is ordered by id descending", func(t *testing.T) {
		at := now.Add(-7 * time.Hour)
		for _, id := range []string{"tie-1", "tie-2", "tie-3"} {
			insertPoolLog(t, poolLogRow{createdAt: at, requestID: id, channelID: a1, supplierID: sA, model: "claude-x", outcome: "ok"})
		}
		unix := strconv.FormatInt(at.Unix(), 10)
		page, _ := f.poolLogs(t, vendorLogsPath, f.vendorAToken, "start_timestamp="+unix+"&end_timestamp="+unix)
		assert.Equal(t, []string{"tie-3", "tie-2", "tie-1"}, poolLogRequestIDs(page))
	})

	t.Run("permissions", func(t *testing.T) {
		for _, path := range []string{vendorLogsPath, vendorLogsPath + "/stat"} {
			for _, token := range []string{f.plainToken, f.unboundToken, f.adminToken, f.rootToken} {
				recorder, _ := f.call(t, http.MethodGet, path, token, "")
				assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", path, token)
				assert.NotContains(t, recorder.Body.String(), "req-1")
			}
		}
		for _, path := range []string{adminLogsPath, adminLogsPath + "/stat"} {
			for _, token := range []string{f.plainToken, f.vendorAToken, f.vendorBToken, f.unboundToken} {
				recorder, _ := f.call(t, http.MethodGet, path, token, "")
				assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", path, token)
				assert.NotContains(t, recorder.Body.String(), "req-1")
			}
		}
		for _, path := range []string{vendorLogsPath, vendorLogsPath + "/stat", adminLogsPath, adminLogsPath + "/stat"} {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			recorder := httptest.NewRecorder()
			f.engine.ServeHTTP(recorder, request)
			assert.Equal(t, http.StatusUnauthorized, recorder.Code, "%s without credentials", path)
			assert.NotContains(t, recorder.Body.String(), "req-1")
		}
	})
}

// TestPoolRequestLogsSQLMatchesContract keeps deploy SQL 02c equal to the
// DDL of contract section 5.2, and 90_verify checking the table.
func TestPoolRequestLogsSQLMatchesContract(t *testing.T) {
	read := func(name string) string {
		raw, err := os.ReadFile("../deploy/vendor-iso/sql/" + name)
		require.NoError(t, err)
		return string(raw)
	}
	assert.Equal(t, sqlStatements(contractSQLBlock(t, "CREATE TABLE IF NOT EXISTS pool_request_logs")),
		sqlStatements(read("02c_pool_request_logs.sql")))
	verify := read("90_verify.sql")
	for _, item := range []string{"'pool_request_logs exists, owner'", "'gw on pool_request_logs INSERT/SELECT/DELETE'", "'gw on pool_request_logs_id_seq USAGE'"} {
		assert.Contains(t, verify, item)
	}
}
