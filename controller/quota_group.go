package controller

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Quota groups (model/quota_group.go): vendors manage the groups of their
// own supplier under /api/supplier, admins every group under /api/pool. A
// group of another supplier reads as missing to a vendor, and a key only
// ever joins a group of its own supplier, for admins too.

var (
	errQuotaGroupNotFound = errors.New("quota_group_not_found: the quota group does not exist")
	// errQuotaGroupFixedFields refuses to change what decides which keys fit
	// a group while keys are in it.
	errQuotaGroupFixedFields = errors.New("quota_group_not_empty: cloud_type, region and aws_api_type can only change while the group has no key that is not removed")
)

// keyRejectQuotaGroupMismatch rejects a key of an upload that does not fit
// the quota group the upload names (cloud type, AWS API type or region).
const keyRejectQuotaGroupMismatch = "quota_group_mismatch"

const maxQuotaGroupLimits = 500

type quotaGroupLimitInput struct {
	Model       string `json:"model"`
	DeclaredTPM int64  `json:"declared_tpm"`
	DeclaredRPM int64  `json:"declared_rpm"`
}

// quotaGroupInput is everything a request may write to a group; supplier_id
// is read for admins creating a group only.
type quotaGroupInput struct {
	SupplierId       *int                    `json:"supplier_id"`
	Name             *string                 `json:"name"`
	CloudType        *string                 `json:"cloud_type"`
	Region           *string                 `json:"region"`
	AwsApiType       *string                 `json:"aws_api_type"`
	AccountLabel     *string                 `json:"account_label"`
	DeclaredTPM      *int64                  `json:"declared_tpm"`
	DeclaredTPMStart *int64                  `json:"declared_tpm_start"`
	DeclaredRPM      *int64                  `json:"declared_rpm"`
	DeclaredTPD      *int64                  `json:"declared_tpd"`
	DailyUSDLimit    *float64                `json:"daily_usd_limit"`
	Status           *int                    `json:"status"`
	Limits           *[]quotaGroupLimitInput `json:"limits"`
}

// quotaGroupShape is what decides which keys fit a group.
type quotaGroupShape struct {
	cloudType, region, awsApiType string
}

// resolveShape applies the input to the current shape (zero for a new group)
// and validates the result: a known cloud type, "*" or a region name, and an
// AWS API type for AWS only (empty means invoke_model).
func (input *quotaGroupInput) resolveShape(current quotaGroupShape) (quotaGroupShape, error) {
	shape := current
	if input.CloudType != nil {
		shape.cloudType = strings.TrimSpace(*input.CloudType)
	}
	if input.Region != nil {
		shape.region = strings.TrimSpace(*input.Region)
	}
	if shape.region == "" {
		shape.region = model.QuotaGroupAnyRegion
	}
	if input.AwsApiType != nil {
		shape.awsApiType = strings.TrimSpace(*input.AwsApiType)
	} else if shape.cloudType != current.cloudType {
		shape.awsApiType = ""
	}
	if !validPoolCloudType(shape.cloudType) {
		return shape, errors.New("cloud_type must be aws, azure, gcp, anthropic, vercel or openrouter")
	}
	if !validPoolModelMapRegion(shape.region) {
		return shape, errors.New("region is * (any region) or a region name: lower-case letters, digits and -, at most 64 bytes")
	}
	if shape.cloudType == poolCloudAWS {
		switch dto.AwsApiType(shape.awsApiType) {
		case "":
			shape.awsApiType = string(dto.AwsApiTypeInvokeModel)
		case dto.AwsApiTypeInvokeModel, dto.AwsApiTypeMantle:
		default:
			return shape, errors.New("aws_api_type must be invoke_model or mantle")
		}
	} else if shape.awsApiType != "" {
		return shape, errors.New("aws_api_type is for aws groups only")
	}
	return shape, nil
}

// fieldUpdates validates the plain fields the input sends, by column.
func (input *quotaGroupInput) fieldUpdates() (map[string]any, error) {
	updates := map[string]any{}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" || len(name) > 64 {
			return nil, errors.New("name is required, at most 64 bytes")
		}
		updates["name"] = name
	}
	if input.AccountLabel != nil {
		if len(*input.AccountLabel) > 128 {
			return nil, errors.New("account_label is at most 128 bytes")
		}
		updates["account_label"] = strings.TrimSpace(*input.AccountLabel)
	}
	for column, value := range map[string]*int64{"declared_tpm": input.DeclaredTPM, "declared_tpm_start": input.DeclaredTPMStart,
		"declared_rpm": input.DeclaredRPM, "declared_tpd": input.DeclaredTPD} {
		if value == nil {
			continue
		}
		if *value < 0 {
			return nil, errors.New("declared_tpm, declared_tpm_start, declared_rpm and declared_tpd cannot be negative")
		}
		updates[column] = *value
	}
	if input.DailyUSDLimit != nil {
		if !validDailyUSDLimit(*input.DailyUSDLimit) {
			return nil, errInvalidDailyUSDLimit
		}
		updates["daily_usd_limit"] = *input.DailyUSDLimit
	}
	if input.Status != nil {
		if *input.Status != model.QuotaGroupStatusEnabled && *input.Status != model.QuotaGroupStatusDisabled {
			return nil, errors.New("status must be 1 (enabled) or 2 (disabled)")
		}
		updates["status"] = *input.Status
	}
	return updates, nil
}

// limitRows validates the per-model limits; nil when the input sends none.
func (input *quotaGroupInput) limitRows() (*[]model.QuotaGroupLimit, error) {
	if input.Limits == nil {
		return nil, nil
	}
	if len(*input.Limits) > maxQuotaGroupLimits {
		return nil, errors.New("at most " + strconv.Itoa(maxQuotaGroupLimits) + " limits")
	}
	rows := make([]model.QuotaGroupLimit, 0, len(*input.Limits))
	seen := map[string]bool{}
	for _, limit := range *input.Limits {
		name := strings.TrimSpace(limit.Model)
		if !validPoolModelName(name) || seen[name] {
			return nil, errors.New("each limit needs a model name, once (no comma, at most 255 bytes)")
		}
		if limit.DeclaredTPM < 0 || limit.DeclaredRPM < 0 {
			return nil, errors.New("limit declared_tpm and declared_rpm cannot be negative")
		}
		seen[name] = true
		rows = append(rows, model.QuotaGroupLimit{Model: name, DeclaredTPM: limit.DeclaredTPM, DeclaredRPM: limit.DeclaredRPM})
	}
	return &rows, nil
}

// quotaGroupKeyMismatch says why a key does not fit the group, or "" when it
// does: same cloud type, same AWS API type (AWS), and the group's region
// ("*" admits any, a key of unknown region fits "*" only).
func quotaGroupKeyMismatch(group *model.QuotaGroup, channelType int, awsApiType, region string) string {
	if poolCloudType(channelType) != group.CloudType {
		return "the key's cloud type is not the group's " + group.CloudType
	}
	if group.CloudType == poolCloudAWS && awsApiType != group.AwsApiType {
		return "the key's aws_api_type is not the group's " + group.AwsApiType
	}
	if group.Region != model.QuotaGroupAnyRegion && region != group.Region {
		if region == "" {
			return "the key's region is unknown (uploaded before quota groups); it fits a group of region * only"
		}
		return "the key's region is not the group's region"
	}
	return ""
}

func quotaGroupMismatchError(channelID int, reason string) error {
	prefix := keyRejectQuotaGroupMismatch + ": "
	if channelID > 0 {
		prefix += "key " + strconv.Itoa(channelID) + ": "
	}
	return errors.New(prefix + reason)
}

// channelAwsApiType is the AWS API type of a stored channel ("" for others).
func channelAwsApiType(channel *model.Channel) string {
	return storedAwsApiType(channel)
}

// settingsAwsApiType is the AWS API type of settings ("" for other types).
func settingsAwsApiType(channelType int, settings supplierSettings) string {
	if channelType != constant.ChannelTypeAws {
		return ""
	}
	if settings.AwsApiType == "" {
		return string(dto.AwsApiTypeInvokeModel)
	}
	return string(settings.AwsApiType)
}

// supplierKeyRegion is the region of a checked key: AWS the last part of
// the key, GCP vertex_region; ” for the others.
func supplierKeyRegion(channelType int, settings supplierSettings, storedKey string) string {
	switch channelType {
	case constant.ChannelTypeAws:
		parts := strings.Split(storedKey, "|")
		return parts[len(parts)-1]
	case constant.ChannelTypeVertexAi:
		return settings.VertexRegion
	default:
		return ""
	}
}

// groupStatView is one group_stats row as a vendor sees it; times are unix
// seconds, null when unknown.
type groupStatView struct {
	Model              string  `json:"model"`
	Ep                 string  `json:"ep"`
	State              string  `json:"state"`
	StateReason        string  `json:"state_reason"`
	StateSince         *int64  `json:"state_since"`
	CooldownUntil      *int64  `json:"cooldown_until"`
	CooldownCount      int64   `json:"cooldown_count"`
	RampPct            int64   `json:"ramp_pct"`
	EffectiveTPM       int64   `json:"effective_tpm"`
	LastMinTokens      int64   `json:"last_min_tokens"`
	LastMinRequests    int64   `json:"last_min_requests"`
	LastMinRateLimited int64   `json:"last_min_rate_limited"`
	LastMinErrors      int64   `json:"last_min_errors"`
	DayTokens          int64   `json:"day_tokens"`
	DayUsd             float64 `json:"day_usd"`
	UpdatedAt          *int64  `json:"updated_at"`
}

func newGroupStatView(stat model.GroupStat) groupStatView {
	view := groupStatView{
		Model:              stat.Model,
		Ep:                 stat.Ep,
		StateSince:         unixOrNil(stat.StateSince),
		CooldownUntil:      unixOrNil(stat.CooldownUntil),
		CooldownCount:      int64OrZero(stat.CooldownCount),
		RampPct:            int64OrZero(stat.RampPct),
		EffectiveTPM:       int64OrZero(stat.EffectiveTPM),
		LastMinTokens:      int64OrZero(stat.LastMinTokens),
		LastMinRequests:    int64OrZero(stat.LastMinRequests),
		LastMinRateLimited: int64OrZero(stat.LastMinRateLimited),
		LastMinErrors:      int64OrZero(stat.LastMinErrors),
		DayTokens:          int64OrZero(stat.DayTokens),
		UpdatedAt:          unixOrNil(stat.UpdatedAt),
	}
	if stat.State != nil {
		view.State = *stat.State
	}
	if stat.StateReason != nil {
		view.StateReason = *stat.StateReason
	}
	if stat.DayUsd != nil {
		view.DayUsd = *stat.DayUsd
	}
	return view
}

// quotaGroupView is a group with its limits, what its listed keys add up
// to, what the gateway reports of it now (group_stats) and the cumulative
// key_stats of all its keys.
type quotaGroupView struct {
	model.QuotaGroup
	Limits            []model.QuotaGroupLimit `json:"limits"`
	KeyCount          int64                   `json:"key_count"`
	KeyDeclaredTPMSum int64                   `json:"key_declared_tpm_sum"`
	Stats             []groupStatView         `json:"stats"`
	Usage             model.QuotaGroupUsage   `json:"usage"`
}

func quotaGroupViews(groups []model.QuotaGroup) ([]quotaGroupView, error) {
	ids := make([]int, len(groups))
	for i, group := range groups {
		ids[i] = group.Id
	}
	limits, err := model.GetQuotaGroupLimits(ids)
	if err != nil {
		return nil, err
	}
	totals, err := model.GetQuotaGroupKeyTotals(ids)
	if err != nil {
		return nil, err
	}
	stats, err := model.GetGroupStats(ids)
	if err != nil {
		return nil, err
	}
	usage, err := model.GetQuotaGroupUsage(ids)
	if err != nil {
		return nil, err
	}
	views := make([]quotaGroupView, 0, len(groups))
	for _, group := range groups {
		view := quotaGroupView{QuotaGroup: group, Limits: limits[group.Id], Stats: make([]groupStatView, 0), Usage: usage[group.Id]}
		if view.Limits == nil {
			view.Limits = make([]model.QuotaGroupLimit, 0)
		}
		view.KeyCount, view.KeyDeclaredTPMSum = totals[group.Id].KeyCount, totals[group.Id].DeclaredTPM
		for _, stat := range stats[group.Id] {
			view.Stats = append(view.Stats, newGroupStatView(stat))
		}
		views = append(views, view)
	}
	return views, nil
}

func quotaGroupID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return 0, false
	}
	return id, true
}

// quotaGroupError answers a model error of a group handler.
func quotaGroupError(c *gin.Context, action string, err error) {
	var keyErr model.ErrQuotaGroupKeyNotFound
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, errQuotaGroupNotFound):
		common.ApiError(c, errQuotaGroupNotFound)
	case errors.Is(err, model.ErrQuotaGroupNotEmpty), errors.Is(err, model.ErrQuotaGroupNameTaken),
		errors.Is(err, errQuotaGroupFixedFields), errors.As(err, &keyErr),
		strings.HasPrefix(err.Error(), keyRejectQuotaGroupMismatch+": "):
		common.ApiError(c, err)
	default:
		supplierDatabaseError(c, "quota group "+action, err)
	}
}

// listQuotaGroups answers the groups of the supplier (every group when 0).
func listQuotaGroups(c *gin.Context, supplierID int) {
	groups, err := model.ListQuotaGroups(supplierID)
	if err != nil {
		quotaGroupError(c, "list", err)
		return
	}
	views, err := quotaGroupViews(groups)
	if err != nil {
		quotaGroupError(c, "list", err)
		return
	}
	common.ApiSuccess(c, views)
}

func getQuotaGroup(c *gin.Context, supplierID int) {
	id, ok := quotaGroupID(c)
	if !ok {
		return
	}
	group, err := model.GetQuotaGroup(id, supplierID)
	if err != nil {
		quotaGroupError(c, "get", err)
		return
	}
	answerQuotaGroup(c, group)
}

func answerQuotaGroup(c *gin.Context, group *model.QuotaGroup) {
	views, err := quotaGroupViews([]model.QuotaGroup{*group})
	if err != nil {
		quotaGroupError(c, "get", err)
		return
	}
	common.ApiSuccess(c, views[0])
}

// createQuotaGroup creates a group of the supplier from the input.
func createQuotaGroup(c *gin.Context, supplierID int, input quotaGroupInput) {
	if input.Name == nil || input.CloudType == nil {
		common.ApiError(c, errors.New("name and cloud_type are required"))
		return
	}
	shape, err := input.resolveShape(quotaGroupShape{})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	updates, err := input.fieldUpdates()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	limits, err := input.limitRows()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	group := model.QuotaGroup{SupplierId: supplierID, CloudType: shape.cloudType, Region: shape.region, AwsApiType: shape.awsApiType,
		Status: model.QuotaGroupStatusEnabled}
	group.Name, _ = updates["name"].(string)
	group.AccountLabel, _ = updates["account_label"].(string)
	group.DeclaredTPM, _ = updates["declared_tpm"].(int64)
	group.DeclaredTPMStart, _ = updates["declared_tpm_start"].(int64)
	group.DeclaredRPM, _ = updates["declared_rpm"].(int64)
	group.DeclaredTPD, _ = updates["declared_tpd"].(int64)
	group.DailyUSDLimit, _ = updates["daily_usd_limit"].(float64)
	if status, ok := updates["status"].(int); ok {
		group.Status = status
	}
	var rows []model.QuotaGroupLimit
	if limits != nil {
		rows = *limits
	}
	if err := model.CreateQuotaGroup(&group, rows); err != nil {
		quotaGroupError(c, "create", err)
		return
	}
	created, err := model.GetQuotaGroup(group.Id, 0)
	if err != nil {
		quotaGroupError(c, "reload", err)
		return
	}
	answerQuotaGroup(c, created)
}

// updateQuotaGroup edits a group of the supplier (any when 0). cloud_type,
// region and aws_api_type only change while no listed key is in the group.
func updateQuotaGroup(c *gin.Context, supplierID int) {
	id, ok := quotaGroupID(c)
	if !ok {
		return
	}
	var input quotaGroupInput
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	updates, err := input.fieldUpdates()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	limits, err := input.limitRows()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	shapeSent := input.CloudType != nil || input.Region != nil || input.AwsApiType != nil
	err = model.UpdateQuotaGroup(id, supplierID, model.QuotaGroupUpdate{
		Updates: updates,
		Limits:  limits,
		Check: func(group *model.QuotaGroup, listedKeys int64) error {
			if !shapeSent {
				return nil
			}
			current := quotaGroupShape{cloudType: group.CloudType, region: group.Region, awsApiType: group.AwsApiType}
			shape, err := input.resolveShape(current)
			if err != nil {
				return quotaGroupInputError{err}
			}
			if shape != current {
				if listedKeys > 0 {
					return errQuotaGroupFixedFields
				}
				updates["cloud_type"], updates["region"], updates["aws_api_type"] = shape.cloudType, shape.region, shape.awsApiType
			}
			return nil
		},
	})
	var inputErr quotaGroupInputError
	if errors.As(err, &inputErr) {
		common.ApiError(c, inputErr.err)
		return
	}
	if err != nil {
		quotaGroupError(c, "update", err)
		return
	}
	group, err := model.GetQuotaGroup(id, 0)
	if err != nil {
		quotaGroupError(c, "reload", err)
		return
	}
	model.BumpSyncTopic(model.SyncTopicChannels)
	answerQuotaGroup(c, group)
}

// quotaGroupInputError carries a validation error out of a model callback.
type quotaGroupInputError struct{ err error }

func (e quotaGroupInputError) Error() string { return e.err.Error() }

func deleteQuotaGroup(c *gin.Context, supplierID int) {
	id, ok := quotaGroupID(c)
	if !ok {
		return
	}
	if err := model.DeleteQuotaGroup(id, supplierID); err != nil {
		quotaGroupError(c, "delete", err)
		return
	}
	common.ApiSuccess(c, gin.H{"id": id})
}

// assignQuotaGroupKeys adds keys to and removes keys from a group of the
// supplier (any when 0), all or nothing: every key added is a listed key of
// the group's supplier that fits the group (quotaGroupKeyMismatch, from the
// stored type, settings and pool_region; the key is never decrypted), and
// every key removed is in the group. A key in another group moves.
func assignQuotaGroupKeys(c *gin.Context, supplierID int) {
	id, ok := quotaGroupID(c)
	if !ok {
		return
	}
	var request struct {
		Add    []int `json:"add"`
		Remove []int `json:"remove"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	add, remove := uniqueVendorIDs(request.Add), uniqueVendorIDs(request.Remove)
	if len(add)+len(remove) == 0 {
		common.ApiError(c, errors.New("add or remove must name at least one key id"))
		return
	}
	for _, channelID := range add {
		if slices.Contains(remove, channelID) {
			common.ApiError(c, errors.New("a key cannot be both added and removed"))
			return
		}
	}
	if limit := vendorMaxKeysPerRequest(); len(add)+len(remove) > limit {
		common.ApiError(c, errors.New("at most "+strconv.Itoa(limit)+" keys in one request"))
		return
	}
	added, removed, err := model.AssignQuotaGroupKeys(id, supplierID, add, remove, func(group *model.QuotaGroup, adding []model.Channel) error {
		for i := range adding {
			channel := &adding[i]
			if reason := quotaGroupKeyMismatch(group, channel.Type, channelAwsApiType(channel), channel.PoolRegion); reason != "" {
				return quotaGroupMismatchError(channel.Id, reason)
			}
		}
		return nil
	})
	if err != nil {
		quotaGroupError(c, "assign keys", err)
		return
	}
	common.ApiSuccess(c, gin.H{"added": added, "removed": removed})
}

// The vendor handlers act for the caller's supplier.

func VendorListQuotaGroups(c *gin.Context)      { listQuotaGroups(c, vendorSupplierID(c)) }
func VendorGetQuotaGroup(c *gin.Context)        { getQuotaGroup(c, vendorSupplierID(c)) }
func VendorUpdateQuotaGroup(c *gin.Context)     { updateQuotaGroup(c, vendorSupplierID(c)) }
func VendorDeleteQuotaGroup(c *gin.Context)     { deleteQuotaGroup(c, vendorSupplierID(c)) }
func VendorAssignQuotaGroupKeys(c *gin.Context) { assignQuotaGroupKeys(c, vendorSupplierID(c)) }

// VendorCreateQuotaGroup creates a group of the caller's supplier; a
// supplier_id in the body is ignored.
func VendorCreateQuotaGroup(c *gin.Context) {
	var input quotaGroupInput
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	createQuotaGroup(c, vendorSupplierID(c), input)
}

// The admin handlers see every supplier's groups.

// AdminListQuotaGroups lists every group, or one supplier's with ?supplier_id=.
func AdminListQuotaGroups(c *gin.Context) {
	supplierID := 0
	if raw := c.Query("supplier_id"); raw != "" {
		id, err := strconv.Atoi(raw)
		if err != nil || id <= 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		supplierID = id
	}
	listQuotaGroups(c, supplierID)
}

func AdminGetQuotaGroup(c *gin.Context)        { getQuotaGroup(c, 0) }
func AdminUpdateQuotaGroup(c *gin.Context)     { updateQuotaGroup(c, 0) }
func AdminDeleteQuotaGroup(c *gin.Context)     { deleteQuotaGroup(c, 0) }
func AdminAssignQuotaGroupKeys(c *gin.Context) { assignQuotaGroupKeys(c, 0) }

// AdminCreateQuotaGroup creates a group of the supplier_id the body names
// (internal included).
func AdminCreateQuotaGroup(c *gin.Context) {
	var input quotaGroupInput
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if input.SupplierId == nil || *input.SupplierId <= 0 {
		common.ApiError(c, errors.New("supplier_id is required"))
		return
	}
	if _, err := model.GetSupplierByID(*input.SupplierId); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiError(c, errors.New("supplier does not exist"))
			return
		}
		supplierDatabaseError(c, "load supplier", err)
		return
	}
	createQuotaGroup(c, *input.SupplierId, input)
}

// summaryGroups loads what the supplier summary needs of the groups of the
// views: the group's declared_tpm, its effective_tpm in group_stats (the
// whole-group row of the group's endpoint) and whether it is enabled.
// Groups of another supplier are left out.
func summaryGroups(views []supplierKeyView, supplierID int) (map[int]summaryGroup, error) {
	ids := make([]int, 0)
	for _, view := range views {
		if view.QuotaGroupId > 0 && !slices.Contains(ids, view.QuotaGroupId) {
			ids = append(ids, view.QuotaGroupId)
		}
	}
	groups, err := model.GetQuotaGroupsByIDs(ids)
	if err != nil {
		return nil, err
	}
	stats, err := model.GetGroupStats(ids)
	if err != nil {
		return nil, err
	}
	result := make(map[int]summaryGroup, len(groups))
	for id, group := range groups {
		if group.SupplierId != supplierID {
			continue
		}
		entry := summaryGroup{DeclaredTPM: group.DeclaredTPM, Enabled: group.Status == model.QuotaGroupStatusEnabled}
		ep := groupStatsEpRealtime
		if group.AwsApiType == string(dto.AwsApiTypeMantle) {
			ep = groupStatsEpMantle
		}
		for _, stat := range stats[id] {
			if stat.Model == model.GroupStatAllModels && stat.Ep == ep {
				entry.EffectiveTPM = int64OrZero(stat.EffectiveTPM)
			}
		}
		result[id] = entry
	}
	return result, nil
}

// Endpoints of group_stats rows: rt is InvokeModel and every non-AWS cloud,
// mantle is Bedrock Mantle.
const (
	groupStatsEpRealtime = "rt"
	groupStatsEpMantle   = "mantle"
)
