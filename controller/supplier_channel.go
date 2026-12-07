package controller

import (
	"errors"
	"maps"
	"net"
	"net/http"
	"net/url"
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
// supplierChannelInput alone, carries an encrypted key, and keeps proxy,
// overrides and mappings empty. Only an Azure key may carry a base URL: the
// address of its Azure API Management endpoint (supplierBaseURL). Any key may
// carry one egress proxy of its own (supplierEgress), kept encrypted in
// pool_egress, never in setting: setting.proxy, the proxy of an ordinary
// channel, is stored in the clear and is not read by the gateway.

var errVendorDatabase = common.NewMessage("Database error, please contact the administrator")

// errVendorChannelNotUsable answers an admin action that would send a vendor
// key upstream from New API, such as a test, a balance or a model list query.
var errVendorChannelNotUsable = errors.New("vendor channels are only stored for the gateway and are never used by New API")

var errSupplierChannelRemoved = errors.New("the key has been removed from the pool; upload it again as a new key")

// errSupplierCredentialImmutable refuses any edit of a listed key's
// credential: the key itself, the channel type, a setting that decides
// which credential it is (supplierCredentialKind), or the form of an Azure
// key (azure_resource or APIM base URL; the APIM address itself may change,
// 12-03). Agreed with the gateway on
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
	// QuotaGroupId puts the key in a quota group of its supplier; 0 takes
	// it out (PUT). It is not part of the credential.
	QuotaGroupId *int `json:"quota_group_id"`
	// BaseURL is the APIM endpoint of an Azure key (supplierBaseURL); other
	// types ignore it. A PUT may change it, not clear or add it.
	BaseURL string `json:"base_url"`
	// Egress is the egress proxy URL of the key (supplierEgress), optional:
	// the gateway sends the key's requests through it, and through the
	// egress of its pool when there is none. Several keys may share one. A
	// PUT without the field keeps the stored one, and an empty one clears it.
	Egress string `json:"egress"`
}

// maxSupplierEgressBytes bounds an egress proxy URL so its ciphertext fits
// channels.pool_egress.
const maxSupplierEgressBytes = 1024

var errInvalidEgress = errors.New("invalid_egress: egress must be an http, https, socks5 or socks5h proxy URL with a host and no path, query or fragment")

// errEgressNotPublic refuses a vendor's proxy that points into a private
// network: the gateway would dial it from inside ours.
var errEgressNotPublic = errors.New("invalid_egress: egress must be a public address")

// supplierEgress checks the egress proxy URL of a key and returns the form
// that is stored: empty for none. The rules are the gateway's ParseProxyURL
// (internal/platform/config/route_policy.go), which checks the stored value
// again: an http, https, socks5 or socks5h URL with a host, no path beyond
// "/", and no query, fragment or opaque part. They are also those of a
// channel's own proxy setting (common.ParseProxyURLStrict).
//
// vendor is true on the vendor routes: a vendor's proxy must be a public
// address (egressHostIsPublic). An admin may name a private one, such as a
// jump host of ours.
func supplierEgress(raw string, vendor bool) (string, error) {
	egress := strings.TrimSpace(raw)
	if egress == "" {
		return "", nil
	}
	if len(egress) > maxSupplierEgressBytes {
		return "", errInvalidEgress
	}
	parsed, err := url.Parse(egress)
	if err != nil {
		return "", errInvalidEgress
	}
	switch parsed.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return "", errInvalidEgress
	}
	if parsed.Hostname() == "" || (parsed.Path != "" && parsed.Path != "/") ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != "" {
		return "", errInvalidEgress
	}
	if vendor && !egressHostIsPublic(parsed.Hostname()) {
		return "", errEgressNotPublic
	}
	parsed.Path, parsed.RawPath = "", ""
	return parsed.String(), nil
}

// egressHostIsPublic refuses the hosts that plainly name a private network:
// an IP address that is loopback, private, link-local or unspecified, and
// the names localhost, *.localhost, *.local, *.internal and those without a
// dot. A public name that resolves to a private address is not caught here:
// the name is resolved by the gateway, when it dials.
func egressHostIsPublic(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip := net.ParseIP(host); ip != nil {
		return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast())
	}
	if !strings.Contains(host, ".") || host == "localhost" {
		return false
	}
	for _, suffix := range []string{".localhost", ".local", ".internal"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}

// storedSupplierEgress decrypts the egress proxy of a stored channel; ok is
// false when it has one that cannot be read.
func storedSupplierEgress(channel *model.Channel) (egress string, ok bool) {
	if channel.PoolEgress == "" {
		return "", true
	}
	egress, err := common.DecryptPoolKey(channel.PoolEgress)
	return egress, err == nil
}

// supplierEgressHost is all a response says of a key's egress proxy: its
// scheme, host and port, never the credentials. An unreadable one shows as
// empty.
func supplierEgressHost(channel *model.Channel) string {
	egress, ok := storedSupplierEgress(channel)
	if !ok || egress == "" {
		return ""
	}
	parsed, err := url.Parse(egress)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

// azureAPIMBaseURLPattern is the only base URL an Azure key may carry: an
// Azure API Management endpoint the gateway calls with the key in the
// Ocp-Apim-Subscription-Key header. Agreed with the user on 12-03.
var azureAPIMBaseURLPattern = regexp.MustCompile(`^https://[a-z0-9][a-z0-9-]{1,62}\.azure-api\.net/cloud/v1/messages$`)

var errInvalidBaseURL = errors.New("invalid_base_url: base_url must look like https://<name>.azure-api.net/cloud/v1/messages")

// vendorAzureAPIMEnabledEnv turns the APIM form of an Azure key on. Off by
// default (12-05): an APIM instance is the supplier's own gateway and what it
// forwards to is set in the supplier's policies, so the platform cannot tell
// that the key reaches an official resource. Off, an upload with a base_url
// and a move of an APIM key to another address are refused
// (errAzureAPIMDisabled); keys already stored keep their address and every
// other edit, and the gateway decides on its own whether to call them. The
// form itself (validation, storage, the contract) stays.
const vendorAzureAPIMEnabledEnv = "VENDOR_AZURE_APIM_ENABLED"

var errAzureAPIMDisabled = errors.New("azure_apim_disabled: Azure keys with a Base URL (Azure APIM) are not accepted; upload the key with its Azure resource name instead")

func vendorAzureAPIMEnabled() bool {
	return common.GetEnvOrDefaultBool(vendorAzureAPIMEnabledEnv, false)
}

// normalizeSupplierBaseURL trims spaces and one trailing slash; empty means
// no base URL.
func normalizeSupplierBaseURL(raw string) string {
	return strings.TrimSuffix(strings.TrimSpace(raw), "/")
}

// supplierBaseURL is the base URL a supplier channel of the type stores: for
// an Azure key the normalized APIM endpoint, which must match
// azureAPIMBaseURLPattern, or empty; for every other type empty, whatever
// was sent.
func supplierBaseURL(channelType int, raw string) (string, error) {
	if channelType != constant.ChannelTypeAzure {
		return "", nil
	}
	baseURL := normalizeSupplierBaseURL(raw)
	if baseURL != "" && !azureAPIMBaseURLPattern.MatchString(baseURL) {
		return "", errInvalidBaseURL
	}
	if baseURL != "" && !vendorAzureAPIMEnabled() {
		return "", errAzureAPIMDisabled
	}
	return baseURL, nil
}

// sentSupplierBaseURL is the normalized base_url of a PUT, and whether it was
// sent: a field absent or null is not sent.
func sentSupplierBaseURL(requestData map[string]any, raw string) (string, bool) {
	if value, ok := requestData["base_url"]; !ok || value == nil {
		return "", false
	}
	return normalizeSupplierBaseURL(raw), true
}

// supplierBaseURLUpdate decides the base URL of a PUT (12-03) from the one
// stored (storedSupplierBaseURL) and the one sent (sentSupplierBaseURL):
// baseURL is the key's base URL after the edit, and write whether the
// update writes the column. An Azure APIM key may move to another valid
// APIM address, never be cleared (errInvalidBaseURL); a key without one (an
// Azure key named by azure_resource) cannot take one
// (errSupplierCredentialImmutable), so neither form turns into the other.
// An APIM key whose address does not change leaves the column alone, so an
// edit of other fields never writes back an address another edit has just
// changed; every other key has it written empty.
func supplierBaseURLUpdate(channelType int, stored string, sent string, sentOK bool) (baseURL string, write bool, err error) {
	if channelType != constant.ChannelTypeAzure || stored == "" {
		if channelType == constant.ChannelTypeAzure && sentOK && sent != "" {
			return "", false, errSupplierCredentialImmutable
		}
		return "", true, nil
	}
	switch {
	case !sentOK || sent == stored:
		return stored, false, nil
	case sent == "" || !azureAPIMBaseURLPattern.MatchString(sent):
		return "", false, errInvalidBaseURL
	case !vendorAzureAPIMEnabled():
		return "", false, errAzureAPIMDisabled
	default:
		return sent, true, nil
	}
}

// storedSupplierBaseURL is the base URL a stored supplier channel keeps:
// only an Azure key has one.
func storedSupplierBaseURL(channel *model.Channel) string {
	if channel.Type != constant.ChannelTypeAzure || channel.BaseURL == nil {
		return ""
	}
	return *channel.BaseURL
}

// maxDailyUSDLimit bounds daily_usd_limit to what its numeric(18,6) column
// holds: twelve integer digits, so strictly below 1e12.
const maxDailyUSDLimit = 1e12

func validDailyUSDLimit(value float64) bool {
	return value >= 0 && value < maxDailyUSDLimit
}

var errInvalidDailyUSDLimit = errors.New("daily_usd_limit must be at least 0 and below 1e12")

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
		if !validDailyUSDLimit(*input.DailyUSDLimit) {
			return nil, errInvalidDailyUSDLimit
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

// internalChannelTypes are the types a key of an internal supplier (our own
// account) may have besides the allowed ones: they are held back from vendors,
// not from us.
var internalChannelTypes = []int{constant.ChannelTypeOpenRouter}

// checkVendorChannelType refuses a type a supplier channel may not have, and
// names the ones it may. internal says the supplier is an internal one.
func checkVendorChannelType(channelType int, internal bool) error {
	types := vendorAllowedChannelTypes()
	if internal {
		for _, internalType := range internalChannelTypes {
			if !slices.Contains(types, internalType) {
				types = append(types, internalType)
			}
		}
	}
	allowed := make([]string, 0)
	for _, allowedType := range types {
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
// version, a Vertex one by region; the gateway builds the URL. The one
// address stored is the base URL of an Azure APIM key, which takes the place
// of the resource name.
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
// apply to the channel type and validates them. baseURL is the key's
// (supplierBaseURL): an Azure key with one has no azure_resource.
func sanitizeSupplierSettings(channelType int, raw string, baseURL string) (string, error) {
	kept, err := parseSupplierSettings(channelType, raw, baseURL)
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
// key type left empty is json, as New API reads it. An Azure key names its
// endpoint either by azure_resource or by baseURL: with a base URL any
// azure_resource sent is dropped, without one it is required.
func parseSupplierSettings(channelType int, raw string, baseURL string) (supplierSettings, error) {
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
		if baseURL == "" {
			if !azureResourcePattern.MatchString(settings.AzureResource) {
				return supplierSettings{}, errors.New("azure_resource must match ^[a-z0-9][a-z0-9-]{1,62}$")
			}
			kept.AzureResource = settings.AzureResource
		}
		if settings.ApiVersion != "" && !azureApiVersionPattern.MatchString(settings.ApiVersion) {
			return supplierSettings{}, errors.New("api_version must look like 2024-10-21 or 2024-10-21-preview")
		}
		kept.ApiVersion = settings.ApiVersion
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
	settings, err := sanitizeSupplierSettings(channel.Type, channel.OtherSettings, storedSupplierBaseURL(channel))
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
	// ExistingChannelID and ExistingName name the supplier's own listed key
	// that holds the same credential, for credential_unavailable only, so
	// the uploader can find it. Never a key of another supplier.
	ExistingChannelID int    `json:"existing_channel_id,omitempty"`
	ExistingName      string `json:"existing_name,omitempty"`
}

// duplicateKeyRejection is the rejection of a key the supplier already
// lists, naming that key when it can be read.
func duplicateKeyRejection(c *gin.Context, inputIndex int, supplierID int, fingerprint string) supplierKeyRejection {
	rejection := supplierKeyRejection{InputIndex: inputIndex, Reason: keyRejectCredentialUnavailable}
	id, name, ok, err := model.ListedSupplierKey(supplierID, fingerprint)
	if err != nil {
		common.SysError(common.LogText("supplier channel find duplicate failed: user_id=%d, error=%v", c.GetInt("id"), err))
		return rejection
	}
	if ok {
		rejection.ExistingChannelID = id
		rejection.ExistingName = name
	}
	return rejection
}

// createSupplierChannels creates one supplier channel per key for the
// supplier: "single" takes one key, "batch" and "multi_to_single" split the
// key field (splitSupplierKeys). Each key is checked and created on its own;
// one that fails goes to rejected with its reason and the others are still
// created. mapped requires every model to be in pool_model_map (vendors).
// internal says the supplier is an internal one, which may hold more types.
func createSupplierChannels(c *gin.Context, supplierID int, internal bool, request supplierAddChannelRequest, mapped bool) {
	if !model.PoolRevSupported() {
		common.ApiError(c, model.ErrPoolRevUnsupported)
		return
	}
	input := request.Channel
	if input == nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := checkVendorChannelType(input.Type, internal); err != nil {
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
	baseURL, err := supplierBaseURL(input.Type, input.BaseURL)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	egress, err := supplierEgress(input.Egress, mapped)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	settings, err := parseSupplierSettings(input.Type, input.Settings, baseURL)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	storedSettings, err := sanitizeSupplierSettings(input.Type, input.Settings, baseURL)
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
	group, err := supplierInputQuotaGroup(input.QuotaGroupId, supplierID)
	if err != nil {
		quotaGroupError(c, "load", err)
		return
	}
	awsApiType := settingsAwsApiType(input.Type, settings)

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
		region := supplierKeyRegion(input.Type, settings, form.stored)
		if group != nil && quotaGroupKeyMismatch(group, input.Type, awsApiType, region) != "" {
			rejected = append(rejected, supplierKeyRejection{InputIndex: inputIndices[i], Reason: keyRejectQuotaGroupMismatch})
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
			PoolRegion:     region,
		}
		if group != nil {
			channel.QuotaGroupId = group.Id
		}
		if baseURL != "" {
			channel.BaseURL = &baseURL
		}
		if egress != "" {
			// Every key of a batch goes through the same proxy; each row
			// gets its own ciphertext.
			if channel.PoolEgress, err = common.EncryptPoolKey(egress); err != nil {
				supplierDatabaseError(c, "encrypt egress", err)
				return
			}
		}
		applySupplierLimits(&channel, limits)
		if err := model.InsertSupplierChannel(&channel); err != nil {
			if errors.Is(err, model.ErrSupplierKeyUnavailable) {
				rejected = append(rejected, duplicateKeyRejection(c, inputIndices[i], supplierID, fingerprint))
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

// supplierInputQuotaGroup loads the quota group an input names for a key of
// the supplier: nil for none (absent or 0), errQuotaGroupNotFound for a
// group that is not the supplier's.
func supplierInputQuotaGroup(id *int, supplierID int) (*model.QuotaGroup, error) {
	if id == nil || *id == 0 {
		return nil, nil
	}
	if *id < 0 {
		return nil, errQuotaGroupNotFound
	}
	group, err := model.GetQuotaGroup(*id, supplierID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errQuotaGroupNotFound
	}
	return group, err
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
// sends, and on every edit resets setting (with its proxy), overrides,
// mappings and group to the supplier defaults, and the base URL to the
// Azure APIM key's (empty for the others). scope confines the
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
	sent, sentOK := sentSupplierBaseURL(requestData, input.BaseURL)
	baseURL, writeBaseURL, err := supplierBaseURLUpdate(channelType, storedSupplierBaseURL(&origin), sent, sentOK)
	if err != nil {
		common.ApiError(c, err)
		return nil, false
	}

	updates := map[string]any{
		"group":               model.VendorChannelGroup,
		"setting":             "",
		"header_override":     "",
		"param_override":      "",
		"model_mapping":       "",
		"status_code_mapping": "",
	}
	if writeBaseURL {
		updates["base_url"] = baseURL
	}
	// The egress proxy is not reset like setting: an edit that does not send
	// it keeps the stored one. An empty one clears it, and the key then
	// leaves through the egress of its pool.
	if value, ok := requestData["egress"]; ok && value != nil {
		egress, err := supplierEgress(input.Egress, mapped)
		if err != nil {
			common.ApiError(c, err)
			return nil, false
		}
		if stored, readable := storedSupplierEgress(&origin); !readable || stored != egress {
			encrypted := ""
			if egress != "" {
				if encrypted, err = common.EncryptPoolKey(egress); err != nil {
					supplierDatabaseError(c, "encrypt egress", err)
					return nil, false
				}
			}
			updates["pool_egress"] = encrypted
		}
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

	// The key's AWS API type and region after the edit, to check its quota group.
	awsApiType, region := storedAwsApiType(&origin), origin.PoolRegion
	_, settingsSent := requestData["settings"]
	if settingsSent {
		settings, err := parseSupplierSettings(channelType, input.Settings, baseURL)
		if err != nil {
			common.ApiError(c, err)
			return nil, false
		}
		originSettings, err := parseSupplierSettings(origin.Type, origin.OtherSettings, baseURL)
		if err != nil {
			originSettings = supplierSettings{}
		}
		awsApiType = settingsAwsApiType(channelType, settings)
		if channelType == constant.ChannelTypeVertexAi {
			region = settings.VertexRegion
			updates["pool_region"] = region
		}
		if supplierCredentialKind(channelType, settings) != supplierCredentialKind(origin.Type, originSettings) {
			common.ApiError(c, errSupplierCredentialImmutable)
			return nil, false
		}
		encoded, err := sanitizeSupplierSettings(channelType, input.Settings, baseURL)
		if err != nil {
			common.ApiError(c, err)
			return nil, false
		}
		updates["settings"] = encoded
	}

	// The quota group the key is in after the edit must be one of its
	// supplier's and fit it; a group the key is already in is checked again
	// only when the settings change.
	_, groupSent := requestData["quota_group_id"]
	groupID := origin.QuotaGroupId
	if groupSent {
		groupID = 0
		if input.QuotaGroupId != nil {
			groupID = *input.QuotaGroupId
		}
		updates["quota_group_id"] = groupID
	}
	if groupID != 0 && (groupSent || settingsSent) {
		group, err := supplierInputQuotaGroup(&groupID, origin.SupplierId)
		if err != nil && (groupSent || !errors.Is(err, errQuotaGroupNotFound)) {
			quotaGroupError(c, "load", err)
			return nil, false
		}
		if group != nil {
			if reason := quotaGroupKeyMismatch(group, channelType, awsApiType, region); reason != "" {
				common.ApiError(c, quotaGroupMismatchError(0, reason))
				return nil, false
			}
		}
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
	BaseURL               string  `json:"base_url"`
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
	QuotaGroupId          int     `json:"quota_group_id"`
	QuotaGroupName        string  `json:"quota_group_name"`
	PoolRegion            string  `json:"pool_region"`
	// The upstream's own words (contract section 7, 12-07): StateDetail is
	// the failure behind the current cooling or dead state, LastError* the
	// latest failure, ModelBlocks the models paused on the key now. Empty
	// before deploy SQL 02e.
	StateDetail        string              `json:"state_detail"`
	LastErrorAt        *int64              `json:"last_error_at"`
	LastErrorSource    string              `json:"last_error_source"`
	LastErrorStatus    int64               `json:"last_error_status"`
	LastErrorMessage   string              `json:"last_error_message"`
	LastErrorRequestId string              `json:"last_error_request_id"`
	ModelBlocks        []keyModelBlockView `json:"model_blocks"`
	// HasEgress and EgressHost describe the key's own egress proxy: whether
	// it has one, and that proxy's scheme, host and port. The URL itself,
	// with its credentials, is never returned. A stored one that cannot be
	// read has HasEgress true and EgressHost empty.
	HasEgress  bool   `json:"has_egress"`
	EgressHost string `json:"egress_host"`
}

// keyModelBlockView is a model paused on a key; times are unix seconds.
type keyModelBlockView struct {
	Model   string `json:"model"`
	Since   *int64 `json:"since"`
	Until   int64  `json:"until"`
	Reason  string `json:"reason"`
	Status  int    `json:"status"`
	Message string `json:"message"`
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
	settings, err := parseSupplierSettings(channel.Type, channel.OtherSettings, "")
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
		BaseURL:    storedSupplierBaseURL(channel),
		AwsApiType: storedAwsApiType(channel),
		PoolStatus: model.PoolStatusOf(channel, stat),
		CreatedAt:  channel.CreatedTime,
		TPMLimit:   channel.DeclaredTPM,
		PoolRegion: channel.PoolRegion,
		HasEgress:  channel.PoolEgress != "",
		EgressHost: supplierEgressHost(channel),
	}
	view.ModelBlocks = make([]keyModelBlockView, 0)
	view.QuotaGroupId = channel.QuotaGroupId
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
		// The detail explains the gateway's state; a key New API shows
		// otherwise (removed, standby) does not carry it.
		if stat.StateDetail != nil && stat.State != nil && *stat.State == view.PoolStatus {
			view.StateDetail = *stat.StateDetail
		}
		view.LastErrorAt = unixOrNil(stat.LastErrorAt)
		view.LastErrorStatus = int64OrZero(stat.LastErrorStatus)
		if stat.LastErrorSource != nil {
			view.LastErrorSource = *stat.LastErrorSource
		}
		if stat.LastErrorMessage != nil {
			view.LastErrorMessage = *stat.LastErrorMessage
		}
		if stat.LastErrorRequestId != nil {
			view.LastErrorRequestId = *stat.LastErrorRequestId
		}
		if stat.ModelBlocks != nil {
			for _, block := range model.ActiveKeyModelBlocks(*stat.ModelBlocks, time.Unix(now, 0)) {
				view.ModelBlocks = append(view.ModelBlocks, keyModelBlockView{Model: block.Model, Since: unixOrNil(&block.Since),
					Until: block.Until.Unix(), Reason: block.Reason, Status: block.Status, Message: block.Message})
			}
		}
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
	groupIDs := make([]int, 0)
	for _, channel := range channels {
		if channel.QuotaGroupId > 0 && !slices.Contains(groupIDs, channel.QuotaGroupId) {
			groupIDs = append(groupIDs, channel.QuotaGroupId)
		}
	}
	groups, err := model.GetQuotaGroupsByIDs(groupIDs)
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
		view := newSupplierKeyView(channel, stat, now)
		if group, ok := groups[channel.QuotaGroupId]; ok && group.SupplierId == channel.SupplierId {
			view.QuotaGroupName = group.Name
		}
		views = append(views, view)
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

// summaryGroup is what the summary needs of a quota group.
type summaryGroup struct {
	DeclaredTPM  int64
	EffectiveTPM int64
	Enabled      bool
}

// groupKeySum adds up the counted keys of one quota group. A key without
// tpm_limit is bounded by the group alone (unbounded here).
type groupKeySum struct {
	declared, current                   int64
	unboundedDeclared, unboundedCurrent bool
}

// groupCapacity is what a group adds: Σ of its keys, capped by the group's
// own limit when it has one (a key bounded by the group alone takes the
// whole group limit).
func groupCapacity(groupLimit, keySum int64, unbounded bool) int64 {
	if groupLimit <= 0 {
		return keySum
	}
	if unbounded {
		return groupLimit
	}
	return min(groupLimit, keySum)
}

// buildSupplierSummary aggregates the views of every key of one supplier.
// Capacity counts enabled active keys only. A key in no quota group (or in a
// group not in groups) adds its own: declared tpm_limit, current
// capacityTPMCurrent, and keys_without_limit counts those with no
// tpm_limit. The keys of one enabled group add up once, per group:
// declared min(group declared_tpm, Σ tpm_limit), current min(group
// effective_tpm, Σ current) — or, before the gateway reports the group,
// min(group declared_tpm, Σ current); a group without declared_tpm adds Σ.
// A key of a group with declared_tpm is not without limit; a disabled
// group adds nothing. Last 24h counts keys created in the window, and keys
// that died (pool_status dead) with ended_at in the window, whose
// alive_seconds it averages.
func buildSupplierSummary(views []supplierKeyView, groups map[int]summaryGroup, targetTPM int64, now int64) supplierSummary {
	summary := supplierSummary{Keys: map[string]int64{}, TargetTPM: targetTPM}
	for _, bucket := range summaryKeyBuckets {
		summary.Keys[bucket] = 0
	}
	since := now - 24*60*60
	var aliveSum int64
	sums := map[int]*groupKeySum{}
	for _, view := range views {
		summary.Keys[summaryKeyBuckets[view.PoolStatus]]++
		if view.PoolStatus == model.PoolStatusActive && view.Status == common.ChannelStatusEnabled {
			group, grouped := groups[view.QuotaGroupId]
			switch {
			case view.QuotaGroupId == 0 || !grouped:
				summary.CapacityTPMDeclared += view.TPMLimit
				summary.CapacityTPMCurrent += view.capacityTPMCurrent()
				if view.TPMLimit == 0 {
					summary.KeysWithoutLimit++
				}
			case group.Enabled:
				sum := sums[view.QuotaGroupId]
				if sum == nil {
					sum = &groupKeySum{}
					sums[view.QuotaGroupId] = sum
				}
				sum.declared += view.TPMLimit
				sum.unboundedDeclared = sum.unboundedDeclared || view.TPMLimit == 0
				if view.EffectiveTPM > 0 || view.TPMLimit > 0 {
					sum.current += view.capacityTPMCurrent()
				} else {
					sum.unboundedCurrent = true
				}
				if view.TPMLimit == 0 && group.DeclaredTPM == 0 {
					summary.KeysWithoutLimit++
				}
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
	for id, sum := range sums {
		group := groups[id]
		summary.CapacityTPMDeclared += groupCapacity(group.DeclaredTPM, sum.declared, sum.unboundedDeclared)
		if group.EffectiveTPM > 0 {
			summary.CapacityTPMCurrent += groupCapacity(group.EffectiveTPM, sum.current, sum.unboundedCurrent)
		} else {
			summary.CapacityTPMCurrent += groupCapacity(group.DeclaredTPM, sum.current, false)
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
