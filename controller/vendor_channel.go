package controller

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// The vendor handlers serve the /api/channel routes a vendor may call (see
// vendorChannelHandlers in router/channel-router.go) and /api/supplier. Every
// query is confined to supplier_id = the caller's supplier, a channel of
// anyone else reads as missing, and no response carries a key: keys are
// answered as supplierKeyView.

func vendorSupplierID(c *gin.Context) int {
	return c.GetInt(middleware.VendorSupplierContextKey)
}

func vendorChannels(c *gin.Context) *gorm.DB {
	return model.DB.Model(&model.Channel{}).Where("channels.supplier_id = ?", vendorSupplierID(c))
}

// uniqueVendorIDs returns the positive ids once each, or nil when there are none.
func uniqueVendorIDs(ids []int) []int {
	unique := make([]int, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return nil
	}
	return unique
}

// vendorOwnsAll reports whether every id is a channel of the caller. A batch
// naming any other channel is refused as a whole.
func vendorOwnsAll(c *gin.Context, ids []int) (bool, error) {
	var count int64
	if err := vendorChannels(c).Where("id IN ?", ids).Count(&count).Error; err != nil {
		return false, err
	}
	return count == int64(len(ids)), nil
}

// applyVendorChannelFilters applies the list filters: status (channel
// status), type, tag, pool_status (one of model.PoolStatuses) and
// include_removed (default true; false hides retired keys).
func applyVendorChannelFilters(c *gin.Context, query *gorm.DB) *gorm.DB {
	query = applyChannelStatusFilter(query, parseStatusFilter(c.Query("status")))
	if channelType, err := strconv.Atoi(c.Query("type")); err == nil && channelType >= 0 {
		query = query.Where("type = ?", channelType)
	}
	if tag := c.Query("tag"); tag != "" {
		query = query.Where("tag = ?", tag)
	}
	if poolStatus := c.Query("pool_status"); poolStatus != "" {
		query = model.FilterChannelsByPoolStatus(query, poolStatus)
	}
	if includeRemoved, err := strconv.ParseBool(c.DefaultQuery("include_removed", "true")); err == nil && !includeRemoved {
		query = query.Where("channels.pool_removed_at = 0")
	}
	return query
}

func vendorChannelPage(c *gin.Context, filter func(*gorm.DB) *gorm.DB) {
	pageInfo := common.GetPageQuery(c)
	var total int64
	if err := filter(vendorChannels(c)).Count(&total).Error; err != nil {
		supplierDatabaseError(c, "count", err)
		return
	}
	channels := make([]*model.Channel, 0)
	if err := filter(vendorChannels(c)).Omit("key").Order("id desc").
		Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).
		Find(&channels).Error; err != nil {
		supplierDatabaseError(c, "list", err)
		return
	}
	var typeRows []struct {
		Type  int64
		Count int64
	}
	if err := filter(vendorChannels(c)).Select("type, count(*) as count").Group("type").Find(&typeRows).Error; err != nil {
		supplierDatabaseError(c, "count types", err)
		return
	}
	typeCounts := make(map[int64]int64, len(typeRows))
	for _, row := range typeRows {
		typeCounts[row.Type] = row.Count
	}
	items, err := supplierKeyViews(channels)
	if err != nil {
		supplierDatabaseError(c, "key stats", err)
		return
	}
	// pool_status_counts covers the filtered keys, like type_counts.
	statusCounts, err := model.CountSupplierChannelsByPoolStatus(func() *gorm.DB { return filter(vendorChannels(c)) })
	if err != nil {
		supplierDatabaseError(c, "count pool statuses", err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":              items,
		"total":              total,
		"page":               pageInfo.GetPage(),
		"page_size":          pageInfo.GetPageSize(),
		"type_counts":        typeCounts,
		"pool_status_counts": statusCounts,
	})
}

func VendorListChannels(c *gin.Context) {
	vendorChannelPage(c, func(query *gorm.DB) *gorm.DB {
		return applyVendorChannelFilters(c, query)
	})
}

// VendorSearchChannels matches the keyword against the id and the name only,
// never the key.
func VendorSearchChannels(c *gin.Context) {
	keyword := c.Query("keyword")
	modelKeyword := c.Query("model")
	vendorChannelPage(c, func(query *gorm.DB) *gorm.DB {
		query = applyVendorChannelFilters(c, query)
		if keyword != "" {
			query = query.Where("(id = ? OR name LIKE ?)", common.String2Int(keyword), "%"+keyword+"%")
		}
		if modelKeyword != "" {
			query = query.Where("models LIKE ?", "%"+modelKeyword+"%")
		}
		return query
	})
}

func VendorGetChannel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var channel model.Channel
	if err := vendorChannels(c).Omit("key").First(&channel, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiError(c, err)
			return
		}
		supplierDatabaseError(c, "get", err)
		return
	}
	views, err := supplierKeyViews([]*model.Channel{&channel})
	if err != nil {
		supplierDatabaseError(c, "key stats", err)
		return
	}
	common.ApiSuccess(c, views[0])
}

// VendorAddChannel creates one channel per key for the caller's supplier (see
// createSupplierChannels); every model must be in pool_model_map.
func VendorAddChannel(c *gin.Context) {
	request := supplierAddChannelRequest{}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.Channel == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	createSupplierChannels(c, vendorSupplierID(c), false, request, true)
}

func VendorUpdateChannel(c *gin.Context) {
	rawBody, err := c.GetRawData()
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	updated, ok := updateSupplierChannel(c, vendorChannels(c), rawBody, true)
	if !ok {
		return
	}
	views, err := supplierKeyViews([]*model.Channel{updated})
	if err != nil {
		supplierDatabaseError(c, "key stats", err)
		return
	}
	common.ApiSuccess(c, views[0])
}

func VendorDeleteChannel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	removeVendorChannels(c, []int{id}, false)
}

func VendorDeleteChannelBatch(c *gin.Context) {
	request := ChannelBatch{}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	ids := uniqueVendorIDs(request.Ids)
	if ids == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	removeVendorChannels(c, ids, true)
}

// removeVendorChannels takes the caller's keys off the pool (see
// model.RemoveSupplierChannels); they stay listed as removed.
func removeVendorChannels(c *gin.Context, ids []int, batch bool) {
	owned, err := vendorOwnsAll(c, ids)
	if err != nil {
		supplierDatabaseError(c, "check ownership", err)
		return
	}
	if !owned {
		common.ApiError(c, gorm.ErrRecordNotFound)
		return
	}
	removed, err := model.RemoveSupplierChannels(vendorSupplierID(c), ids)
	if err != nil {
		supplierDatabaseError(c, "remove", err)
		return
	}
	if batch {
		common.ApiSuccess(c, removed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}

func VendorBatchUpdateChannelStatus(c *gin.Context) {
	request := ChannelStatusBatchRequest{}
	if err := c.ShouldBindJSON(&request); err != nil || !isManageableChannelStatus(request.Status) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	ids := uniqueVendorIDs(request.Ids)
	if ids == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	owned, err := vendorOwnsAll(c, ids)
	if err != nil {
		supplierDatabaseError(c, "check ownership", err)
		return
	}
	if !owned {
		common.ApiError(c, gorm.ErrRecordNotFound)
		return
	}
	changed, err := model.SetSupplierChannelsStatus(vendorSupplierID(c), ids, request.Status)
	if err != nil {
		supplierDatabaseError(c, "update status", err)
		return
	}
	common.ApiSuccess(c, changed)
}

// VendorUpdateChannelStatus enables or disables one of the caller's keys: the
// single-channel form of VendorBatchUpdateChannelStatus (a removed key is not
// re-enabled), answered in the shape of UpdateChannelStatus, whose data says
// whether the status changed. A channel of anyone else reads as missing.
func VendorUpdateChannelStatus(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	request := ChannelStatusRequest{}
	if err := c.ShouldBindJSON(&request); err != nil || !isManageableChannelStatus(request.Status) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	ids := []int{id}
	owned, err := vendorOwnsAll(c, ids)
	if err != nil {
		supplierDatabaseError(c, "check ownership", err)
		return
	}
	if !owned {
		common.ApiError(c, gorm.ErrRecordNotFound)
		return
	}
	changed, err := model.SetSupplierChannelsStatus(vendorSupplierID(c), ids, request.Status)
	if err != nil {
		supplierDatabaseError(c, "update status", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": changed > 0})
}

func setVendorTagStatus(c *gin.Context, status int) {
	request := ChannelTag{}
	if err := c.ShouldBindJSON(&request); err != nil || request.Tag == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var ids []int
	if err := vendorChannels(c).Where("tag = ?", request.Tag).Pluck("id", &ids).Error; err != nil {
		supplierDatabaseError(c, "list tag", err)
		return
	}
	if _, err := model.SetSupplierChannelsStatus(vendorSupplierID(c), ids, status); err != nil {
		supplierDatabaseError(c, "update status", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}

func VendorDisableTagChannels(c *gin.Context) {
	setVendorTagStatus(c, common.ChannelStatusManuallyDisabled)
}

func VendorEnableTagChannels(c *gin.Context) {
	setVendorTagStatus(c, common.ChannelStatusEnabled)
}

// VendorEditTagChannels renames the tag or replaces the models of the
// caller's keys with the tag that are still in the pool; the routing fields
// of ChannelTag are ignored. The models must be mapped for every cloud type
// among those keys.
func VendorEditTagChannels(c *gin.Context) {
	request := ChannelTag{}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if request.Tag == "" {
		common.ApiErrorT(c, "Tag cannot be empty")
		return
	}
	tagged := func() *gorm.DB {
		return vendorChannels(c).Where("tag = ? AND pool_removed_at = 0", request.Tag)
	}
	updates := map[string]any{}
	if request.NewTag != nil && *request.NewTag != request.Tag {
		updates["tag"] = request.NewTag
	}
	if request.Models != nil && *request.Models != "" {
		var types []int
		if err := tagged().Distinct("type").Pluck("type", &types).Error; err != nil {
			supplierDatabaseError(c, "list tag", err)
			return
		}
		models := *request.Models
		for _, channelType := range types {
			resolved, err := resolveSupplierModels(*request.Models, channelType, true)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			models = resolved
		}
		updates["models"] = models
	}
	if len(updates) > 0 {
		if err := tagged().Updates(updates).Error; err != nil {
			supplierDatabaseError(c, "edit tag", err)
			return
		}
		model.BumpSyncTopic(model.SyncTopicChannels)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}

// VendorListPoolModels lists, by cloud type, the models a vendor key may
// declare: the ones resolveSupplierModels accepts. Only the names are sent,
// never the upstream model of a mapping.
func VendorListPoolModels(c *gin.Context) {
	models, err := model.EnabledPoolModelsByCloud()
	if err != nil {
		supplierDatabaseError(c, "list models", err)
		return
	}
	common.ApiSuccess(c, models)
}

// GetSupplierSummary aggregates every key of the caller's supplier.
func GetSupplierSummary(c *gin.Context) {
	supplier, err := model.GetSupplierByID(vendorSupplierID(c))
	if err != nil {
		supplierDatabaseError(c, "load supplier", err)
		return
	}
	channels := make([]*model.Channel, 0)
	if err := vendorChannels(c).Omit("key").Find(&channels).Error; err != nil {
		supplierDatabaseError(c, "list", err)
		return
	}
	views, err := supplierKeyViews(channels)
	if err != nil {
		supplierDatabaseError(c, "key stats", err)
		return
	}
	groups, err := summaryGroups(views, supplier.Id)
	if err != nil {
		supplierDatabaseError(c, "quota groups", err)
		return
	}
	common.ApiSuccess(c, buildSupplierSummary(views, groups, supplier.TargetTPM, common.GetTimestamp()))
}
