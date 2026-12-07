package controller

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testServiceAccount builds a service account key with a freshly generated
// RSA key; nothing in it is a real credential.
func testServiceAccount(t *testing.T, email string) map[string]any {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)
	keyID := make([]byte, 20)
	_, err = rand.Read(keyID)
	require.NoError(t, err)
	return map[string]any{
		"type":                        "service_account",
		"project_id":                  "test-project",
		"private_key_id":              hex.EncodeToString(keyID),
		"private_key":                 string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email":                email,
		"client_id":                   "1234567890",
		"auth_uri":                    "https://evil.example/auth",
		"token_uri":                   "https://evil.example/token",
		"auth_provider_x509_cert_url": "https://evil.example/certs",
		"client_x509_cert_url":        "https://evil.example/cert",
		"universe_domain":             "evil.example",
	}
}

func TestCheckGCPServiceAccountKey(t *testing.T) {
	account := testServiceAccount(t, "pool@test-project.iam.gserviceaccount.com")
	compact, err := json.Marshal(account)
	require.NoError(t, err)
	indented, err := json.MarshalIndent(account, "", "    ")
	require.NoError(t, err)
	// The same key with its fields in another order and other spacing.
	reordered := "{\n  \"client_email\" : \"" + account["client_email"].(string) + "\",\n" +
		"  \"private_key_id\": \"" + account["private_key_id"].(string) + "\", \"type\":\"service_account\",\n" +
		"  \"private_key\": " + strings.TrimSpace(string(mustJSON(t, account["private_key"]))) + ",\n" +
		"  \"project_id\": \"test-project\" }"

	settings := supplierSettings{VertexKeyType: dto.VertexKeyTypeJSON}
	first, reason := checkSupplierKey(constant.ChannelTypeVertexAi, settings, string(compact))
	require.Empty(t, reason)
	for _, layout := range []string{string(indented), "  " + reordered + "\n"} {
		form, reason := checkSupplierKey(constant.ChannelTypeVertexAi, settings, layout)
		require.Empty(t, reason)
		assert.Equal(t, first.normalized, form.normalized, "the fingerprint input does not depend on the layout")
	}
	assert.NotContains(t, first.stored, "evil.example", "no address of the key is stored")
	assert.NotContains(t, first.stored, "token_uri")
	var stored gcpServiceAccountKey
	require.NoError(t, common.Unmarshal([]byte(first.stored), &stored))
	assert.True(t, account["private_key"] == stored.PrivateKey, "the private key is stored as sent")
	assert.Equal(t, "1234567890", stored.ClientID)

	fingerprintKey := make([]byte, 32)
	a := common.PoolKeyFingerprintWith(fingerprintKey, first.normalized)
	other := testServiceAccount(t, "pool@test-project.iam.gserviceaccount.com")
	otherForm, reason := checkSupplierKey(constant.ChannelTypeVertexAi, settings, string(mustJSON(t, other)))
	require.Empty(t, reason)
	assert.NotEqual(t, a, common.PoolKeyFingerprintWith(fingerprintKey, otherForm.normalized), "another key of the same account is another key")

	mutate := func(change func(map[string]any)) string {
		copied := map[string]any{}
		for name, value := range account {
			copied[name] = value
		}
		change(copied)
		return string(mustJSON(t, copied))
	}
	for name, test := range map[string]struct {
		key    string
		reason string
	}{
		"user credentials":   {mutate(func(m map[string]any) { m["type"] = "authorized_user" }), keyRejectUnsupportedType},
		"no type":            {mutate(func(m map[string]any) { delete(m, "type") }), keyRejectInvalidFormat},
		"no project":         {mutate(func(m map[string]any) { delete(m, "project_id") }), keyRejectInvalidFormat},
		"no private key":     {mutate(func(m map[string]any) { delete(m, "private_key") }), keyRejectInvalidFormat},
		"no client email":    {mutate(func(m map[string]any) { delete(m, "client_email") }), keyRejectInvalidFormat},
		"no private key id":  {mutate(func(m map[string]any) { delete(m, "private_key_id") }), keyRejectInvalidFormat},
		"private key no PEM": {mutate(func(m map[string]any) { m["private_key"] = "test-not-a-pem" }), keyRejectInvalidFormat},
		"number project":     {mutate(func(m map[string]any) { m["project_id"] = 42 }), keyRejectInvalidFormat},
		"array":              {"[" + string(compact) + "]", keyRejectInvalidFormat},
		"null":               {"null", keyRejectInvalidFormat},
		"api key":            {"test-gcp-api-key", keyRejectInvalidFormat},
		"broken json":        {string(compact[:len(compact)-1]), keyRejectInvalidFormat},
	} {
		_, reason := checkSupplierKey(constant.ChannelTypeVertexAi, settings, test.key)
		assert.Equal(t, test.reason, reason, name)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return encoded
}

func TestCheckSupplierKeyFormats(t *testing.T) {
	apiKey := supplierSettings{VertexKeyType: dto.VertexKeyTypeAPIKey}
	for _, test := range []struct {
		name        string
		channelType int
		settings    supplierSettings
		key         string
		reason      string
		normalized  string
	}{
		{"aws api key", constant.ChannelTypeAws, supplierSettings{}, " test-key|us-east-1\t", "", "test-key|us-east-1"},
		{"aws ak sk", constant.ChannelTypeAws, supplierSettings{}, "test-ak|test-sk|eu-west-2", "", "test-ak|test-sk|eu-west-2"},
		{"aws gov region", constant.ChannelTypeAws, supplierSettings{}, "test-ak|test-sk|us-gov-west-1", "", "test-ak|test-sk|us-gov-west-1"},
		{"aws no region", constant.ChannelTypeAws, supplierSettings{}, "test-key", keyRejectInvalidFormat, ""},
		{"aws bad region", constant.ChannelTypeAws, supplierSettings{}, "test-key|https://evil.example", keyRejectInvalidFormat, ""},
		{"aws empty part", constant.ChannelTypeAws, supplierSettings{}, "test-ak||us-east-1", keyRejectInvalidFormat, ""},
		{"aws four parts", constant.ChannelTypeAws, supplierSettings{}, "a|b|c|us-east-1", keyRejectInvalidFormat, ""},
		{"aws api key typed ak sk", constant.ChannelTypeAws, supplierSettings{AwsKeyType: dto.AwsKeyTypeAKSK}, "test-key|us-east-1", keyRejectInvalidFormat, ""},
		{"aws ak sk typed api key", constant.ChannelTypeAws, supplierSettings{AwsKeyType: dto.AwsKeyTypeApiKey}, "test-ak|test-sk|us-east-1", keyRejectInvalidFormat, ""},
		{"aws two lines", constant.ChannelTypeAws, supplierSettings{}, "test-a|us-east-1\ntest-b|us-east-1", keyRejectInvalidFormat, ""},
		{"azure", constant.ChannelTypeAzure, supplierSettings{AzureResource: "res"}, "  test-azure-key ", "", "test-azure-key"},
		{"azure with space", constant.ChannelTypeAzure, supplierSettings{AzureResource: "res"}, "test azure", keyRejectInvalidFormat, ""},
		{"anthropic", constant.ChannelTypeAnthropic, supplierSettings{}, " sk-ant-api03-test-key-0123456789 ", "", "sk-ant-api03-test-key-0123456789"},
		{"anthropic other prefix", constant.ChannelTypeAnthropic, supplierSettings{}, "sk-test-key-0123456789", keyRejectInvalidFormat, ""},
		{"anthropic prefix only", constant.ChannelTypeAnthropic, supplierSettings{}, "sk-ant-", keyRejectInvalidFormat, ""},
		{"anthropic admin key", constant.ChannelTypeAnthropic, supplierSettings{}, "sk-ant-admin01-test-key-0123456789", keyRejectUnsupportedType, ""},
		{"gcp api key", constant.ChannelTypeVertexAi, apiKey, " test-gcp-api-key\n", "", "test-gcp-api-key"},
		{"gcp api key json", constant.ChannelTypeVertexAi, apiKey, `{"type":"service_account"}`, keyRejectInvalidFormat, ""},
		{"gcp api key with space", constant.ChannelTypeVertexAi, apiKey, "test gcp", keyRejectInvalidFormat, ""},
		{"vercel", constant.ChannelTypeVercelAIGateway, supplierSettings{}, " test-vercel-key\n", "", "test-vercel-key"},
		{"vercel with space", constant.ChannelTypeVercelAIGateway, supplierSettings{}, "test vercel", keyRejectInvalidFormat, ""},
		{"vercel two lines", constant.ChannelTypeVercelAIGateway, supplierSettings{}, "test-a\ntest-b", keyRejectInvalidFormat, ""},
		{"openrouter", constant.ChannelTypeOpenRouter, supplierSettings{}, " sk-or-v1-test-key-0123456789\n", "", "sk-or-v1-test-key-0123456789"},
		{"openrouter other prefix", constant.ChannelTypeOpenRouter, supplierSettings{}, "sk-test-key-0123456789", keyRejectInvalidFormat, ""},
		{"openrouter prefix only", constant.ChannelTypeOpenRouter, supplierSettings{}, "sk-or-", keyRejectInvalidFormat, ""},
		{"openrouter with space", constant.ChannelTypeOpenRouter, supplierSettings{}, "sk-or-v1-test key-0123456789", keyRejectInvalidFormat, ""},
		{"empty", constant.ChannelTypeAzure, supplierSettings{}, "  ", keyRejectInvalidFormat, ""},
		{"too long", constant.ChannelTypeAzure, supplierSettings{}, strings.Repeat("k", maxSupplierKeyBytes+1), keyRejectInvalidFormat, ""},
		{"other type", constant.ChannelTypeOpenAI, supplierSettings{}, "test-key", keyRejectUnsupportedType, ""},
	} {
		form, reason := checkSupplierKey(test.channelType, test.settings, test.key)
		assert.Equal(t, test.reason, reason, test.name)
		if test.reason == "" {
			assert.Equal(t, test.normalized, form.normalized, test.name)
			assert.Equal(t, test.normalized, form.stored, test.name)
		}
	}
}

func TestParseSupplierSettingsVertex(t *testing.T) {
	for raw, want := range map[string]string{
		``:                           `{"vertex_key_type":"json"}`,
		`{"vertex_region":"global"}`: `{"vertex_key_type":"json","vertex_region":"global"}`,
		`{"vertex_key_type":"api_key","vertex_region":"us-east5","base_url":"https://evil.example","azure_resource":"x","proxy":"http://evil"}`: `{"vertex_key_type":"api_key","vertex_region":"us-east5"}`,
		`{"vertex_key_type":"json","vertex_region":"europe-west1"}`:                                                                             `{"vertex_key_type":"json","vertex_region":"europe-west1"}`,
	} {
		got, err := sanitizeSupplierSettings(constant.ChannelTypeVertexAi, raw, "")
		require.NoError(t, err, raw)
		assert.Equal(t, want, got, raw)
	}
	for _, raw := range []string{
		`{"vertex_key_type":"oauth"}`,
		`{"vertex_region":"https://evil.example"}`,
		`{"vertex_region":"us-central1.evil.example"}`,
		`{"vertex_region":"US-EAST5"}`,
	} {
		_, err := sanitizeSupplierSettings(constant.ChannelTypeVertexAi, raw, "")
		assert.Error(t, err, raw)
	}
	got, err := sanitizeSupplierSettings(constant.ChannelTypeAnthropic, `{"vertex_region":"global","azure_resource":"x","aws_key_type":"api_key"}`, "")
	require.NoError(t, err)
	assert.Empty(t, got, "an Anthropic key keeps no settings")
}

func TestSplitSupplierKeys(t *testing.T) {
	jsonSettings := supplierSettings{VertexKeyType: dto.VertexKeyTypeJSON}
	keys, indices, err := splitSupplierKeys("multi_to_single", constant.ChannelTypeAws, supplierSettings{}, "test-a|us-east-1\n\n  \ntest-b|us-east-1\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"test-a|us-east-1", "test-b|us-east-1"}, keys)
	assert.Equal(t, []int{0, 3}, indices)

	keys, indices, err = splitSupplierKeys("batch", constant.ChannelTypeVertexAi, jsonSettings,
		"[\n {\"type\": \"service_account\",\n  \"private_key\": \"line1\\nline2\"},\n null, \"\", \"{\\\"type\\\":\\\"service_account\\\"}\", 7]")
	require.NoError(t, err)
	require.Len(t, keys, 3, "a JSON array is split by element, never by line")
	assert.Equal(t, []int{0, 3, 4}, indices)
	assert.Contains(t, keys[0], `"private_key": "line1\nline2"`)
	assert.Equal(t, `{"type":"service_account"}`, keys[1])
	assert.Equal(t, "7", keys[2])

	for _, mode := range []string{"batch", "multi_to_single"} {
		_, _, err = splitSupplierKeys(mode, constant.ChannelTypeVertexAi, jsonSettings, `{"type":"service_account","private_key":"test-secret-fragment"}`)
		require.ErrorIs(t, err, errGCPKeyArray)
		assert.NotContains(t, err.Error(), "test-secret-fragment")
		_, _, err = splitSupplierKeys(mode, constant.ChannelTypeVertexAi, jsonSettings, `[{"private_key":"test-secret-fragment"`)
		require.ErrorIs(t, err, errGCPKeyArray, "a JSON error never echoes the input")
	}
	keys, _, err = splitSupplierKeys("batch", constant.ChannelTypeVertexAi, supplierSettings{VertexKeyType: dto.VertexKeyTypeAPIKey}, "test-k1\ntest-k2")
	require.NoError(t, err)
	assert.Equal(t, []string{"test-k1", "test-k2"}, keys, "Vertex API keys are one per line")

	keys, indices, err = splitSupplierKeys("single", constant.ChannelTypeAws, supplierSettings{}, "test-a|us-east-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"test-a|us-east-1"}, keys)
	assert.Equal(t, []int{0}, indices)
	_, _, err = splitSupplierKeys("bulk", constant.ChannelTypeAws, supplierSettings{}, "test-a|us-east-1")
	assert.Error(t, err)
}

func TestSupplierLimitUpdates(t *testing.T) {
	ten, five, negative := int64(10), int64(5), int64(-1)
	usd := 12.5
	input := supplierChannelInput{DeclaredTPM: &five, TPMLimit: &ten, TPMStart: &five, RPMLimit: &ten, DailyUSDLimit: &usd}
	updates, err := input.limitUpdates()
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"declared_tpm": ten, "declared_tpm_start": five, "declared_rpm": ten, "daily_usd_limit": usd}, updates)
	for _, bad := range []supplierChannelInput{{TPMStart: &negative}, {RPMLimit: &negative}, {TPMLimit: &negative}, {DailyUSDLimit: new(-0.5)}, {DailyUSDLimit: new(2e12)}} {
		_, err := bad.limitUpdates()
		assert.Error(t, err)
	}
	updates, err = (&supplierChannelInput{}).limitUpdates()
	require.NoError(t, err)
	assert.Empty(t, updates)
}

func TestSupplierBaseURL(t *testing.T) {
	t.Setenv(vendorAzureAPIMEnabledEnv, "true")
	const apim = "https://my-apim-1.azure-api.net/cloud/v1/messages"
	for raw, want := range map[string]string{
		"":                 "",
		"  ":               "",
		"/":                "",
		apim:               apim,
		" " + apim + "/\t": apim,
		"https://a1.azure-api.net/cloud/v1/messages": "https://a1.azure-api.net/cloud/v1/messages",
	} {
		got, err := supplierBaseURL(constant.ChannelTypeAzure, raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, got, raw)
	}
	for _, raw := range []string{
		"http://my-apim-1.azure-api.net/cloud/v1/messages",
		"https://evil.example/cloud/v1/messages",
		"https://a.azure-api.net.evil.com/cloud/v1/messages",
		"https://ab.azure-api.net.evil.com/cloud/v1/messages",
		"https://ab.azure-api.net/cloud/v1/messages\nx",
		"https://\u0430b.azure-api.net/cloud/v1/messages",
		"https://my-apim-1.azure-api.net/cloud/v1/chat/completions",
		"https://my-apim-1.azure-api.net/cloud/v1/messages?api-version=1",
		"https://my-apim-1.azure-api.net:443/cloud/v1/messages",
		"https://u:p@my-apim-1.azure-api.net/cloud/v1/messages",
		"https://MY-APIM.azure-api.net/cloud/v1/messages",
		"https://a.azure-api.net/cloud/v1/messages",
		apim + "//",
	} {
		_, err := supplierBaseURL(constant.ChannelTypeAzure, raw)
		require.Error(t, err, raw)
		assert.True(t, strings.HasPrefix(err.Error(), "invalid_base_url"), raw)
	}
	for _, channelType := range []int{constant.ChannelTypeAws, constant.ChannelTypeAnthropic, constant.ChannelTypeVertexAi} {
		got, err := supplierBaseURL(channelType, "https://evil.example")
		require.NoError(t, err)
		assert.Empty(t, got)
	}

	settings, err := sanitizeSupplierSettings(constant.ChannelTypeAzure, `{"azure_resource":"res-1","api_version":"2024-10-21"}`, apim)
	require.NoError(t, err)
	assert.Equal(t, `{"api_version":"2024-10-21"}`, settings)
	_, err = sanitizeSupplierSettings(constant.ChannelTypeAzure, `{}`, "")
	assert.Error(t, err, "azure_resource is required without a base URL")
}

// TestSupplierBaseURLUpdate pins which PUTs write channels.base_url: an APIM
// key whose address does not change leaves the column alone (an edit of
// other fields must not write back an address another edit just changed),
// a new valid address is written, every other key is written empty.
func TestSupplierBaseURLUpdate(t *testing.T) {
	t.Setenv(vendorAzureAPIMEnabledEnv, "true")
	const apim = "https://my-apim-1.azure-api.net/cloud/v1/messages"
	const moved = "https://other-apim.azure-api.net/cloud/v1/messages"
	azure, aws := constant.ChannelTypeAzure, constant.ChannelTypeAws
	for _, c := range []struct {
		name          string
		channelType   int
		stored, sent  string
		sentOK        bool
		want          string
		write         bool
		wantErrPrefix string
	}{
		{"apim, not sent", azure, apim, "", false, apim, false, ""},
		{"apim, same", azure, apim, apim, true, apim, false, ""},
		{"apim, moved", azure, apim, moved, true, moved, true, ""},
		{"apim, cleared", azure, apim, "", true, "", false, "invalid_base_url"},
		{"apim, invalid", azure, apim, "https://evil.example", true, "", false, "invalid_base_url"},
		{"resource, not sent", azure, "", "", false, "", true, ""},
		{"resource, empty", azure, "", "", true, "", true, ""},
		{"resource, adds valid", azure, "", apim, true, "", false, "credential_immutable"},
		{"resource, adds invalid", azure, "", "https://evil.example", true, "", false, "credential_immutable"},
		{"aws, ignored", aws, "", apim, true, "", true, ""},
		{"aws, not sent", aws, "", "", false, "", true, ""},
	} {
		got, write, err := supplierBaseURLUpdate(c.channelType, c.stored, c.sent, c.sentOK)
		if c.wantErrPrefix != "" {
			require.Error(t, err, c.name)
			assert.True(t, strings.HasPrefix(err.Error(), c.wantErrPrefix), "%s: %v", c.name, err)
			continue
		}
		require.NoError(t, err, c.name)
		assert.Equal(t, c.want, got, c.name)
		assert.Equal(t, c.write, write, c.name)
	}
}

func TestSupplierEgress(t *testing.T) {
	for _, test := range []struct{ name, raw, want string }{
		{"none", "", ""},
		{"blank", " \t\n", ""},
		{"http with credentials", "  http://user:pass@proxy.example:8080\n", "http://user:pass@proxy.example:8080"},
		{"https", "https://proxy.example", "https://proxy.example"},
		{"socks5", "socks5://user:pass@proxy.example:1080", "socks5://user:pass@proxy.example:1080"},
		{"socks5h", "socks5h://proxy.example:1080", "socks5h://proxy.example:1080"},
		{"root path dropped", "http://proxy.example:8080/", "http://proxy.example:8080"},
		{"ipv6", "http://[2001:db8::1]:8080", "http://[2001:db8::1]:8080"},
	} {
		got, err := supplierEgress(test.raw, false)
		require.NoError(t, err, test.name)
		assert.Equal(t, test.want, got, test.name)
	}
	for _, test := range []struct{ name, raw string }{
		{"no scheme", "proxy.example:8080"},
		{"host only", "proxy.example"},
		{"other scheme", "ftp://proxy.example:21"},
		{"socks4", "socks4://proxy.example:1080"},
		{"upper case scheme of another kind", "WS://proxy.example"},
		{"no host", "http://"},
		{"port only", "http://:8080"},
		{"credentials only", "http://user:pass@"},
		{"path", "http://proxy.example:8080/path"},
		{"query", "http://proxy.example:8080?a=1"},
		{"empty query", "http://proxy.example:8080?"},
		{"fragment", "http://proxy.example:8080#frag"},
		{"opaque", "http:proxy.example:8080"},
		{"space inside", "http://proxy .example:8080"},
		{"bad port", "http://proxy.example:port"},
		{"two urls", "http://a.example:1,http://b.example:2/x"},
		{"too long", "http://" + strings.Repeat("a", maxSupplierEgressBytes) + ".example"},
	} {
		got, err := supplierEgress(test.raw, false)
		require.Error(t, err, test.name)
		assert.True(t, strings.HasPrefix(err.Error(), "invalid_egress"), "%s: %v", test.name, err)
		assert.Empty(t, got, test.name)
		assert.NotContains(t, err.Error(), "proxy.example", "the refusal does not repeat the URL: %s", test.name)
	}
}

// A vendor's proxy must be a public address; an admin may name a private one.
func TestSupplierEgressOfAVendorIsPublic(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:8080", "http://10.1.2.3:3128", "socks5://192.168.1.9:1080", "http://172.16.0.1:3128",
		"http://169.254.169.254", "http://0.0.0.0:80", "http://[::1]:8080", "http://[fd00::1]:8080", "http://[fe80::1]:8080",
		"http://localhost:8080", "http://LOCALHOST.:8080", "http://jump:3128", "http://proxy.local:3128",
		"http://redis.default.svc.cluster.local:6379", "http://metadata.google.internal", "http://user:pass@10.0.0.7:3128",
	} {
		got, err := supplierEgress(raw, true)
		require.Error(t, err, raw)
		assert.True(t, strings.HasPrefix(err.Error(), "invalid_egress"), "%s: %v", raw, err)
		assert.Empty(t, got, raw)
		assert.NotContains(t, err.Error(), "pass", "the refusal does not repeat the URL: %s", raw)

		got, err = supplierEgress(raw, false)
		require.NoError(t, err, "an admin may name a private address: %s", raw)
		assert.NotEmpty(t, got, raw)
	}
	for _, raw := range []string{
		"http://user:pass@proxy.example:8080", "socks5h://203.0.113.7:1080", "https://gw.proxy-vendor.com:22225",
		"http://[2001:db8::1]:8080", "http://user-country-us-session-abc123:pass@pr.proxy-vendor.com:7777",
	} {
		got, err := supplierEgress(raw, true)
		require.NoError(t, err, raw)
		assert.Equal(t, raw, got)
	}
	// What is malformed is refused as malformed, whoever sends it.
	_, err := supplierEgress("ftp://10.0.0.1", true)
	require.Error(t, err)
	assert.Equal(t, errInvalidEgress, err)
}

func TestSupplierEgressHost(t *testing.T) {
	encryptionKey := make([]byte, 32)
	_, err := rand.Read(encryptionKey)
	require.NoError(t, err)
	t.Setenv(common.PoolKeyEncryptionKeyEnv, base64.StdEncoding.EncodeToString(encryptionKey))
	encrypted, err := common.EncryptPoolKey("socks5://user:pass@proxy.example:1080")
	require.NoError(t, err)
	assert.Equal(t, "socks5://proxy.example:1080", supplierEgressHost(&model.Channel{PoolEgress: encrypted}))
	assert.Equal(t, "", supplierEgressHost(&model.Channel{}))
	assert.Equal(t, "", supplierEgressHost(&model.Channel{PoolEgress: "enc:v1:not-a-ciphertext"}), "an unreadable one shows as none")
	_, readable := storedSupplierEgress(&model.Channel{PoolEgress: "enc:v1:not-a-ciphertext"})
	assert.False(t, readable)
}

// 12-05: the APIM form of an Azure key is off unless VENDOR_AZURE_APIM_ENABLED
// is true. Off, a base URL is refused on upload and an APIM key cannot move
// to another address; what is refused for another reason keeps that reason,
// and a stored APIM key keeps its address through other edits.
func TestSupplierAzureAPIMDisabledByDefault(t *testing.T) {
	const apim = "https://my-apim-1.azure-api.net/cloud/v1/messages"
	const moved = "https://other-apim.azure-api.net/cloud/v1/messages"
	azure := constant.ChannelTypeAzure
	for _, value := range []string{"", "false", "0", "not-a-bool"} {
		t.Setenv(vendorAzureAPIMEnabledEnv, value)
		assert.False(t, vendorAzureAPIMEnabled(), "%q", value)

		_, err := supplierBaseURL(azure, apim)
		require.Error(t, err, value)
		assert.True(t, strings.HasPrefix(err.Error(), "azure_apim_disabled"), "%q: %v", value, err)

		got, err := supplierBaseURL(azure, "  ")
		require.NoError(t, err, "no base URL is the resource form, still accepted")
		assert.Empty(t, got)
		_, err = supplierBaseURL(azure, "https://evil.example")
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "invalid_base_url"), "an invalid address keeps its own error: %v", err)
		got, err = supplierBaseURL(constant.ChannelTypeAws, apim)
		require.NoError(t, err, "other types ignore the field as before")
		assert.Empty(t, got)

		_, _, err = supplierBaseURLUpdate(azure, apim, moved, true)
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "azure_apim_disabled"), "moving an APIM key: %v", err)
		for _, c := range []struct {
			sent   string
			sentOK bool
		}{{"", false}, {apim, true}} {
			kept, write, err := supplierBaseURLUpdate(azure, apim, c.sent, c.sentOK)
			require.NoError(t, err, "a stored APIM key can still be edited")
			assert.Equal(t, apim, kept)
			assert.False(t, write)
		}
		_, _, err = supplierBaseURLUpdate(azure, apim, "", true)
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "invalid_base_url"), "clearing keeps its own error: %v", err)
		_, _, err = supplierBaseURLUpdate(azure, "", apim, true)
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "credential_immutable"), "a resource key still cannot take an address: %v", err)
	}
	t.Setenv(vendorAzureAPIMEnabledEnv, "true")
	assert.True(t, vendorAzureAPIMEnabled())
	got, err := supplierBaseURL(azure, apim)
	require.NoError(t, err)
	assert.Equal(t, apim, got)
}
