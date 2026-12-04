package controller

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// adminSupplierKeyView is a supplier key as an admin sees it in
// GET /api/pool/keys: the vendor's supplierKeyView (which never carries the
// key) plus the supplier it belongs to and, for a key of an internal
// supplier, whether it has an egress proxy and that proxy's scheme, host and
// port. The proxy URL itself is never returned.
type adminSupplierKeyView struct {
	supplierKeyView
	SupplierId       int    `json:"supplier_id"`
	SupplierCode     string `json:"supplier_code"`
	SupplierName     string `json:"supplier_name"`
	SupplierInternal bool   `json:"supplier_is_internal"`
	HasEgress        bool   `json:"has_egress"`
	EgressHost       string `json:"egress_host"`
}

// poolKeySupplierSummary is one supplier's row of the keys summary.
type poolKeySupplierSummary struct {
	SupplierId       int              `json:"supplier_id"`
	SupplierCode     string           `json:"supplier_code"`
	SupplierName     string           `json:"supplier_name"`
	KeysTotal        int64            `json:"keys_total"`
	PoolStatusCounts map[string]int64 `json:"pool_status_counts"`
	UsdTotal         float64          `json:"usd_total"`
}

// poolKeysSummary aggregates every key that matches the filters (all pages).
type poolKeysSummary struct {
	KeysTotal        int64                    `json:"keys_total"`
	PoolStatusCounts map[string]int64         `json:"pool_status_counts"`
	UsdTotal         float64                  `json:"usd_total"`
	Suppliers        []poolKeySupplierSummary `json:"suppliers"`
}

func newPoolStatusCounts() map[string]int64 {
	counts := make(map[string]int64, len(model.PoolStatuses))
	for _, status := range model.PoolStatuses {
		counts[status] = 0
	}
	return counts
}

// poolKeysFilter builds the channels query of GET /api/pool/keys: supplier
// channels only (supplier_id > 0, never a platform channel), optionally one
// supplier, then status (exact channel status), pool_status, keyword (id or
// name) and include_removed (default false; pool_status=removed implies it).
// ok is false when supplier_id is given but not a positive integer.
func poolKeysFilter(c *gin.Context) (func() *gorm.DB, bool) {
	supplierID := 0
	if raw := c.Query("supplier_id"); raw != "" {
		id, err := strconv.Atoi(raw)
		if err != nil || id <= 0 {
			return nil, false
		}
		supplierID = id
	}
	status := c.Query("status")
	poolStatus := c.Query("pool_status")
	keyword := c.Query("keyword")
	includeRemoved, err := strconv.ParseBool(c.DefaultQuery("include_removed", "false"))
	if err != nil {
		includeRemoved = false
	}
	if poolStatus == model.PoolStatusRemoved {
		includeRemoved = true
	}
	return func() *gorm.DB {
		query := model.DB.Model(&model.Channel{}).Where("channels.supplier_id > 0")
		if supplierID > 0 {
			query = query.Where("channels.supplier_id = ?", supplierID)
		}
		if value, err := strconv.Atoi(status); err == nil && value > 0 {
			query = query.Where("channels.status = ?", value)
		} else if status != "" {
			query = applyChannelStatusFilter(query, parseStatusFilter(status))
		}
		if poolStatus != "" {
			query = model.FilterChannelsByPoolStatus(query, poolStatus)
		}
		if !includeRemoved {
			query = query.Where("channels.pool_removed_at = 0")
		}
		if keyword != "" {
			query = query.Where("(channels.id = ? OR channels.name LIKE ?)", common.String2Int(keyword), "%"+keyword+"%")
		}
		return query
	}, true
}

// AdminListPoolKeys lists supplier keys for admins (read only): one page of
// keys with their supplier, and a summary per supplier over every key that
// matches the filters. No response carries a key.
func AdminListPoolKeys(c *gin.Context) {
	scope, ok := poolKeysFilter(c)
	if !ok {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	pageInfo := common.GetPageQuery(c)
	var total int64
	if err := scope().Count(&total).Error; err != nil {
		supplierDatabaseError(c, "count pool keys", err)
		return
	}
	channels := make([]*model.Channel, 0)
	if err := scope().Omit("key").Order("channels.id desc").
		Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).
		Find(&channels).Error; err != nil {
		supplierDatabaseError(c, "list pool keys", err)
		return
	}
	views, err := supplierKeyViews(channels)
	if err != nil {
		supplierDatabaseError(c, "key stats", err)
		return
	}
	suppliers, err := model.ListSuppliers()
	if err != nil {
		supplierDatabaseError(c, "list suppliers", err)
		return
	}
	supplierByID := make(map[int]model.Supplier, len(suppliers))
	for _, supplier := range suppliers {
		supplierByID[supplier.Id] = supplier
	}
	items := make([]adminSupplierKeyView, len(views))
	for i, view := range views {
		supplier := supplierByID[channels[i].SupplierId]
		items[i] = adminSupplierKeyView{supplierKeyView: view, SupplierId: channels[i].SupplierId,
			SupplierCode: supplier.Code, SupplierName: supplier.Name, SupplierInternal: supplier.IsInternal,
			HasEgress: channels[i].PoolEgress != "", EgressHost: supplierEgressHost(channels[i])}
	}
	summary, err := buildPoolKeysSummary(scope, supplierByID)
	if err != nil {
		supplierDatabaseError(c, "pool keys summary", err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":     items,
		"total":     total,
		"page":      pageInfo.GetPage(),
		"page_size": pageInfo.GetPageSize(),
		"summary":   summary,
	})
}

// buildPoolKeysSummary counts the keys of scope per supplier and pool status
// (model.PoolStatusOf) and adds up their usd_total (key_stats.list_cost_usd).
func buildPoolKeysSummary(scope func() *gorm.DB, supplierByID map[int]model.Supplier) (poolKeysSummary, error) {
	summary := poolKeysSummary{PoolStatusCounts: newPoolStatusCounts(), Suppliers: make([]poolKeySupplierSummary, 0)}
	channels := make([]*model.Channel, 0)
	if err := scope().Select("channels.id, channels.supplier_id, channels.pool_removed_at, channels.pool_standby").
		Order("channels.supplier_id, channels.id").Find(&channels).Error; err != nil {
		return summary, err
	}
	ids := make([]int, len(channels))
	for i, channel := range channels {
		ids[i] = channel.Id
	}
	stats, err := model.GetKeyStats(ids)
	if err != nil {
		return summary, err
	}
	index := map[int]int{}
	for _, channel := range channels {
		var stat *model.KeyStat
		if row, ok := stats[channel.Id]; ok {
			stat = &row
		}
		status := model.PoolStatusOf(channel, stat)
		usd := 0.0
		if stat != nil && stat.ListCostUsd != nil {
			usd = *stat.ListCostUsd
		}
		position, ok := index[channel.SupplierId]
		if !ok {
			supplier := supplierByID[channel.SupplierId]
			summary.Suppliers = append(summary.Suppliers, poolKeySupplierSummary{SupplierId: channel.SupplierId,
				SupplierCode: supplier.Code, SupplierName: supplier.Name, PoolStatusCounts: newPoolStatusCounts()})
			position = len(summary.Suppliers) - 1
			index[channel.SupplierId] = position
		}
		row := &summary.Suppliers[position]
		row.KeysTotal++
		row.PoolStatusCounts[status]++
		row.UsdTotal += usd
		summary.KeysTotal++
		summary.PoolStatusCounts[status]++
		summary.UsdTotal += usd
	}
	return summary, nil
}
