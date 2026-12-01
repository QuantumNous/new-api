package controller

import (
	"errors"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// The vendor handlers serve the /api/channel routes a vendor may call (see
// vendorChannelHandlers in router/channel-router.go). Every query is confined
// to owner_id = the caller, a channel of anyone else reads as missing, and no
// response carries a key: channels are answered as vendorChannelView.

// vendorAllowedChannelTypesEnv lists, comma separated, the channel types a
// vendor may create; unset means AWS only.
const vendorAllowedChannelTypesEnv = "VENDOR_ALLOWED_CHANNEL_TYPES"

var errVendorDatabase = common.NewMessage("Database error, please contact the administrator")

// errVendorChannelNotUsable answers an admin action that would send a vendor
// key upstream from New API, such as a test, a balance or a model list query.
var errVendorChannelNotUsable = errors.New("vendor channels are only stored for the gateway and are never used by New API")

// vendorChannelView is everything a vendor sees of a channel.
type vendorChannelView struct {
	Id          int     `json:"id"`
	Type        int     `json:"type"`
	Name        string  `json:"name"`
	Status      int     `json:"status"`
	Models      string  `json:"models"`
	Tag         *string `json:"tag"`
	Group       string  `json:"group"`
	DeclaredTPM int64   `json:"declared_tpm"`
	CreatedTime int64   `json:"created_time"`
	Settings    string  `json:"settings"`
}

func newVendorChannelView(channel *model.Channel) vendorChannelView {
	return vendorChannelView{
		Id:          channel.Id,
		Type:        channel.Type,
		Name:        channel.Name,
		Status:      channel.Status,
		Models:      channel.Models,
		Tag:         channel.Tag,
		Group:       channel.Group,
		DeclaredTPM: channel.DeclaredTPM,
		CreatedTime: channel.CreatedTime,
		Settings:    vendorSettings(channel.GetOtherSettings().AwsKeyType),
	}
}

// vendorChannelInput is everything a vendor may write; any other channel
// field in the request is never decoded.
type vendorChannelInput struct {
	Id          int     `json:"id"`
	Type        int     `json:"type"`
	Key         string  `json:"key"`
	Name        string  `json:"name"`
	Models      string  `json:"models"`
	Tag         *string `json:"tag"`
	DeclaredTPM int64   `json:"declared_tpm"`
	Settings    string  `json:"settings"`
}

type vendorAddChannelRequest struct {
	Mode    string              `json:"mode"`
	Channel *vendorChannelInput `json:"channel"`
}

func vendorChannels(c *gin.Context) *gorm.DB {
	return model.DB.Model(&model.Channel{}).Where("owner_id = ?", c.GetInt("id"))
}

func vendorAllowedChannelTypes() []int {
	raw, ok := os.LookupEnv(vendorAllowedChannelTypesEnv)
	if !ok {
		raw = strconv.Itoa(constant.ChannelTypeAws)
	}
	types := make([]int, 0)
	for part := range strings.SplitSeq(raw, ",") {
		if channelType, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && channelType > 0 {
			types = append(types, channelType)
		}
	}
	return types
}

// vendorDeniedChannelTypes are never vendor types whatever the allow list
// says: New API refreshes or logs in with their stored credentials in the
// background, which would send a vendor key upstream.
var vendorDeniedChannelTypes = []int{constant.ChannelTypeTaskPlugin, constant.ChannelTypeCodex}

func checkVendorChannelType(channelType int) error {
	if slices.Contains(vendorDeniedChannelTypes, channelType) || !slices.Contains(vendorAllowedChannelTypes(), channelType) {
		return errors.New("channel type is not allowed for vendor channels")
	}
	return nil
}

func checkVendorModels(models string) error {
	for _, name := range strings.Split(models, ",") {
		if len(name) > 255 {
			return common.NewMessage("Model name is too long: {{model}}", map[string]any{"model": name})
		}
	}
	return nil
}

// sanitizeVendorSettings keeps only aws_key_type of the submitted settings.
func sanitizeVendorSettings(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	var settings dto.ChannelOtherSettings
	if err := common.UnmarshalJsonStr(raw, &settings); err != nil {
		return "", errors.New("invalid channel settings format")
	}
	switch settings.AwsKeyType {
	case "", dto.AwsKeyTypeAKSK, dto.AwsKeyTypeApiKey:
	default:
		return "", errors.New("invalid aws_key_type")
	}
	return vendorSettings(settings.AwsKeyType), nil
}

func vendorSettings(awsKeyType dto.AwsKeyType) string {
	if awsKeyType == "" {
		return ""
	}
	encoded, err := common.Marshal(dto.ChannelOtherSettings{AwsKeyType: awsKeyType})
	if err != nil {
		return ""
	}
	return string(encoded)
}

func vendorDatabaseError(c *gin.Context, action string, err error) {
	common.SysError(common.LogText("vendor channel %s failed: user_id=%d, error=%v", action, c.GetInt("id"), err))
	common.ApiError(c, errVendorDatabase)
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

func applyVendorChannelFilters(c *gin.Context, query *gorm.DB) *gorm.DB {
	query = applyChannelStatusFilter(query, parseStatusFilter(c.Query("status")))
	if channelType, err := strconv.Atoi(c.Query("type")); err == nil && channelType >= 0 {
		query = query.Where("type = ?", channelType)
	}
	if tag := c.Query("tag"); tag != "" {
		query = query.Where("tag = ?", tag)
	}
	return query
}

func vendorChannelPage(c *gin.Context, filter func(*gorm.DB) *gorm.DB) {
	pageInfo := common.GetPageQuery(c)
	var total int64
	if err := filter(vendorChannels(c)).Count(&total).Error; err != nil {
		vendorDatabaseError(c, "count", err)
		return
	}
	channels := make([]*model.Channel, 0)
	if err := filter(vendorChannels(c)).Omit("key").Order("id desc").
		Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).
		Find(&channels).Error; err != nil {
		vendorDatabaseError(c, "list", err)
		return
	}
	var typeRows []struct {
		Type  int64
		Count int64
	}
	if err := filter(vendorChannels(c)).Select("type, count(*) as count").Group("type").Find(&typeRows).Error; err != nil {
		vendorDatabaseError(c, "count types", err)
		return
	}
	typeCounts := make(map[int64]int64, len(typeRows))
	for _, row := range typeRows {
		typeCounts[row.Type] = row.Count
	}
	items := make([]vendorChannelView, 0, len(channels))
	for _, channel := range channels {
		items = append(items, newVendorChannelView(channel))
	}
	common.ApiSuccess(c, gin.H{
		"items":       items,
		"total":       total,
		"page":        pageInfo.GetPage(),
		"page_size":   pageInfo.GetPageSize(),
		"type_counts": typeCounts,
	})
}

func VendorListChannels(c *gin.Context) {
	vendorChannelPage(c, func(query *gorm.DB) *gorm.DB {
		return applyVendorChannelFilters(c, query)
	})
}

// VendorSearchChannels matches the keyword against the id and the name only,
// never the key or the base URL.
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
		vendorDatabaseError(c, "get", err)
		return
	}
	common.ApiSuccess(c, newVendorChannelView(&channel))
}

// VendorAddChannel creates one channel per key ("single" or "batch" mode).
// The channel is built from vendorChannelInput alone, so base URL, proxy,
// overrides and mappings stay empty, and its group is VendorChannelGroup.
func VendorAddChannel(c *gin.Context) {
	request := vendorAddChannelRequest{}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.Channel == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	input := request.Channel
	if err := checkVendorChannelType(input.Type); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := checkVendorModels(input.Models); err != nil {
		common.ApiError(c, err)
		return
	}
	if input.DeclaredTPM < 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	settings, err := sanitizeVendorSettings(input.Settings)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	var keys []string
	switch request.Mode {
	case "single":
		keys = []string{input.Key}
	case "batch":
		keys = strings.Split(input.Key, "\n")
	case "multi_to_single":
		common.ApiError(c, errors.New("multi-key channels are not allowed for vendors"))
		return
	default:
		common.ApiErrorT(c, "Unsupported add mode")
		return
	}

	ownerID := c.GetInt("id")
	now := common.GetTimestamp()
	channels := make([]model.Channel, 0, len(keys))
	inputIndices := make([]int, 0, len(keys))
	for i, key := range keys {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if request.Mode == "single" && strings.Contains(key, "\n") {
			common.ApiError(c, errors.New("a vendor channel holds exactly one key"))
			return
		}
		channels = append(channels, model.Channel{
			Type:          input.Type,
			Key:           key,
			Name:          input.Name,
			Models:        input.Models,
			Tag:           input.Tag,
			Group:         model.VendorChannelGroup,
			Status:        common.ChannelStatusEnabled,
			CreatedTime:   now,
			OtherSettings: settings,
			OwnerId:       ownerID,
			DeclaredTPM:   input.DeclaredTPM,
		})
		inputIndices = append(inputIndices, i)
	}
	if len(channels) == 0 {
		common.ApiError(c, errors.New("channel key cannot be empty"))
		return
	}
	if err := model.BatchInsertChannels(channels); err != nil {
		vendorDatabaseError(c, "create", err)
		return
	}
	ids := make([]int, len(channels))
	results := make([]gin.H, 0, len(channels))
	for i, channel := range channels {
		ids[i] = channel.Id
		results = append(results, gin.H{"input_index": inputIndices[i], "channel_id": channel.Id})
	}
	data := gin.H{"ids": ids, "results": results}
	if len(ids) == 1 {
		data["id"] = ids[0]
	}
	common.ApiSuccess(c, data)
}

// VendorUpdateChannel edits the fields vendorChannelInput names that the
// request sends, and on every edit resets base URL, setting (with its
// proxy), overrides, mappings and group to the vendor defaults.
func VendorUpdateChannel(c *gin.Context) {
	rawBody, err := c.GetRawData()
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var input vendorChannelInput
	var requestData map[string]any
	if common.Unmarshal(rawBody, &input) != nil || common.Unmarshal(rawBody, &requestData) != nil || input.Id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if _, ok := requestData["status"]; ok {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var origin model.Channel
	if err := vendorChannels(c).Omit("key").First(&origin, "id = ?", input.Id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiError(c, err)
			return
		}
		vendorDatabaseError(c, "get", err)
		return
	}

	updates := map[string]any{
		"group":               model.VendorChannelGroup,
		"base_url":            "",
		"setting":             "",
		"header_override":     "",
		"param_override":      "",
		"model_mapping":       "",
		"status_code_mapping": "",
	}
	if _, ok := requestData["name"]; ok {
		updates["name"] = input.Name
	}
	if _, ok := requestData["type"]; ok {
		if err := checkVendorChannelType(input.Type); err != nil {
			common.ApiError(c, err)
			return
		}
		updates["type"] = input.Type
	}
	if _, ok := requestData["key"]; ok {
		key := strings.TrimSpace(input.Key)
		if strings.Contains(key, "\n") {
			common.ApiError(c, errors.New("a vendor channel holds exactly one key"))
			return
		}
		if key != "" {
			updates["key"] = key
		}
	}
	if _, ok := requestData["models"]; ok {
		if err := checkVendorModels(input.Models); err != nil {
			common.ApiError(c, err)
			return
		}
		updates["models"] = input.Models
	}
	if _, ok := requestData["tag"]; ok {
		updates["tag"] = input.Tag
	}
	if _, ok := requestData["declared_tpm"]; ok {
		if input.DeclaredTPM < 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		updates["declared_tpm"] = input.DeclaredTPM
	}
	if _, ok := requestData["settings"]; ok {
		settings, err := sanitizeVendorSettings(input.Settings)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		updates["settings"] = settings
	}

	if err := vendorChannels(c).Where("id = ?", origin.Id).Updates(updates).Error; err != nil {
		vendorDatabaseError(c, "update", err)
		return
	}
	var updated model.Channel
	if err := vendorChannels(c).Omit("key").First(&updated, "id = ?", origin.Id).Error; err != nil {
		vendorDatabaseError(c, "reload", err)
		return
	}
	if err := updated.UpdateAbilities(nil); err != nil {
		vendorDatabaseError(c, "update abilities", err)
		return
	}
	model.BumpSyncTopic(model.SyncTopicChannels)
	model.InitChannelCache()
	if proxy := origin.GetSetting().Proxy; proxy != "" {
		service.InvalidateProxyClient(proxy)
	}
	common.ApiSuccess(c, newVendorChannelView(&updated))
}

func VendorDeleteChannel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	deleteVendorChannels(c, []int{id}, false)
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
	deleteVendorChannels(c, ids, true)
}

func deleteVendorChannels(c *gin.Context, ids []int, batch bool) {
	owned, err := vendorOwnsAll(c, ids)
	if err != nil {
		vendorDatabaseError(c, "check ownership", err)
		return
	}
	if !owned {
		common.ApiError(c, gorm.ErrRecordNotFound)
		return
	}
	var existing []*model.Channel
	if err := vendorChannels(c).Where("id IN ?", ids).Find(&existing).Error; err != nil {
		vendorDatabaseError(c, "load", err)
		return
	}
	deleted, err := model.DeleteVendorChannels(c.GetInt("id"), ids)
	if err != nil {
		vendorDatabaseError(c, "delete", err)
		return
	}
	service.RevokeDeletedChannelCredentials(existing)
	model.InitChannelCache()
	for _, channel := range existing {
		if proxy := channel.GetSetting().Proxy; proxy != "" {
			service.InvalidateProxyClient(proxy)
		}
	}
	closeActiveChannelWebSockets(ids)
	if batch {
		common.ApiSuccess(c, deleted)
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
		vendorDatabaseError(c, "check ownership", err)
		return
	}
	if !owned {
		common.ApiError(c, gorm.ErrRecordNotFound)
		return
	}
	common.ApiSuccess(c, setVendorChannelStatus(ids, request.Status, "manual batch operation"))
}

// setVendorChannelStatus sets the status of channels already confirmed to be
// the caller's and returns how many changed.
func setVendorChannelStatus(ids []int, status int, reason string) int {
	changed := 0
	var disabled []int
	for _, id := range ids {
		if model.UpdateChannelStatus(id, "", status, reason) {
			changed++
			if status != common.ChannelStatusEnabled {
				disabled = append(disabled, id)
			}
		}
	}
	if changed > 0 {
		model.InitChannelCache()
	}
	if len(disabled) > 0 {
		closeActiveChannelWebSockets(disabled)
	}
	return changed
}

func setVendorTagStatus(c *gin.Context, status int) {
	request := ChannelTag{}
	if err := c.ShouldBindJSON(&request); err != nil || request.Tag == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var ids []int
	if err := vendorChannels(c).Where("tag = ?", request.Tag).Pluck("id", &ids).Error; err != nil {
		vendorDatabaseError(c, "list tag", err)
		return
	}
	setVendorChannelStatus(ids, status, "manual tag operation")
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}

func VendorDisableTagChannels(c *gin.Context) {
	setVendorTagStatus(c, common.ChannelStatusManuallyDisabled)
}

func VendorEnableTagChannels(c *gin.Context) {
	setVendorTagStatus(c, common.ChannelStatusEnabled)
}

// VendorEditTagChannels renames the tag or replaces the models of the
// caller's channels with the tag; the routing fields of ChannelTag are ignored.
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
	updates := map[string]any{}
	if request.NewTag != nil && *request.NewTag != request.Tag {
		updates["tag"] = request.NewTag
	}
	if request.Models != nil && *request.Models != "" {
		if err := checkVendorModels(*request.Models); err != nil {
			common.ApiError(c, err)
			return
		}
		updates["models"] = *request.Models
	}
	if len(updates) > 0 {
		if err := vendorChannels(c).Where("tag = ?", request.Tag).Updates(updates).Error; err != nil {
			vendorDatabaseError(c, "edit tag", err)
			return
		}
		model.BumpSyncTopic(model.SyncTopicChannels)
		model.InitChannelCache()
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}

// GetVendorKeyStats lists the caller's channels with the gateway's key stats.
func GetVendorKeyStats(c *gin.Context) {
	stats, err := model.GetVendorKeyStats(c.GetInt("id"))
	if err != nil {
		vendorDatabaseError(c, "key stats", err)
		return
	}
	common.ApiSuccess(c, stats)
}

// GetVendorSummary aggregates the caller's key stats.
func GetVendorSummary(c *gin.Context) {
	summary, err := model.GetVendorSummary(c.GetInt("id"))
	if err != nil {
		vendorDatabaseError(c, "summary", err)
		return
	}
	common.ApiSuccess(c, summary)
}
