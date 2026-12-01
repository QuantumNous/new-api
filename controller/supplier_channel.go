package controller

import (
	"errors"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Supplier channels hold the keys of the supplier pool. New API only stores
// them for the gateway, which reads channels from the database
// (docs/vendor-pool-pg-contract.md): no supplier channel is ever relayed,
// tested or queried upstream by New API. Vendors and admins create and edit
// them through the same code here, so every one is built from
// supplierChannelInput alone, carries an encrypted key, and keeps base URL,
// proxy, overrides and mappings empty.

var errVendorDatabase = common.NewMessage("Database error, please contact the administrator")

// errVendorChannelNotUsable answers an admin action that would send a vendor
// key upstream from New API, such as a test, a balance or a model list query.
var errVendorChannelNotUsable = errors.New("vendor channels are only stored for the gateway and are never used by New API")

var errSupplierChannelRemoved = errors.New("the key has been removed from the pool; upload it again as a new key")

// errSupplierCredentialImmutable refuses any edit of a listed key's
// credential: the key itself, the channel type, or a setting that decides
// which credential it is (supplierCredentialKind). Agreed with the gateway on
// 12-01: a credential is never replaced in place, so the gateway never has to
// notice a new one behind a known channel id and re-admit it. Name, remark,
// tag, models, limits and the other settings stay editable.
var errSupplierCredentialImmutable = errors.New("credential_immutable: the credential of a key cannot be changed; to replace it, remove the key and upload the new one (要换凭证请下线后重新上传)")

// supplierChannelInput is everything a vendor or an admin may write to a
// supplier channel; any other channel field in the request is never decoded.
type supplierChannelInput struct {
	Id            int      `json:"id"`
	Type          int      `json:"type"`
	Key           string   `json:"key"`
	Name          string   `json:"name"`
	Remark        *string  `json:"remark"`
	Models        string   `json:"models"`
	Tag           *string  `json:"tag"`
	DeclaredTPM   *int64   `json:"declared_tpm"`
	TPMLimit      *int64   `json:"tpm_limit"`
	TPMStart      *int64   `json:"tpm_start"`
	RPMLimit      *int64   `json:"rpm_limit"`
	DailyUSDLimit *float64 `json:"daily_usd_limit"`
	Settings      string   `json:"settings"`
}

// maxDailyUSDLimit bounds daily_usd_limit to what its numeric(18,6) column holds.
const maxDailyUSDLimit = 1e12

// limitUpdates returns the declared limits the input sends, by column, all
// checked not negative; tpm_limit wins over declared_tpm. The JSON names are
// the vendor-facing ones; the columns are the gateway's (declared_tpm,
// declared_tpm_start, declared_rpm).
func (input *supplierChannelInput) limitUpdates() (map[string]any, error) {
	updates := map[string]any{}
	tpm := input.TPMLimit
	if tpm == nil {
		tpm = input.DeclaredTPM
	}
	for column, value := range map[string]*int64{"declared_tpm": tpm, "declared_tpm_start": input.TPMStart, "declared_rpm": input.RPMLimit} {
		if value == nil {
			continue
		}
		if *value < 0 {
			return nil, errors.New("tpm_limit, tpm_start and rpm_limit cannot be negative")
		}
		updates[column] = *value
	}
	if input.DailyUSDLimit != nil {
		if *input.DailyUSDLimit < 0 || *input.DailyUSDLimit > maxDailyUSDLimit {
			return nil, errors.New("daily_usd_limit must be between 0 and 1e12")
		}
		updates["daily_usd_limit"] = *input.DailyUSDLimit
	}
	return updates, nil
}

type supplierAddChannelRequest struct {
	Mode    string                `json:"mode"`
	Channel *supplierChannelInput `json:"channel"`
}

func vendorAllowedChannelTypes() []int {
	raw, ok := os.LookupEnv(vendorAllowedChannelTypesEnv)
	if !ok {
		return slices.Clone(defaultVendorChannelTypes)
	}
	types := make([]int, 0)
	for part := range strings.SplitSeq(raw, ",") {
		if channelType, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && channelType > 0 {
			types = append(types, channelType)
		}
	}
	return types
}

// vendorDeniedChannelTypes are never supplier types whatever the allow list
// says: New API refreshes or logs in with their stored credentials in the
// background, which would send a supplier key upstream.
var vendorDeniedChannelTypes = []int{constant.ChannelTypeTaskPlugin, constant.ChannelTypeCodex}

// checkVendorChannelType refuses a type a supplier channel may not have, and
// names the ones it may.
func checkVendorChannelType(channelType int) error {
	allowed := make([]string, 0)
	for _, allowedType := range vendorAllowedChannelTypes() {
		if poolCloudType(allowedType) != "" && !slices.Contains(vendorDeniedChannelTypes, allowedType) {
			allowed = append(allowed, strconv.Itoa(allowedType))
		}
	}
	if poolCloudType(channelType) == "" || !slices.Contains(allowed, strconv.Itoa(channelType)) {
		return errors.New("channel type is not allowed for vendor channels; allowed types: " + strings.Join(allowed, ","))
	}
	return nil
}

// normalizeSupplierModels trims the comma-separated model list and drops
// empty and repeated names.
func normalizeSupplierModels(models string) ([]string, error) {
	names := make([]string, 0)
	for name := range strings.SplitSeq(models, ",") {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(names, name) {
			continue
		}
		if len(name) > 255 {
			return nil, common.NewMessage("Model name is too long: {{model}}", map[string]any{"model": name})
		}
		names = append(names, name)
	}
	return names, nil
}

// resolveSupplierModels checks the models of a supplier channel. For a vendor
// every model must be enabled in pool_model_map for the cloud type, and an
// empty list means every such model.
func resolveSupplierModels(models string, channelType int, mapped bool) (string, error) {
	names, err := normalizeSupplierModels(models)
	if err != nil {
		return "", err
	}
	if !mapped {
		return strings.Join(names, ","), nil
	}
	cloudType := poolCloudType(channelType)
	if len(names) == 0 {
		names, err = model.EnabledPoolModels(cloudType)
		if err != nil {
			return "", err
		}
		if len(names) == 0 {
			return "", errors.New("no model is mapped for this cloud type; contact the administrator")
		}
		return strings.Join(names, ","), nil
	}
	missing, err := model.MissingPoolModels(cloudType, names)
	if err != nil {
		return "", err
	}
	if len(missing) > 0 {
		return "", errors.New("models not in the pool model map for " + cloudType + ": " + strings.Join(missing, ","))
	}
	return strings.Join(names, ","), nil
}

// supplierSettings is everything a supplier channel keeps in its settings
// column, which the gateway reads. An AWS key names how it is called
// (aws_api_type: Bedrock InvokeModel or Bedrock Mantle, empty meaning
// invoke_model), an Azure endpoint is given by resource name and API
// version, a Vertex one by region; the gateway builds the URL, so no address
// is stored.
type supplierSettings struct {
	AwsKeyType    dto.AwsKeyType    `json:"aws_key_type,omitempty"`
	AwsApiType    dto.AwsApiType    `json:"aws_api_type,omitempty"`
	AzureResource string            `json:"azure_resource,omitempty"`
	ApiVersion    string            `json:"api_version,omitempty"`
	VertexKeyType dto.VertexKeyType `json:"vertex_key_type,omitempty"`
	VertexRegion  string            `json:"vertex_region,omitempty"`
}

var (
	azureResourcePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	azureApiVersionPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(-preview)?$`)
)

// sanitizeSupplierSettings keeps only the settings of supplierSettings that
// apply to the channel type and validates them.
func sanitizeSupplierSettings(channelType int, raw string) (string, error) {
	kept, err := parseSupplierSettings(channelType, raw)
	if err != nil {
		return "", err
	}
	if kept == (supplierSettings{}) {
		return "", nil
	}
	encoded, err := common.Marshal(kept)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// parseSupplierSettings is sanitizeSupplierSettings before encoding. A Vertex
// key type left empty is json, as New API reads it.
func parseSupplierSettings(channelType int, raw string) (supplierSettings, error) {
	var settings supplierSettings
	if strings.TrimSpace(raw) != "" {
		if err := common.UnmarshalJsonStr(raw, &settings); err != nil {
			return supplierSettings{}, errors.New("invalid channel settings format")
		}
	}
	kept := supplierSettings{}
	switch channelType {
	case constant.ChannelTypeAws:
		switch settings.AwsKeyType {
		case "", dto.AwsKeyTypeAKSK, dto.AwsKeyTypeApiKey:
		default:
			return supplierSettings{}, errors.New("invalid aws_key_type")
		}
		kept.AwsKeyType = settings.AwsKeyType
		switch settings.AwsApiType {
		case "", dto.AwsApiTypeInvokeModel, dto.AwsApiTypeMantle:
		default:
			return supplierSettings{}, errors.New("invalid_format: aws_api_type must be invoke_model or mantle")
		}
		kept.AwsApiType = settings.AwsApiType
	case constant.ChannelTypeAzure:
		if !azureResourcePattern.MatchString(settings.AzureResource) {
			return supplierSettings{}, errors.New("azure_resource must match ^[a-z0-9][a-z0-9-]{1,62}$")
		}
		if settings.ApiVersion != "" && !azureApiVersionPattern.MatchString(settings.ApiVersion) {
			return supplierSettings{}, errors.New("api_version must look like 2024-10-21 or 2024-10-21-preview")
		}
		kept.AzureResource, kept.ApiVersion = settings.AzureResource, settings.ApiVersion
	case constant.ChannelTypeVertexAi:
		switch settings.VertexKeyType {
		case "", dto.VertexKeyTypeJSON:
			kept.VertexKeyType = dto.VertexKeyTypeJSON
		case dto.VertexKeyTypeAPIKey:
			kept.VertexKeyType = dto.VertexKeyTypeAPIKey
		default:
			return supplierSettings{}, errors.New("vertex_key_type must be json or api_key")
		}
		if settings.VertexRegion != "" && !vertexRegionPattern.MatchString(settings.VertexRegion) {
			return supplierSettings{}, errors.New("vertex_region must match ^(global|[a-z]+-[a-z]+[0-9]+)$")
		}
		kept.VertexRegion = settings.VertexRegion
	}
	return kept, nil
}

// storedSupplierSettings re-sanitizes stored settings for display; invalid
// stored settings read as empty.
func storedSupplierSettings(channel *model.Channel) string {
	settings, err := sanitizeSupplierSettings(channel.Type, channel.OtherSettings)
	if err != nil {
		return ""
	}
	return settings
}

func checkSupplierRemark(remark *string) error {
	if remark != nil && len(*remark) > 255 {
		return errors.New("remark is too long")
	}
	return nil
}

func supplierDatabaseError(c *gin.Context, action string, err error) {
	common.SysError(common.LogText("supplier channel %s failed: user_id=%d, error=%v", action, c.GetInt("id"), err))
	common.ApiError(c, errVendorDatabase)
}

// supplierKeyRejection is one key of an upload that was not created.
type supplierKeyRejection struct {
	InputIndex int    `json:"input_index"`
	Reason     string `json:"reason"`
}

// createSupplierChannels creates one supplier channel per key for the
// supplier: "single" takes one key, "batch" and "multi_to_single" split the
// key field (splitSupplierKeys). Each key is checked and created on its own;
// one that fails goes to rejected with its reason and the others are still
// created. mapped requires every model to be in pool_model_map (vendors).
func createSupplierChannels(c *gin.Context, supplierID int, request supplierAddChannelRequest, mapped bool) {
	if !model.PoolRevSupported() {
		common.ApiError(c, model.ErrPoolRevUnsupported)
		return
	}
	input := request.Channel
	if input == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := checkVendorChannelType(input.Type); err != nil {
		common.ApiError(c, err)
		return
	}
	limits, err := input.limitUpdates()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := checkSupplierRemark(input.Remark); err != nil {
		common.ApiError(c, err)
		return
	}
	settings, err := parseSupplierSettings(input.Type, input.Settings)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	storedSettings, err := sanitizeSupplierSettings(input.Type, input.Settings)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	models, err := resolveSupplierModels(input.Models, input.Type, mapped)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	keys, inputIndices, err := splitSupplierKeys(request.Mode, input.Type, settings, input.Key)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if len(keys) == 0 {
		common.ApiError(c, errors.New("channel key cannot be empty"))
		return
	}
	if limit := vendorMaxKeysPerRequest(); len(keys) > limit {
		common.ApiError(c, errors.New("at most "+strconv.Itoa(limit)+" keys can be added in one request"))
		return
	}
	if err := checkSupplierKeySecrets(); err != nil {
		common.ApiError(c, err)
		return
	}

	now := common.GetTimestamp()
	ids := make([]int, 0, len(keys))
	results := make([]gin.H, 0, len(keys))
	rejected := make([]supplierKeyRejection, 0)
	for i, key := range keys {
		form, reason := checkSupplierKey(input.Type, settings, key)
		if reason != "" {
			rejected = append(rejected, supplierKeyRejection{InputIndex: inputIndices[i], Reason: reason})
			continue
		}
		encrypted, fingerprint, err := encryptSupplierKeyForm(form)
		if err != nil {
			supplierDatabaseError(c, "encrypt", err)
			return
		}
		channel := model.Channel{
			Type:           input.Type,
			Key:            encrypted,
			KeyFingerprint: fingerprint,
			Name:           input.Name,
			Remark:         input.Remark,
			Models:         models,
			Tag:            input.Tag,
			Group:          model.VendorChannelGroup,
			Status:         common.ChannelStatusEnabled,
			CreatedTime:    now,
			OtherSettings:  storedSettings,
			SupplierId:     supplierID,
		}
		applySupplierLimits(&channel, limits)
		if err := model.InsertSupplierChannel(&channel); err != nil {
			if errors.Is(err, model.ErrSupplierKeyUnavailable) {
				rejected = append(rejected, supplierKeyRejection{InputIndex: inputIndices[i], Reason: keyRejectCredentialUnavailable})
				continue
			}
			if len(ids) > 0 {
				model.BumpSyncTopic(model.SyncTopicChannels)
			}
			supplierDatabaseError(c, "create", err)
			return
		}
		ids = append(ids, channel.Id)
		results = append(results, gin.H{"input_index": inputIndices[i], "channel_id": channel.Id})
	}
	data := gin.H{"ids": ids, "results": results, "rejected": rejected}
	if len(ids) == 0 {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "no key was added; see data.rejected", "data": data})
		return
	}
	model.BumpSyncTopic(model.SyncTopicChannels)
	if len(ids) == 1 {
		data["id"] = ids[0]
	}
	common.ApiSuccess(c, data)
}

// applySupplierLimits sets the declared limits of limitUpdates on a new channel.
func applySupplierLimits(channel *model.Channel, limits map[string]any) {
	if value, ok := limits["declared_tpm"].(int64); ok {
		channel.DeclaredTPM = value
	}
	if value, ok := limits["declared_tpm_start"].(int64); ok {
		channel.DeclaredTPMStart = value
	}
	if value, ok := limits["declared_rpm"].(int64); ok {
		channel.DeclaredRPM = value
	}
	if value, ok := limits["daily_usd_limit"].(float64); ok {
		channel.DailyUSDLimit = value
	}
}

// updateSupplierChannel edits the fields of supplierChannelInput the request
// sends, and on every edit resets base URL, setting (with its proxy),
// overrides, mappings and group to the supplier defaults. scope confines the
// lookup (a vendor's own channels); a removed key cannot be edited, and the
// credential of a listed one cannot change (errSupplierCredentialImmutable).
func updateSupplierChannel(c *gin.Context, scope *gorm.DB, rawBody []byte, mapped bool) (*model.Channel, bool) {
	var input supplierChannelInput
	var requestData map[string]any
	if common.Unmarshal(rawBody, &input) != nil || common.Unmarshal(rawBody, &requestData) != nil || input.Id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return nil, false
	}
	if _, ok := requestData["status"]; ok {
		common.ApiErrorT(c, "Invalid parameters")
		return nil, false
	}
	var origin model.Channel
	if err := scope.Session(&gorm.Session{}).Omit("key").First(&origin, "id = ?", input.Id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiError(c, err)
			return nil, false
		}
		supplierDatabaseError(c, "get", err)
		return nil, false
	}
	if origin.PoolRemovedAt > 0 {
		common.ApiError(c, errSupplierChannelRemoved)
		return nil, false
	}

	// The credential cannot change: no key, no other type, no setting that
	// names another credential. An empty key field is the form re-saved.
	if _, ok := requestData["key"]; ok && strings.TrimSpace(input.Key) != "" {
		common.ApiError(c, errSupplierCredentialImmutable)
		return nil, false
	}
	_, typeSent := requestData["type"]
	if typeSent && input.Type != origin.Type {
		common.ApiError(c, errSupplierCredentialImmutable)
		return nil, false
	}
	channelType := origin.Type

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
	if _, ok := requestData["remark"]; ok {
		if err := checkSupplierRemark(input.Remark); err != nil {
			common.ApiError(c, err)
			return nil, false
		}
		updates["remark"] = input.Remark
	}
	if _, ok := requestData["models"]; ok {
		resolved, err := resolveSupplierModels(input.Models, channelType, mapped)
		if err != nil {
			common.ApiError(c, err)
			return nil, false
		}
		updates["models"] = resolved
	}
	if _, ok := requestData["tag"]; ok {
		updates["tag"] = input.Tag
	}
	limits, err := input.limitUpdates()
	if err != nil {
		common.ApiError(c, err)
		return nil, false
	}
	maps.Copy(updates, limits)

	if _, ok := requestData["settings"]; ok {
		settings, err := parseSupplierSettings(channelType, input.Settings)
		if err != nil {
			common.ApiError(c, err)
			return nil, false
		}
		originSettings, err := parseSupplierSettings(origin.Type, origin.OtherSettings)
		if err != nil {
			originSettings = supplierSettings{}
		}
		if supplierCredentialKind(channelType, settings) != supplierCredentialKind(origin.Type, originSettings) {
			common.ApiError(c, errSupplierCredentialImmutable)
			return nil, false
		}
		encoded, err := sanitizeSupplierSettings(channelType, input.Settings)
		if err != nil {
			common.ApiError(c, err)
			return nil, false
		}
		updates["settings"] = encoded
	}

	if err := model.UpdateSupplierChannel(origin.Id, origin.SupplierId, updates); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiError(c, errSupplierChannelRemoved)
		} else {
			supplierDatabaseError(c, "update", err)
		}
		return nil, false
	}
	var updated model.Channel
	if err := model.DB.Omit("key").First(&updated, "id = ?", origin.Id).Error; err != nil {
		supplierDatabaseError(c, "reload", err)
		return nil, false
	}
	model.BumpSyncTopic(model.SyncTopicChannels)
	return &updated, true
}

// supplierKeyView is everything a vendor sees of a key: the channel fields it
// wrote and what the gateway reports in key_stats. Times are unix seconds,
// null when unknown. It never carries the key.
type supplierKeyView struct {
	Id                    int     `json:"id"`
	Name                  string  `json:"name"`
	Remark                string  `json:"remark"`
	CloudType             string  `json:"cloud_type"`
	Type                  int     `json:"type"`
	Status                int     `json:"status"`
	Models                string  `json:"models"`
	Tag                   *string `json:"tag"`
	Settings              string  `json:"settings"`
	AwsApiType            string  `json:"aws_api_type,omitempty"`
	PoolStatus            string  `json:"pool_status"`
	PoolReason            string  `json:"pool_reason"`
	CoolingUntil          *int64  `json:"cooling_until"`
	CreatedAt             int64   `json:"created_at"`
	ActivatedAt           *int64  `json:"activated_at"`
	EndedAt               *int64  `json:"ended_at"`
	AliveSeconds          int64   `json:"alive_seconds"`
	CoolingCount          int64   `json:"cooling_count"`
	TPMLimit              int64   `json:"tpm_limit"`
	TPMStart              int64   `json:"tpm_start"`
	RPMLimit              int64   `json:"rpm_limit"`
	DailyUSDLimit         float64 `json:"daily_usd_limit"`
	RampPercent           int64   `json:"ramp_percent"`
	EffectiveTPM          int64   `json:"effective_tpm"`
	TPMUsedLastMinute     int64   `json:"tpm_used_last_minute"`
	RPMUsedLastMinute     int64   `json:"rpm_used_last_minute"`
	RequestsTotal         int64   `json:"requests_total"`
	RateLimitedTotal      int64   `json:"rate_limited_total"`
	ErrorsTotal           int64   `json:"errors_total"`
	InputTokensTotal      int64   `json:"input_tokens_total"`
	OutputTokensTotal     int64   `json:"output_tokens_total"`
	CacheReadTokensTotal  int64   `json:"cache_read_tokens_total"`
	CacheWriteTokensTotal int64   `json:"cache_write_tokens_total"`
	UsdTotal              float64 `json:"usd_total"`
	LastUsedAt            *int64  `json:"last_used_at"`
}

func unixOrNil(t *time.Time) *int64 {
	if t == nil || t.IsZero() {
		return nil
	}
	seconds := t.Unix()
	return &seconds
}

func int64OrZero(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

// poolReasonRemoved is the reason of a removed key (contract section 5); a
// key removed before the gateway wrote its own reads with it.
const poolReasonRemoved = "removed"

// storedAwsApiType is how the gateway calls an AWS key: aws_api_type, empty
// meaning invoke_model. Other types have none.
func storedAwsApiType(channel *model.Channel) string {
	if channel.Type != constant.ChannelTypeAws {
		return ""
	}
	settings, err := parseSupplierSettings(channel.Type, channel.OtherSettings)
	if err != nil || settings.AwsApiType == "" {
		return string(dto.AwsApiTypeInvokeModel)
	}
	return string(settings.AwsApiType)
}

func newSupplierKeyView(channel *model.Channel, stat *model.KeyStat, now int64) supplierKeyView {
	view := supplierKeyView{
		Id:         channel.Id,
		Name:       channel.Name,
		CloudType:  poolCloudType(channel.Type),
		Type:       channel.Type,
		Status:     channel.Status,
		Models:     channel.Models,
		Tag:        channel.Tag,
		Settings:   storedSupplierSettings(channel),
		AwsApiType: storedAwsApiType(channel),
		PoolStatus: model.PoolStatusOf(channel, stat),
		CreatedAt:  channel.CreatedTime,
		TPMLimit:   channel.DeclaredTPM,
	}
	view.TPMStart, view.RPMLimit, view.DailyUSDLimit = channel.DeclaredTPMStart, channel.DeclaredRPM, channel.DailyUSDLimit
	if channel.Remark != nil {
		view.Remark = *channel.Remark
	}
	if stat != nil {
		if stat.StateReason != nil {
			view.PoolReason = *stat.StateReason
		}
		if view.PoolStatus == model.PoolStatusCooling {
			view.CoolingUntil = unixOrNil(stat.CooldownUntil)
		}
		view.ActivatedAt = unixOrNil(stat.ActiveAt)
		view.EndedAt = unixOrNil(stat.EndedAt)
		view.CoolingCount = int64OrZero(stat.CooldownCount)
		view.RampPercent = int64OrZero(stat.RampPct)
		view.EffectiveTPM = int64OrZero(stat.EffectiveTPM)
		view.TPMUsedLastMinute = int64OrZero(stat.LastMinTokens)
		view.RPMUsedLastMinute = int64OrZero(stat.LastMinRequests)
		view.RequestsTotal = int64OrZero(stat.Requests)
		view.RateLimitedTotal = int64OrZero(stat.RateLimited)
		view.ErrorsTotal = int64OrZero(stat.ErrorsTotal)
		view.InputTokensTotal = int64OrZero(stat.InputTokens)
		view.OutputTokensTotal = int64OrZero(stat.OutputTokens)
		view.CacheReadTokensTotal = int64OrZero(stat.CacheReadTokens)
		view.CacheWriteTokensTotal = int64OrZero(stat.CacheWriteTokens)
		if stat.ListCostUsd != nil {
			view.UsdTotal = *stat.ListCostUsd
		}
		view.LastUsedAt = unixOrNil(stat.LastUsedAt)
	}
	if channel.PoolRemovedAt > 0 {
		if view.EndedAt == nil {
			removedAt := channel.PoolRemovedAt
			view.EndedAt = &removedAt
		}
		if stat == nil || stat.State == nil || *stat.State != model.PoolStatusRemoved {
			view.PoolReason = poolReasonRemoved
		}
	}
	if view.ActivatedAt != nil {
		end := now
		if view.EndedAt != nil {
			end = *view.EndedAt
		}
		view.AliveSeconds = max(0, end-*view.ActivatedAt)
	}
	return view
}

// supplierKeyViews joins the channels with their key_stats rows.
func supplierKeyViews(channels []*model.Channel) ([]supplierKeyView, error) {
	ids := make([]int, len(channels))
	for i, channel := range channels {
		ids[i] = channel.Id
	}
	stats, err := model.GetKeyStats(ids)
	if err != nil {
		return nil, err
	}
	now := common.GetTimestamp()
	views := make([]supplierKeyView, 0, len(channels))
	for _, channel := range channels {
		var stat *model.KeyStat
		if row, ok := stats[channel.Id]; ok {
			stat = &row
		}
		views = append(views, newSupplierKeyView(channel, stat, now))
	}
	return views, nil
}

// capacityTPMCurrent is what the key can take now: the gateway's
// effective_tpm, which folds in the ramp step and any backoff after rate
// limits; while the gateway has not written it (0), tpm_limit ×
// ramp_percent / 100.
func (view *supplierKeyView) capacityTPMCurrent() int64 {
	if view.EffectiveTPM > 0 {
		return view.EffectiveTPM
	}
	return view.TPMLimit * view.RampPercent / 100
}

// supplierSummary is what a vendor sees of its own supplier as a whole.
type supplierSummary struct {
	Keys                map[string]int64 `json:"keys"`
	CapacityTPMDeclared int64            `json:"capacity_tpm_declared"`
	KeysWithoutLimit    int64            `json:"keys_without_limit"`
	CapacityTPMCurrent  int64            `json:"capacity_tpm_current"`
	TPMUsedLastMinute   int64            `json:"tpm_used_last_minute"`
	Utilization         float64          `json:"utilization"`
	TargetTPM           int64            `json:"target_tpm"`
	GapTPM              int64            `json:"gap_tpm"`
	NeedMoreKeys        bool             `json:"need_more_keys"`
	Last24h             supplierLast24h  `json:"last_24h"`
}

type supplierLast24h struct {
	Added           int64   `json:"added"`
	Died            int64   `json:"died"`
	AvgAliveSeconds float64 `json:"avg_alive_seconds"`
}

// summaryKeyBuckets names the keys counts, one per pool status.
var summaryKeyBuckets = map[string]string{
	model.PoolStatusPending: "pending",
	model.PoolStatusActive:  "active",
	model.PoolStatusCooling: "cooling",
	model.PoolStatusDead:    "dead",
	model.PoolStatusRemoved: "removed",
	model.PoolStatusStandby: "standby",
}

// buildSupplierSummary aggregates the views of every key of one supplier.
// Capacity counts enabled active keys only: declared is Σ tpm_limit, current is
// Σ of each key's capacityTPMCurrent, and keys_without_limit counts those of
// them with no tpm_limit, which add nothing to declared capacity. Last 24h counts keys created in the
// window, and keys that died (pool_status dead) with ended_at in the window,
// whose alive_seconds it averages.
func buildSupplierSummary(views []supplierKeyView, targetTPM int64, now int64) supplierSummary {
	summary := supplierSummary{Keys: map[string]int64{}, TargetTPM: targetTPM}
	for _, bucket := range summaryKeyBuckets {
		summary.Keys[bucket] = 0
	}
	since := now - 24*60*60
	var aliveSum int64
	for _, view := range views {
		summary.Keys[summaryKeyBuckets[view.PoolStatus]]++
		if view.PoolStatus == model.PoolStatusActive && view.Status == common.ChannelStatusEnabled {
			summary.CapacityTPMDeclared += view.TPMLimit
			summary.CapacityTPMCurrent += view.capacityTPMCurrent()
			if view.TPMLimit == 0 {
				summary.KeysWithoutLimit++
			}
		}
		summary.TPMUsedLastMinute += view.TPMUsedLastMinute
		if view.CreatedAt >= since {
			summary.Last24h.Added++
		}
		if view.PoolStatus == model.PoolStatusDead && view.EndedAt != nil && *view.EndedAt >= since {
			summary.Last24h.Died++
			aliveSum += view.AliveSeconds
		}
	}
	if summary.CapacityTPMCurrent > 0 {
		summary.Utilization = float64(summary.TPMUsedLastMinute) / float64(summary.CapacityTPMCurrent)
	}
	summary.GapTPM = max(0, targetTPM-summary.CapacityTPMDeclared)
	summary.NeedMoreKeys = summary.GapTPM > 0
	if summary.Last24h.Died > 0 {
		summary.Last24h.AvgAliveSeconds = float64(aliveSum) / float64(summary.Last24h.Died)
	}
	return summary
}
