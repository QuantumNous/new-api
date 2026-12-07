package controller

import (
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// Cloud types and key formats of supplier channels. A supplier key is
// checked here, one key at a time; a key that fails is rejected with one of
// the reasons below and the rest of the request goes on. No message or
// reason ever carries any part of a key.

// Cloud types of supplier channels, as the gateway and pool_model_map name them.
const (
	poolCloudAWS        = model.PoolCloudAWS
	poolCloudAzure      = model.PoolCloudAzure
	poolCloudGCP        = model.PoolCloudGCP
	poolCloudAnthropic  = model.PoolCloudAnthropic
	poolCloudVercel     = model.PoolCloudVercel
	poolCloudOpenRouter = model.PoolCloudOpenRouter
)

func poolCloudType(channelType int) string {
	return model.PoolCloudType(channelType)
}

func validPoolCloudType(cloudType string) bool {
	switch cloudType {
	case poolCloudAWS, poolCloudAzure, poolCloudGCP, poolCloudAnthropic, poolCloudVercel, poolCloudOpenRouter:
		return true
	default:
		return false
	}
}

// Rejection reasons of one key in an upload.
const (
	keyRejectInvalidFormat         = "invalid_format"
	keyRejectUnsupportedType       = "unsupported_type"
	keyRejectCredentialUnavailable = "credential_unavailable"
)

// vendorAllowedChannelTypesEnv lists, comma separated, the channel types a
// supplier channel may have; unset means AWS, Azure, GCP Vertex and
// Anthropic.
//
// Vercel AI Gateway (1001) is understood but held back (12-04): it is not in
// the default list, nor in the deployed one, so nobody, admin or vendor, can
// add a key of that type until the gateway takes them
// (pool_store.vercel_enabled). To open it, add 1001 to this variable in both
// Deployments and to VENDOR_OFFERED_CHANNEL_TYPES of the web app.
//
// OpenRouter (20) is not in the default list either (12-07): OpenRouter is an
// aggregator, and the owner of the account decides in its dashboard where a
// request may go, so a vendor's key of it is not accepted. A key of an
// internal supplier (our own account) is always accepted, whatever this
// variable says (internalChannelTypes). To open it to vendors, add 20 here
// and set pool_store.openrouter_vendor_enabled in the gateway.
const vendorAllowedChannelTypesEnv = "VENDOR_ALLOWED_CHANNEL_TYPES"

var defaultVendorChannelTypes = []int{constant.ChannelTypeAws, constant.ChannelTypeAzure, constant.ChannelTypeVertexAi, constant.ChannelTypeAnthropic}

// vendorMaxKeysPerRequestEnv caps the keys of one upload; a request with more
// is refused as a whole.
const (
	vendorMaxKeysPerRequestEnv     = "VENDOR_MAX_KEYS_PER_REQUEST"
	defaultVendorMaxKeysPerRequest = 500
)

func vendorMaxKeysPerRequest() int {
	if value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(vendorMaxKeysPerRequestEnv))); err == nil && value > 0 {
		return value
	}
	return defaultVendorMaxKeysPerRequest
}

// Size limits of one key: a service account JSON, or any other key.
const (
	maxGCPServiceAccountKeyBytes = 16 << 10
	maxSupplierKeyBytes          = 4 << 10
)

var (
	awsRegionPattern    = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)
	vertexRegionPattern = regexp.MustCompile(`^(global|[a-z]+-[a-z]+[0-9]+)$`)
)

const anthropicKeyPrefix = "sk-ant-"

// openRouterKeyPrefix starts every OpenRouter API key.
const openRouterKeyPrefix = "sk-or-"

// anthropicAdminKeyPrefix marks an Anthropic admin key, which cannot call
// the model API.
const anthropicAdminKeyPrefix = "sk-ant-admin"

var errGCPKeyArray = errors.New("a batch of GCP service account keys must be a JSON array of key objects")

// splitSupplierKeys splits the key field of an upload into one entry per key
// with its input index. batch and multi_to_single both make one channel per
// key: GCP service account keys are a JSON array, others one per line.
// Empty entries are skipped.
func splitSupplierKeys(mode string, channelType int, settings supplierSettings, raw string) ([]string, []int, error) {
	switch mode {
	case "single":
		if strings.TrimSpace(raw) == "" {
			return nil, nil, nil
		}
		return []string{raw}, []int{0}, nil
	case "batch", "multi_to_single":
	default:
		return nil, nil, common.NewMessage("Unsupported add mode")
	}
	keys := make([]string, 0)
	indices := make([]int, 0)
	if channelType == constant.ChannelTypeVertexAi && settings.VertexKeyType != dto.VertexKeyTypeAPIKey {
		var entries []json.RawMessage
		if strings.TrimSpace(raw) == "" {
			return nil, nil, nil
		}
		if err := common.Unmarshal([]byte(raw), &entries); err != nil {
			return nil, nil, errGCPKeyArray
		}
		for i, entry := range entries {
			key := strings.TrimSpace(string(entry))
			if strings.HasPrefix(key, `"`) {
				var text string
				if common.Unmarshal(entry, &text) != nil {
					return nil, nil, errGCPKeyArray
				}
				key = strings.TrimSpace(text)
			}
			if key == "" || key == "null" {
				continue
			}
			keys = append(keys, key)
			indices = append(indices, i)
		}
		return keys, indices, nil
	}
	for i, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		keys = append(keys, line)
		indices = append(indices, i)
	}
	return keys, indices, nil
}

// supplierKeyForm is a checked key: the value to store and the normalized
// value its fingerprint is taken from.
type supplierKeyForm struct {
	stored     string
	normalized string
}

func hasSpace(value string) bool {
	return strings.ContainsFunc(value, unicode.IsSpace)
}

// checkSupplierKey checks one key against the channel type and settings. It
// returns the key form, or the rejection reason.
func checkSupplierKey(channelType int, settings supplierSettings, key string) (supplierKeyForm, string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return supplierKeyForm{}, keyRejectInvalidFormat
	}
	if channelType == constant.ChannelTypeVertexAi && settings.VertexKeyType != dto.VertexKeyTypeAPIKey {
		return checkGCPServiceAccountKey(key)
	}
	if len(key) > maxSupplierKeyBytes || hasSpace(key) {
		return supplierKeyForm{}, keyRejectInvalidFormat
	}
	switch channelType {
	case constant.ChannelTypeAws:
		if !validAWSKey(key, settings.AwsKeyType) {
			return supplierKeyForm{}, keyRejectInvalidFormat
		}
	case constant.ChannelTypeAnthropic:
		if strings.HasPrefix(key, anthropicAdminKeyPrefix) {
			return supplierKeyForm{}, keyRejectUnsupportedType
		}
		if !strings.HasPrefix(key, anthropicKeyPrefix) || len(key) <= len(anthropicKeyPrefix)+8 {
			return supplierKeyForm{}, keyRejectInvalidFormat
		}
	case constant.ChannelTypeVertexAi:
		// A Vertex API key; a JSON value means the key type is wrong.
		if strings.HasPrefix(key, "{") || strings.HasPrefix(key, "[") {
			return supplierKeyForm{}, keyRejectInvalidFormat
		}
	case constant.ChannelTypeAzure:
	case constant.ChannelTypeVercelAIGateway:
		// One token without spaces (checked above); no prefix is required.
	case constant.ChannelTypeOpenRouter:
		if !strings.HasPrefix(key, openRouterKeyPrefix) || len(key) <= len(openRouterKeyPrefix)+8 {
			return supplierKeyForm{}, keyRejectInvalidFormat
		}
	default:
		return supplierKeyForm{}, keyRejectUnsupportedType
	}
	return supplierKeyForm{stored: key, normalized: key}, ""
}

// validAWSKey checks apikey|region or ak|sk|region; the key type, when set,
// picks one.
func validAWSKey(key string, keyType dto.AwsKeyType) bool {
	parts := strings.Split(key, "|")
	switch keyType {
	case dto.AwsKeyTypeApiKey:
		if len(parts) != 2 {
			return false
		}
	case dto.AwsKeyTypeAKSK:
		if len(parts) != 3 {
			return false
		}
	default:
		if len(parts) != 2 && len(parts) != 3 {
			return false
		}
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
	}
	return awsRegionPattern.MatchString(parts[len(parts)-1])
}

// gcpServiceAccountKey is what a supplier channel keeps of a service account
// JSON key. Fields with addresses (token_uri, auth_uri, the certificate URLs,
// universe_domain) are dropped: the gateway uses Google's own endpoints.
type gcpServiceAccountKey struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
	ClientID     string `json:"client_id,omitempty"`
}

const gcpServiceAccountType = "service_account"

// checkGCPServiceAccountKey checks a service account JSON key. Its
// fingerprint is taken from client_email and private_key_id, so the same key
// laid out differently has the same fingerprint.
func checkGCPServiceAccountKey(key string) (supplierKeyForm, string) {
	if len(key) > maxGCPServiceAccountKeyBytes || !strings.HasPrefix(key, "{") {
		return supplierKeyForm{}, keyRejectInvalidFormat
	}
	var fields map[string]any
	if common.Unmarshal([]byte(key), &fields) != nil || fields == nil {
		return supplierKeyForm{}, keyRejectInvalidFormat
	}
	text := func(name string) (string, bool) {
		value, ok := fields[name].(string)
		value = strings.TrimSpace(value)
		return value, ok && value != ""
	}
	keyType, ok := text("type")
	if !ok {
		return supplierKeyForm{}, keyRejectInvalidFormat
	}
	if keyType != gcpServiceAccountType {
		return supplierKeyForm{}, keyRejectUnsupportedType
	}
	account := gcpServiceAccountKey{Type: keyType}
	for name, target := range map[string]*string{
		"project_id":     &account.ProjectID,
		"private_key_id": &account.PrivateKeyID,
		"private_key":    &account.PrivateKey,
		"client_email":   &account.ClientEmail,
	} {
		value, ok := text(name)
		if !ok {
			return supplierKeyForm{}, keyRejectInvalidFormat
		}
		*target = value
	}
	if clientID, ok := text("client_id"); ok {
		account.ClientID = clientID
	}
	// The private key is kept exactly as sent, trailing newline included.
	account.PrivateKey = fields["private_key"].(string)
	if !strings.Contains(account.ClientEmail, "@") || hasSpace(account.ClientEmail) || hasSpace(account.PrivateKeyID) {
		return supplierKeyForm{}, keyRejectInvalidFormat
	}
	if block, _ := pem.Decode([]byte(account.PrivateKey)); block == nil || !strings.Contains(block.Type, "PRIVATE KEY") {
		return supplierKeyForm{}, keyRejectInvalidFormat
	}
	stored, err := common.Marshal(account)
	if err != nil {
		return supplierKeyForm{}, keyRejectInvalidFormat
	}
	return supplierKeyForm{stored: string(stored), normalized: account.ClientEmail + "\x00" + account.PrivateKeyID}, ""
}

// supplierCredentialKind names what, besides the key itself, decides which
// credential a channel holds: the type, the key format (aws_key_type,
// vertex_key_type) and the Azure resource the key belongs to. A change of it
// is a change of credential, which a listed key does not allow. How the
// gateway calls the cloud (aws_api_type, vertex_region, api_version) is not
// part of it.
func supplierCredentialKind(channelType int, settings supplierSettings) string {
	kind := strconv.Itoa(channelType)
	switch channelType {
	case constant.ChannelTypeAws:
		kind += "/" + string(settings.AwsKeyType)
	case constant.ChannelTypeAzure:
		kind += "/" + settings.AzureResource
	case constant.ChannelTypeVertexAi:
		kind += "/" + string(settings.VertexKeyType)
	}
	return kind
}

// encryptSupplierKeyForm fingerprints and encrypts a checked key.
func encryptSupplierKeyForm(form supplierKeyForm) (encrypted string, fingerprint string, err error) {
	fingerprint, err = common.PoolKeyFingerprint(form.normalized)
	if err != nil {
		return "", "", err
	}
	encrypted, err = common.EncryptPoolKey(form.stored)
	if err != nil {
		return "", "", err
	}
	return encrypted, fingerprint, nil
}

// checkSupplierKeySecrets refuses to store supplier keys until both the
// encryption key and the fingerprint key are configured.
func checkSupplierKeySecrets() error {
	if _, err := common.PoolKeyEncryptionKey(); err != nil {
		return err
	}
	_, err := common.PoolKeyFingerprintKey()
	return err
}
