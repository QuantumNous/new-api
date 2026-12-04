package controller

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Admin side of the supplier pool: the admin channel handlers send supplier
// channels through the supplier code in supplier_channel.go, and /api/pool
// manages suppliers, their vendor accounts and pool_model_map.

func restoreRequestBody(c *gin.Context, rawBody []byte) {
	c.Request.Body = io.NopCloser(bytes.NewReader(rawBody))
}

// AdminAddChannel is AddChannel for admins. channel.supplier_id picks the
// owner: absent means the internal supplier, a supplier id makes a supplier
// channel of that supplier, and an explicit 0 makes a platform channel that
// New API relays through, created by the original AddChannel.
func AdminAddChannel(c *gin.Context) {
	rawBody, err := c.GetRawData()
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var probe struct {
		Channel *struct {
			SupplierId *int `json:"supplier_id"`
		} `json:"channel"`
	}
	if err := common.Unmarshal(rawBody, &probe); err != nil || probe.Channel == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if probe.Channel.SupplierId != nil && *probe.Channel.SupplierId == 0 {
		restoreRequestBody(c, rawBody)
		AddChannel(c)
		return
	}
	var supplier *model.Supplier
	if probe.Channel.SupplierId == nil {
		supplier, err = model.GetInternalSupplier()
	} else {
		supplier, err = model.GetSupplierByID(*probe.Channel.SupplierId)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiError(c, errors.New("supplier does not exist"))
		return
	}
	if err != nil {
		supplierDatabaseError(c, "load supplier", err)
		return
	}
	var request supplierAddChannelRequest
	if err := common.Unmarshal(rawBody, &request); err != nil || request.Channel == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	createSupplierChannels(c, supplier.Id, request, false)
}

// AdminUpdateChannel is UpdateChannel for admins; a supplier channel is
// edited like a vendor edits it, so its key is encrypted and no upstream
// override is stored. Ownership never changes.
func AdminUpdateChannel(c *gin.Context) {
	rawBody, err := c.GetRawData()
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var probe struct {
		Id int `json:"id"`
	}
	_ = common.Unmarshal(rawBody, &probe)
	supplierIDs, err := model.SupplierChannelIDs([]int{probe.Id})
	if err != nil {
		supplierDatabaseError(c, "load", err)
		return
	}
	if len(supplierIDs) == 0 {
		restoreRequestBody(c, rawBody)
		UpdateChannel(c)
		return
	}
	if !authz.Can(c.GetInt("id"), c.GetInt("role"), authz.ChannelSensitiveWrite) {
		if field, changed := supplierSensitiveChange(probe.Id, rawBody); changed {
			common.ApiError(c, errors.New("changing "+field+" requires the channel sensitive write permission"))
			return
		}
	}
	updated, ok := updateSupplierChannel(c, model.DB.Model(&model.Channel{}).Where("supplier_id > 0"), rawBody, false)
	if !ok {
		return
	}
	updated.Key = ""
	common.ApiSuccess(c, updated)
}

// supplierSensitiveChange reports the first sensitive field the edit would
// change: other settings, another APIM base URL, or another quota group. A new key or another type is refused for every
// caller (errSupplierCredentialImmutable), and the other sensitive channel
// fields are never stored on a supplier channel.
func supplierSensitiveChange(id int, rawBody []byte) (string, bool) {
	var input supplierChannelInput
	var requestData map[string]any
	if common.Unmarshal(rawBody, &input) != nil || common.Unmarshal(rawBody, &requestData) != nil {
		return "", false
	}
	var origin model.Channel
	if err := model.DB.Omit("key").First(&origin, "id = ?", id).Error; err != nil {
		return "", false
	}
	if _, ok := requestData["settings"]; ok {
		if settings, err := sanitizeSupplierSettings(origin.Type, input.Settings, storedSupplierBaseURL(&origin)); err != nil || settings != origin.OtherSettings {
			return "settings", true
		}
	}
	// Moving an Azure APIM key to another address changes where its requests
	// go, like settings. A value that would be refused anyway (invalid,
	// empty, or a base URL for a key named by azure_resource) is left to
	// updateSupplierChannel, so everyone gets the same refusal.
	if sent, ok := sentSupplierBaseURL(requestData, input.BaseURL); ok {
		if stored := storedSupplierBaseURL(&origin); stored != "" && sent != stored && azureAPIMBaseURLPattern.MatchString(sent) {
			return "base_url", true
		}
	}
	// Another egress proxy, or none, changes where the key's requests leave
	// from. The stored one is compared in the clear: two encryptions of one
	// URL differ. A value that would be refused anyway is left to
	// updateSupplierChannel.
	if value, ok := requestData["egress"]; ok && value != nil {
		if egress, err := supplierEgress(input.Egress); err == nil {
			if stored, readable := storedSupplierEgress(&origin); !readable || stored != egress {
				return "egress", true
			}
		}
	}
	// Moving a key into, between or out of quota groups needs what
	// /api/pool/quota_groups/:id/keys needs.
	if _, ok := requestData["quota_group_id"]; ok {
		groupID := 0
		if input.QuotaGroupId != nil {
			groupID = *input.QuotaGroupId
		}
		if groupID != origin.QuotaGroupId {
			return "quota_group_id", true
		}
	}
	return "", false
}

// AdminDeleteChannel takes a supplier channel off the pool instead of
// deleting it; a platform channel is deleted by DeleteChannel.
func AdminDeleteChannel(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	supplierIDs, err := model.SupplierChannelIDs([]int{id})
	if err != nil {
		supplierDatabaseError(c, "load", err)
		return
	}
	if len(supplierIDs) == 0 {
		DeleteChannel(c)
		return
	}
	if _, err := model.RemoveSupplierChannels(0, supplierIDs); err != nil {
		supplierDatabaseError(c, "remove", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}

// AdminDeleteChannelBatch takes supplier channels off the pool and deletes
// platform channels; one batch may not mix the two.
func AdminDeleteChannelBatch(c *gin.Context) {
	rawBody, err := c.GetRawData()
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var request ChannelBatch
	if err := common.Unmarshal(rawBody, &request); err != nil || len(request.Ids) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	ids := uniqueVendorIDs(request.Ids)
	supplierIDs, err := model.SupplierChannelIDs(ids)
	if err != nil {
		supplierDatabaseError(c, "load", err)
		return
	}
	if len(supplierIDs) == 0 {
		restoreRequestBody(c, rawBody)
		DeleteChannelBatch(c)
		return
	}
	if len(supplierIDs) != len(ids) {
		common.ApiError(c, errors.New("a batch cannot mix supplier channels with platform channels"))
		return
	}
	removed, err := model.RemoveSupplierChannels(0, supplierIDs)
	if err != nil {
		supplierDatabaseError(c, "remove", err)
		return
	}
	common.ApiSuccess(c, removed)
}

var supplierCodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,63}$`)

func ListPoolSuppliers(c *gin.Context) {
	suppliers, err := model.ListSuppliers()
	if err != nil {
		supplierDatabaseError(c, "list suppliers", err)
		return
	}
	for i := range suppliers {
		describeSupplierEgress(&suppliers[i])
	}
	common.ApiSuccess(c, suppliers)
}

var (
	errSupplierEgressInternal = errors.New("egress_not_allowed: the keys of an internal supplier carry their own egress proxy")
	errTooManySupplierEgress  = fmt.Errorf("too_many_egress: a supplier has at most %d egress proxies", model.MaxSupplierEgress)
)

// storedSupplierEgressList decrypts the egress proxy list of a supplier; ok
// is false when it has one that cannot be read.
func storedSupplierEgressList(supplier *model.Supplier) (list []string, ok bool) {
	if supplier.PoolEgress == "" {
		return nil, true
	}
	plain, err := common.DecryptPoolKey(supplier.PoolEgress)
	if err != nil {
		return nil, false
	}
	if err := common.Unmarshal([]byte(plain), &list); err != nil {
		return nil, false
	}
	return list, true
}

// describeSupplierEgress fills what a response may say of a supplier's
// egress proxies: their number, and the scheme, host and port of each, never
// the credentials. An unreadable list counts as none.
func describeSupplierEgress(supplier *model.Supplier) {
	supplier.EgressCount, supplier.EgressHosts = 0, []string{}
	list, ok := storedSupplierEgressList(supplier)
	if !ok {
		return
	}
	for _, egress := range list {
		if parsed, err := url.Parse(egress); err == nil && parsed.Host != "" {
			supplier.EgressHosts = append(supplier.EgressHosts, parsed.Scheme+"://"+parsed.Host)
		}
	}
	supplier.EgressCount = len(list)
}

// SetPoolSupplierEgress replaces the egress proxy list of an external
// supplier; an empty list clears it. Root only (the route carries RootAuth):
// whoever sets a proxy sees every request and key that goes through it. The
// gateway pins each key of the supplier to one proxy of the list by
// consistent hashing, so a change moves only the keys of the proxies that
// were added or removed, and those go through admission again. Each URL
// follows the rules of a key's egress proxy (supplierEgress); repeated ones
// are stored once; at most model.MaxSupplierEgress.
func SetPoolSupplierEgress(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var request struct {
		Egress *[]string `json:"egress"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || request.Egress == nil {
		common.ApiError(c, errors.New("egress must be a list of proxy URLs; an empty list clears it"))
		return
	}
	supplier, err := model.GetSupplierByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiError(c, err)
			return
		}
		supplierDatabaseError(c, "load supplier", err)
		return
	}
	if supplier.IsInternal {
		common.ApiError(c, errSupplierEgressInternal)
		return
	}
	list := make([]string, 0, len(*request.Egress))
	for _, raw := range *request.Egress {
		egress, err := supplierEgress(raw)
		if err != nil || egress == "" {
			common.ApiError(c, errInvalidEgress)
			return
		}
		if !slices.Contains(list, egress) {
			list = append(list, egress)
		}
		// Checked as the list grows, so an oversized request stops early.
		if len(list) > model.MaxSupplierEgress {
			common.ApiError(c, errTooManySupplierEgress)
			return
		}
	}
	stored := ""
	if len(list) > 0 {
		plain, err := common.Marshal(list)
		if err != nil {
			supplierDatabaseError(c, "encode supplier egress", err)
			return
		}
		if stored, err = common.EncryptPoolKey(string(plain)); err != nil {
			supplierDatabaseError(c, "encrypt supplier egress", err)
			return
		}
	}
	if err := model.DB.Model(&model.Supplier{}).Where("id = ?", id).Update("pool_egress", stored).Error; err != nil {
		supplierDatabaseError(c, "update supplier egress", err)
		return
	}
	supplier.PoolEgress = stored
	describeSupplierEgress(supplier)
	common.ApiSuccess(c, supplier)
}

// errSupplierInternalImmutable refuses a change of suppliers.is_internal: an
// external supplier turned internal would have every key stopped for want of
// an egress proxy, and an internal one turned external would leave proxies
// the gateway no longer reads.
var errSupplierInternalImmutable = errors.New("is_internal is set when the supplier is created and cannot be changed")

// CreatePoolSupplier creates a supplier. Only root may create an internal
// one (is_internal), whose keys may carry an egress proxy.
func CreatePoolSupplier(c *gin.Context) {
	var request struct {
		Code       string `json:"code"`
		Name       string `json:"name"`
		TargetTPM  int64  `json:"target_tpm"`
		IsInternal bool   `json:"is_internal"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || !supplierCodePattern.MatchString(request.Code) || request.TargetTPM < 0 || len(request.Name) > 128 {
		common.ApiError(c, errors.New("code must match ^[a-z0-9][a-z0-9_-]{1,63}$, name at most 128 bytes, target_tpm not negative"))
		return
	}
	if request.IsInternal && c.GetInt("role") != common.RoleRootUser {
		common.ApiError(c, errors.New("only root can create an internal supplier"))
		return
	}
	supplier := model.Supplier{Code: request.Code, Name: request.Name, TargetTPM: request.TargetTPM, Status: model.SupplierStatusEnabled,
		IsInternal: request.IsInternal}
	if err := model.DB.Create(&supplier).Error; err != nil {
		var existing int64
		if model.DB.Model(&model.Supplier{}).Where("code = ?", request.Code).Count(&existing).Error == nil && existing > 0 {
			common.ApiError(c, errors.New("supplier code already exists"))
			return
		}
		supplierDatabaseError(c, "create supplier", err)
		return
	}
	describeSupplierEgress(&supplier)
	common.ApiSuccess(c, supplier)
}

// UpdatePoolSupplier sets the name, target_tpm or status of a supplier;
// is_internal cannot change (errSupplierInternalImmutable).
func UpdatePoolSupplier(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var request struct {
		Name       *string `json:"name"`
		TargetTPM  *int64  `json:"target_tpm"`
		Status     *int    `json:"status"`
		IsInternal *bool   `json:"is_internal"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	updates := map[string]any{}
	if request.Name != nil {
		if len(*request.Name) > 128 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		updates["name"] = *request.Name
	}
	if request.TargetTPM != nil {
		if *request.TargetTPM < 0 {
			common.ApiError(c, errors.New("target_tpm cannot be negative"))
			return
		}
		updates["target_tpm"] = *request.TargetTPM
	}
	if request.Status != nil {
		if *request.Status != model.SupplierStatusEnabled && *request.Status != model.SupplierStatusDisabled {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		updates["status"] = *request.Status
	}
	existing, err := model.GetSupplierByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiError(c, err)
			return
		}
		supplierDatabaseError(c, "load supplier", err)
		return
	}
	if request.IsInternal != nil && *request.IsInternal != existing.IsInternal {
		common.ApiError(c, errSupplierInternalImmutable)
		return
	}
	if len(updates) > 0 {
		if err := model.DB.Model(&model.Supplier{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			supplierDatabaseError(c, "update supplier", err)
			return
		}
	}
	supplier, err := model.GetSupplierByID(id)
	if err != nil {
		supplierDatabaseError(c, "load supplier", err)
		return
	}
	describeSupplierEgress(supplier)
	common.ApiSuccess(c, supplier)
}

// BindPoolSupplierUser makes a common user the vendor account of a supplier
// (supplier_id 0 unbinds). The vendor grant is given separately, through the
// user's permission override. No user can act for an internal supplier.
func BindPoolSupplierUser(c *gin.Context) {
	var request struct {
		UserId     int `json:"user_id"`
		SupplierId int `json:"supplier_id"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || request.UserId <= 0 || request.SupplierId < 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	role, err := model.GetUserRole(request.UserId)
	if err != nil {
		common.ApiError(c, gorm.ErrRecordNotFound)
		return
	}
	if role != common.RoleCommonUser {
		common.ApiError(c, errors.New("only a common user can act for a supplier"))
		return
	}
	if request.SupplierId > 0 {
		supplier, err := model.GetSupplierByID(request.SupplierId)
		if err != nil {
			common.ApiError(c, errors.New("supplier does not exist"))
			return
		}
		if supplier.IsInternal {
			common.ApiError(c, errors.New("no user can act for an internal supplier"))
			return
		}
	}
	if err := model.SetUserSupplierID(request.UserId, request.SupplierId); err != nil {
		supplierDatabaseError(c, "bind supplier user", err)
		return
	}
	common.ApiSuccess(c, gin.H{"user_id": request.UserId, "supplier_id": request.SupplierId})
}

type poolModelMapInput struct {
	Model         *string `json:"model"`
	CloudType     *string `json:"cloud_type"`
	Region        *string `json:"region"`
	UpstreamModel *string `json:"upstream_model"`
	Enabled       *bool   `json:"enabled"`
	// OutputBurndown weighs output tokens against quotas; default 1.
	OutputBurndown *float64 `json:"output_burndown"`
}

// validOutputBurndown bounds output_burndown to what its numeric(6,2)
// column holds exactly: 0.01 to 100, at most two decimals (never rounded).
func validOutputBurndown(value float64) bool {
	cents := value * 100
	return value >= 0.01 && value <= 100 && math.Abs(cents-math.Round(cents)) < 1e-6
}

var errInvalidOutputBurndown = errors.New("output_burndown must be between 0.01 and 100, with at most two decimals")

func validPoolModelName(name string) bool {
	return name != "" && len(name) <= 255 && !strings.Contains(name, ",")
}

// poolModelMapRegionPattern is a cloud region or region group as the gateway
// names it (us-east-1, europe-west4, eastus, eu); "*" is the fallback.
var poolModelMapRegionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

func validPoolModelMapRegion(region string) bool {
	return region == model.PoolModelMapAnyRegion || poolModelMapRegionPattern.MatchString(region)
}

func ListPoolModelMaps(c *gin.Context) {
	maps, err := model.ListPoolModelMaps()
	if err != nil {
		supplierDatabaseError(c, "list model map", err)
		return
	}
	common.ApiSuccess(c, maps)
}

func CreatePoolModelMap(c *gin.Context) {
	var input poolModelMapInput
	if err := c.ShouldBindJSON(&input); err != nil || input.Model == nil || input.CloudType == nil || input.UpstreamModel == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	entry := model.PoolModelMap{
		Model:          strings.TrimSpace(*input.Model),
		CloudType:      strings.TrimSpace(*input.CloudType),
		Region:         model.PoolModelMapAnyRegion,
		UpstreamModel:  strings.TrimSpace(*input.UpstreamModel),
		Enabled:        input.Enabled == nil || *input.Enabled,
		OutputBurndown: 1,
	}
	if input.OutputBurndown != nil {
		if !validOutputBurndown(*input.OutputBurndown) {
			common.ApiError(c, errInvalidOutputBurndown)
			return
		}
		entry.OutputBurndown = *input.OutputBurndown
	}
	if input.Region != nil && strings.TrimSpace(*input.Region) != "" {
		entry.Region = strings.TrimSpace(*input.Region)
	}
	if !validPoolModelName(entry.Model) || !validPoolCloudType(entry.CloudType) || entry.UpstreamModel == "" || len(entry.UpstreamModel) > 255 {
		common.ApiError(c, errors.New("model and upstream_model are required (no comma, at most 255 bytes); cloud_type is aws, azure, gcp, anthropic or vercel"))
		return
	}
	if !validPoolModelMapRegion(entry.Region) {
		common.ApiError(c, errors.New("region is * (every other region) or a region name: lower-case letters, digits and -, at most 64 bytes"))
		return
	}
	var existing int64
	if err := model.DB.Model(&model.PoolModelMap{}).Where("model = ? AND cloud_type = ? AND region = ?", entry.Model, entry.CloudType, entry.Region).
		Count(&existing).Error; err != nil {
		supplierDatabaseError(c, "check model map", err)
		return
	}
	if existing > 0 {
		common.ApiError(c, errors.New("the model is already mapped for this cloud type and region"))
		return
	}
	if err := model.DB.Create(&entry).Error; err != nil {
		supplierDatabaseError(c, "create model map", err)
		return
	}
	common.ApiSuccess(c, entry)
}

func UpdatePoolModelMap(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var input poolModelMapInput
	if err := c.ShouldBindJSON(&input); err != nil || input.Model != nil || input.CloudType != nil || input.Region != nil {
		common.ApiError(c, errors.New("only upstream_model, enabled and output_burndown can be changed; delete and recreate to change model, cloud_type or region"))
		return
	}
	updates := map[string]any{}
	if input.UpstreamModel != nil {
		upstream := strings.TrimSpace(*input.UpstreamModel)
		if upstream == "" || len(upstream) > 255 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		updates["upstream_model"] = upstream
	}
	if input.Enabled != nil {
		updates["enabled"] = *input.Enabled
	}
	if input.OutputBurndown != nil {
		if !validOutputBurndown(*input.OutputBurndown) {
			common.ApiError(c, errInvalidOutputBurndown)
			return
		}
		updates["output_burndown"] = *input.OutputBurndown
	}
	var entry model.PoolModelMap
	if err := model.DB.First(&entry, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiError(c, err)
			return
		}
		supplierDatabaseError(c, "load model map", err)
		return
	}
	if len(updates) > 0 {
		if err := model.DB.Model(&model.PoolModelMap{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			supplierDatabaseError(c, "update model map", err)
			return
		}
	}
	if err := model.DB.First(&entry, "id = ?", id).Error; err != nil {
		supplierDatabaseError(c, "load model map", err)
		return
	}
	common.ApiSuccess(c, entry)
}

// DeletePoolModelMap deletes a mapping. Keys already listing the model keep
// it; new keys can no longer name it.
func DeletePoolModelMap(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	result := model.DB.Delete(&model.PoolModelMap{}, "id = ?", id)
	if result.Error != nil {
		supplierDatabaseError(c, "delete model map", result.Error)
		return
	}
	if result.RowsAffected == 0 {
		common.ApiError(c, gorm.ErrRecordNotFound)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}
