package router

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// GET /api/pool/keys: the admin read-only view of every supplier's keys.

type adminPoolKeyView struct {
	ID           int     `json:"id"`
	Name         string  `json:"name"`
	PoolStatus   string  `json:"pool_status"`
	UsdTotal     float64 `json:"usd_total"`
	SupplierID   int     `json:"supplier_id"`
	SupplierCode string  `json:"supplier_code"`
	SupplierName string  `json:"supplier_name"`
}

type adminPoolKeysSupplierSummary struct {
	SupplierID       int              `json:"supplier_id"`
	SupplierCode     string           `json:"supplier_code"`
	SupplierName     string           `json:"supplier_name"`
	KeysTotal        int64            `json:"keys_total"`
	PoolStatusCounts map[string]int64 `json:"pool_status_counts"`
	UsdTotal         float64          `json:"usd_total"`
}

type adminPoolKeysPage struct {
	Items    []adminPoolKeyView `json:"items"`
	Total    int                `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"page_size"`
	Summary  struct {
		KeysTotal        int64                          `json:"keys_total"`
		PoolStatusCounts map[string]int64               `json:"pool_status_counts"`
		UsdTotal         float64                        `json:"usd_total"`
		Suppliers        []adminPoolKeysSupplierSummary `json:"suppliers"`
	} `json:"summary"`
}

func (f *vendorFixture) adminPoolKeys(t *testing.T, token, query string) (adminPoolKeysPage, map[int]adminPoolKeyView) {
	t.Helper()
	recorder, response := f.call(t, http.MethodGet, "/api/pool/keys?p=1&page_size=100"+query, token, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.True(t, response.Success, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	var page adminPoolKeysPage
	require.NoError(t, common.Unmarshal(response.Data, &page))
	byID := map[int]adminPoolKeyView{}
	for _, item := range page.Items {
		byID[item.ID] = item
	}
	return page, byID
}

func TestAdminPoolKeys(t *testing.T) {
	f := setupVendorChannelTest(t)
	aIDs := f.addVendorChannels(t, f.vendorAToken, "batch", "test-key-a1|us-east-1\n\ntest-key-a2|us-east-1", "")
	require.Len(t, aIDs, 2)
	bIDs := f.addVendorChannels(t, f.vendorBToken, "single", "test-key-b1|us-east-1", "")
	require.Len(t, bIDs, 1)
	a1, a2, b1 := aIDs[0], aIDs[1], bIDs[0]
	aRemoved := f.addVendorChannels(t, f.vendorAToken, "single", "test-key-a3|us-east-1", "")[0]
	_, response := f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(aRemoved), f.vendorAToken, "")
	require.True(t, response.Success, response.Message)

	createKeyStatsTable(t)
	now := time.Now().UTC().Truncate(time.Second)
	insert := `INSERT INTO key_stats (channel_id, state, list_cost_usd, active_at, at_ms) VALUES (?, ?, ?, ?, ?)`
	require.NoError(t, model.DB.Exec(insert, a1, "active", 1.25, now, now.UnixMilli()).Error)
	require.NoError(t, model.DB.Exec(insert, a2, "cooling", 0.5, now, now.UnixMilli()).Error)
	require.NoError(t, model.DB.Exec(insert, b1, "active", 2, now, now.UnixMilli()).Error)

	t.Run("admins see every supplier's keys with the supplier, never a platform channel or removed key", func(t *testing.T) {
		for _, token := range []string{f.adminToken, f.rootToken} {
			page, views := f.adminPoolKeys(t, token, "")
			assert.Equal(t, 3, page.Total)
			assert.Len(t, views, 3)
			assert.NotContains(t, views, f.platformID, "a platform channel is never a pool key")
			assert.NotContains(t, views, aRemoved, "removed keys are hidden by default")
			for _, id := range []int{a1, a2} {
				assert.Equal(t, f.supplierA.Id, views[id].SupplierID)
				assert.Equal(t, "supplier-a", views[id].SupplierCode)
				assert.Equal(t, "A", views[id].SupplierName)
			}
			assert.Equal(t, f.supplierB.Id, views[b1].SupplierID)
			assert.Equal(t, "supplier-b", views[b1].SupplierCode)
			assert.Equal(t, "active", views[a1].PoolStatus)
			assert.Equal(t, "cooling", views[a2].PoolStatus)
			assert.InDelta(t, 1.25, views[a1].UsdTotal, 1e-9)

			assert.Equal(t, int64(3), page.Summary.KeysTotal)
			assert.InDelta(t, 3.75, page.Summary.UsdTotal, 1e-9)
			assert.Equal(t, int64(2), page.Summary.PoolStatusCounts["active"])
			assert.Equal(t, int64(1), page.Summary.PoolStatusCounts["cooling"])
			assert.Equal(t, int64(0), page.Summary.PoolStatusCounts["removed"])
			require.Len(t, page.Summary.Suppliers, 2)
			bySupplier := map[string]adminPoolKeysSupplierSummary{}
			for _, row := range page.Summary.Suppliers {
				bySupplier[row.SupplierCode] = row
			}
			assert.Equal(t, int64(2), bySupplier["supplier-a"].KeysTotal)
			assert.InDelta(t, 1.75, bySupplier["supplier-a"].UsdTotal, 1e-9)
			assert.Equal(t, int64(1), bySupplier["supplier-a"].PoolStatusCounts["cooling"])
			assert.Equal(t, int64(1), bySupplier["supplier-b"].KeysTotal)
			assert.InDelta(t, 2, bySupplier["supplier-b"].UsdTotal, 1e-9)
		}
	})

	t.Run("supplier_id confines the list to one supplier", func(t *testing.T) {
		page, views := f.adminPoolKeys(t, f.adminToken, "&supplier_id="+strconv.Itoa(f.supplierB.Id))
		assert.Equal(t, 1, page.Total)
		assert.Contains(t, views, b1)
		require.Len(t, page.Summary.Suppliers, 1)
		assert.Equal(t, "supplier-b", page.Summary.Suppliers[0].SupplierCode)

		page, views = f.adminPoolKeys(t, f.adminToken, "&supplier_id="+strconv.Itoa(f.supplierA.Id))
		assert.Equal(t, 2, page.Total)
		assert.Contains(t, views, a1)
		assert.Contains(t, views, a2)

		for _, bad := range []string{"0", "-1", "abc"} {
			_, response := f.call(t, http.MethodGet, "/api/pool/keys?supplier_id="+bad, f.adminToken, "")
			assert.False(t, response.Success, "supplier_id=%s never lists platform channels", bad)
		}
	})

	t.Run("include_removed and the other filters", func(t *testing.T) {
		var response vendorResponse
		page, views := f.adminPoolKeys(t, f.adminToken, "&include_removed=true")
		assert.Equal(t, 4, page.Total)
		assert.Contains(t, views, aRemoved)
		assert.Equal(t, "removed", views[aRemoved].PoolStatus)
		assert.NotContains(t, views, f.platformID)
		assert.Equal(t, int64(1), page.Summary.PoolStatusCounts["removed"])

		page, views = f.adminPoolKeys(t, f.adminToken, "&pool_status=removed")
		assert.Equal(t, 1, page.Total, "pool_status=removed implies include_removed")
		assert.Contains(t, views, aRemoved)

		page, views = f.adminPoolKeys(t, f.adminToken, "&pool_status=cooling")
		assert.Equal(t, 1, page.Total)
		assert.Contains(t, views, a2)

		_, response = f.call(t, http.MethodPost, "/api/channel/"+strconv.Itoa(b1)+"/status", f.vendorBToken,
			`{"status":`+strconv.Itoa(common.ChannelStatusManuallyDisabled)+`}`)
		require.True(t, response.Success, response.Message)
		page, views = f.adminPoolKeys(t, f.adminToken, "&status=2")
		assert.Equal(t, 1, page.Total)
		assert.Contains(t, views, b1)
		page, _ = f.adminPoolKeys(t, f.adminToken, "&status=1")
		assert.Equal(t, 2, page.Total)

		page, _ = f.adminPoolKeys(t, f.adminToken, "&keyword=platform")
		assert.Equal(t, 0, page.Total, "keyword search never reaches platform channels")
		page, _ = f.adminPoolKeys(t, f.adminToken, "&keyword=vend")
		assert.Equal(t, 3, page.Total, "keyword matches the name")

		recorder, response := f.call(t, http.MethodGet, "/api/pool/keys?p=2&page_size=1", f.adminToken, "")
		require.True(t, response.Success, recorder.Body.String())
		page = adminPoolKeysPage{}
		require.NoError(t, common.Unmarshal(response.Data, &page))
		assert.Equal(t, 3, page.Total)
		require.Len(t, page.Items, 1)
		assert.Equal(t, a2, page.Items[0].ID, "newest first, second page")
		assert.Equal(t, int64(3), page.Summary.KeysTotal, "the summary covers every page")
	})

	t.Run("common users and vendors are refused", func(t *testing.T) {
		for _, token := range []string{f.plainToken, f.vendorAToken, f.vendorBToken, f.unboundToken} {
			recorder, _ := f.call(t, http.MethodGet, "/api/pool/keys", token, "")
			assert.Equal(t, http.StatusForbidden, recorder.Code)
			assertNoVendorKey(t, recorder.Body.String())
		}
		recorder, _ := f.call(t, http.MethodGet, "/api/pool/keys", "not-a-token", "")
		assert.Contains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, recorder.Code)
	})
}
