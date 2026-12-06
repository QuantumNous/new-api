package router

import (
	"maps"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 12-03 (docs/vendor-pool-pg-contract.md, "变更记录"): an Azure key may carry
// the base URL of its Azure API Management endpoint instead of
// azure_resource; the address may move to another APIM address, but an APIM
// key never turns into a resource key or back.

const apimBaseURL = "https://my-apim-1.azure-api.net/cloud/v1/messages"

func azureKey(key string, fields map[string]any) map[string]any {
	channel := map[string]any{"type": constant.ChannelTypeAzure, "key": key, "models": "gpt-z"}
	for name, value := range fields {
		channel[name] = value
	}
	return channel
}

func storedBaseURL(t *testing.T, id int) string {
	t.Helper()
	stored := loadChannel(t, id)
	if stored.BaseURL == nil {
		return ""
	}
	return *stored.BaseURL
}

func assertInvalidBaseURL(t *testing.T, response vendorResponse, what string) {
	t.Helper()
	assert.False(t, response.Success, what)
	assert.True(t, strings.HasPrefix(response.Message, "invalid_base_url"), "%s: %s", what, response.Message)
}

func TestVendorAzureBaseURL(t *testing.T) {
	f := setupVendorChannelTest(t)
	t.Setenv("VENDOR_AZURE_APIM_ENABLED", "true")

	t.Run("an Azure key with an APIM base URL needs no azure_resource and drops one sent", func(t *testing.T) {
		id := f.uploadOne(t, f.vendorAToken, azureKey("test-key-apim-1", map[string]any{"base_url": apimBaseURL,
			"settings": `{"api_version":"2024-10-21"}`}))
		assert.Equal(t, apimBaseURL, storedBaseURL(t, id))
		assert.Equal(t, `{"api_version":"2024-10-21"}`, loadChannel(t, id).OtherSettings)

		id = f.uploadOne(t, f.vendorAToken, azureKey("test-key-apim-2", map[string]any{"base_url": apimBaseURL,
			"settings": `{"azure_resource":"res-dropped"}`}))
		assert.Equal(t, apimBaseURL, storedBaseURL(t, id))
		assert.Empty(t, loadChannel(t, id).OtherSettings, "azure_resource is dropped")
		assert.NotContains(t, loadChannel(t, id).OtherSettings, "azure_resource")

		id = f.uploadOne(t, f.vendorAToken, azureKey("test-key-apim-3", map[string]any{"base_url": apimBaseURL,
			"settings": `{"azure_resource":"https://not-a-resource"}`}))
		assert.Equal(t, apimBaseURL, storedBaseURL(t, id), "an invalid azure_resource is dropped, not refused")

		response, _, _ := f.upload(t, f.vendorAToken, "single", azureKey("test-key-apim-4", map[string]any{"base_url": apimBaseURL,
			"settings": `{"api_version":"latest"}`}))
		assert.False(t, response.Success, "api_version is still checked")
	})

	t.Run("a batch shares one base URL", func(t *testing.T) {
		response, data, body := f.upload(t, f.vendorAToken, "batch", azureKey("test-key-apim-b1\ntest-key-apim-b2",
			map[string]any{"base_url": " https://ab.azure-api.net/cloud/v1/messages/ "}))
		require.True(t, response.Success, body)
		require.Len(t, data.IDs, 2, body)
		assert.Empty(t, data.Rejected, body)
		for _, id := range data.IDs {
			assert.Equal(t, "https://ab.azure-api.net/cloud/v1/messages", storedBaseURL(t, id))
			assert.Empty(t, loadChannel(t, id).OtherSettings)
		}
	})

	t.Run("the base URL is normalized: spaces and one trailing slash", func(t *testing.T) {
		id := f.uploadOne(t, f.vendorAToken, azureKey("test-key-apim-norm", map[string]any{"base_url": "  " + apimBaseURL + "/ \n"}))
		assert.Equal(t, apimBaseURL, storedBaseURL(t, id))
	})

	t.Run("any other address is refused as a whole with invalid_base_url", func(t *testing.T) {
		for _, baseURL := range []string{
			"http://my-apim-1.azure-api.net/cloud/v1/messages",
			"https://evil.example/cloud/v1/messages",
			"https://a.azure-api.net.evil.com/cloud/v1/messages",
			"https://ab.azure-api.net.evil.com/cloud/v1/messages",
			"https://ab.azure-api.net/cloud/v1/messages\nx",
			"https://ab.azure-api.net\n/cloud/v1/messages",
			"https://\u0430b.azure-api.net/cloud/v1/messages",
			"https://ab.azure-api.net/cloud/v1/m\u0435ssages",
			"https://my-apim-1.azure-api.net/cloud/v1/chat",
			"https://my-apim-1.azure-api.net/cloud/v1/messages/extra",
			"https://my-apim-1.azure-api.net/",
			"https://my-apim-1.azure-api.net/cloud/v1/messages?x=1",
			"https://my-apim-1.azure-api.net:8443/cloud/v1/messages",
			"https://user:pass@my-apim-1.azure-api.net/cloud/v1/messages",
			"https://My-Apim.azure-api.net/cloud/v1/messages",
			"https://a.b.azure-api.net/cloud/v1/messages",
			"https://-apim.azure-api.net/cloud/v1/messages",
			"https://my-apim-1.azure-api.net/cloud/v1/messages//",
			"https://my-apim-1.azure-api.net/cloud/v1/messages#frag",
		} {
			var before int64
			require.NoError(t, countChannels(&before))
			response, _, _ := f.upload(t, f.vendorAToken, "batch", azureKey("test-key-bad-1\ntest-key-bad-2", map[string]any{"base_url": baseURL,
				"settings": `{"azure_resource":"res-1"}`}))
			assertInvalidBaseURL(t, response, baseURL)
			var after int64
			require.NoError(t, countChannels(&after))
			assert.Equal(t, before, after, baseURL)
		}
	})

	t.Run("without a base URL azure_resource is required as before", func(t *testing.T) {
		for _, fields := range []map[string]any{{}, {"base_url": ""}, {"base_url": "  /"}} {
			response, _, _ := f.upload(t, f.vendorAToken, "single", azureKey("test-key-nores", fields))
			assert.False(t, response.Success)
			assert.Contains(t, response.Message, "azure_resource must match")
		}
		id := f.uploadOne(t, f.vendorAToken, azureKey("test-key-res-only", map[string]any{"settings": `{"azure_resource":"res-1"}`}))
		assert.Equal(t, "", storedBaseURL(t, id))
		assert.Equal(t, `{"azure_resource":"res-1"}`, loadChannel(t, id).OtherSettings)
	})

	t.Run("other types ignore base_url and store it empty", func(t *testing.T) {
		aws := awsKey("test-key-aws-bu|us-east-1")
		aws["base_url"] = apimBaseURL
		id := f.uploadOne(t, f.vendorAToken, aws)
		assert.Equal(t, "", storedBaseURL(t, id))

		anthropic := map[string]any{"type": constant.ChannelTypeAnthropic, "key": "sk-ant-api03-test-key-bu", "base_url": "https://evil.example"}
		id = f.uploadOne(t, f.rootToken, anthropic)
		assert.Equal(t, "", storedBaseURL(t, id))
		views := f.adminKeyViews(t)
		assert.Equal(t, "", views[id]["base_url"])

		response := f.put(t, f.rootToken, id, `"name":"anthropic-renamed","base_url":"https://evil.example"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, "", storedBaseURL(t, id), "a PUT does not set it either")
	})

	t.Run("the base URL of an APIM key can move to another APIM address, never be cleared or added", func(t *testing.T) {
		apim := f.uploadOne(t, f.vendorAToken, azureKey("test-key-apim-imm", map[string]any{"base_url": apimBaseURL}))
		original := loadChannel(t, apim)

		response := f.put(t, f.vendorAToken, apim, `"name":"apim-renamed","settings":"{\"api_version\":\"2024-10-21\"}"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, apimBaseURL, storedBaseURL(t, apim), "a PUT without base_url keeps it")
		assert.Equal(t, `{"api_version":"2024-10-21"}`, loadChannel(t, apim).OtherSettings)

		response = f.put(t, f.vendorAToken, apim, `"name":"apim-same","base_url":" `+apimBaseURL+`/"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, apimBaseURL, storedBaseURL(t, apim))
		assert.Equal(t, "apim-same", loadChannel(t, apim).Name)

		response = f.put(t, f.vendorAToken, apim, `"settings":"{\"azure_resource\":\"res-ignored\"}"`)
		require.True(t, response.Success, response.Message)
		assert.Empty(t, loadChannel(t, apim).OtherSettings, "azure_resource is dropped on a PUT too")

		const moved = "https://other-apim.azure-api.net/cloud/v1/messages"
		before := poolRevOf(t, apim)
		response = f.put(t, f.vendorAToken, apim, `"name":"apim-moved","base_url":" `+moved+`/ ","settings":"{\"azure_resource\":\"res-ignored\"}"`)
		require.True(t, response.Success, response.Message)
		assert.Contains(t, string(response.Data), `"base_url":"`+moved+`"`, "the PUT answers the new address")
		assert.Equal(t, moved, storedBaseURL(t, apim))
		assert.Equal(t, "apim-moved", loadChannel(t, apim).Name)
		assert.Empty(t, loadChannel(t, apim).OtherSettings)
		assert.Greater(t, poolRevOf(t, apim), before, "the gateway sees the new address")
		views, _ := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, moved, views[apim].BaseURL)
		recorder, got := f.call(t, http.MethodGet, "/api/channel/"+strconv.Itoa(apim), f.vendorAToken, "")
		require.True(t, got.Success, recorder.Body.String())
		assert.Contains(t, string(got.Data), `"base_url":"`+moved+`"`)

		response = f.put(t, f.vendorAToken, apim, `"name":"apim-null","base_url":null`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, moved, storedBaseURL(t, apim), "null is no change")
		assert.Equal(t, "apim-null", loadChannel(t, apim).Name)
		response = f.put(t, f.vendorAToken, apim, `"name":"apim-moved"`)
		require.True(t, response.Success, response.Message)

		for what, fields := range map[string]string{
			"an empty base URL":  `"base_url":""`,
			"a blank base URL":   `"base_url":" / "`,
			"an invalid one":     `"base_url":"https://evil.example"`,
			"another domain":     `"base_url":"https://ab.azure-api.net.evil.com/cloud/v1/messages"`,
			"with another edit":  `"name":"x","base_url":"http://other-apim.azure-api.net/cloud/v1/messages"`,
			"admin clears it":    `"base_url":""`,
			"admin invalid path": `"base_url":"https://other-apim.azure-api.net/cloud/v1/chat"`,
		} {
			token := f.vendorAToken
			if strings.HasPrefix(what, "admin") {
				token = f.rootToken
			}
			assertInvalidBaseURL(t, f.put(t, token, apim, fields), what)
		}
		assertCredentialImmutable(t, f.put(t, f.vendorAToken, apim, `"key":"test-key-apim-other","base_url":"`+apimBaseURL+`"`), "the key stays immutable")
		assertCredentialImmutable(t, f.put(t, f.vendorAToken, apim, `"type":33`), "the type stays immutable")
		stored := loadChannel(t, apim)
		assert.Equal(t, moved, storedBaseURL(t, apim))
		assert.Equal(t, "apim-moved", stored.Name, "a refused edit changes nothing")
		assert.Equal(t, original.Key, stored.Key)
		assert.Equal(t, original.KeyFingerprint, stored.KeyFingerprint)

		resource := f.uploadOne(t, f.vendorAToken, azureKey("test-key-res-imm", map[string]any{"settings": `{"azure_resource":"res-1"}`}))
		for _, token := range []string{f.vendorAToken, f.rootToken} {
			assertCredentialImmutable(t, f.put(t, token, resource, `"base_url":"`+apimBaseURL+`"`), "adding a base URL")
			assertCredentialImmutable(t, f.put(t, token, resource, `"base_url":"https://evil.example"`), "adding any base URL")
		}
		assertCredentialImmutable(t, f.put(t, f.vendorAToken, resource, `"settings":"{\"azure_resource\":\"res-2\"}"`), "azure_resource")
		response = f.put(t, f.vendorAToken, resource, `"name":"res-renamed","base_url":" "`)
		require.True(t, response.Success, response.Message)
		response = f.put(t, f.vendorAToken, resource, `"name":"res-null","base_url":null`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, "", storedBaseURL(t, resource))
		assert.Equal(t, `{"azure_resource":"res-1"}`, loadChannel(t, resource).OtherSettings)
	})

	t.Run("admins create and edit APIM keys the same way", func(t *testing.T) {
		body := `{"mode":"single","channel":{"supplier_id":` + strconv.Itoa(f.supplierB.Id) + `,"type":3,"key":"test-key-admin-apim","models":"gpt-z",` +
			`"base_url":"` + apimBaseURL + `/","settings":"{\"azure_resource\":\"res-x\",\"api_version\":\"2024-10-21\"}"}}`
		recorder, response := f.call(t, http.MethodPost, "/api/channel/", f.rootToken, body)
		require.True(t, response.Success, recorder.Body.String())
		var data struct {
			ID int `json:"id"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &data))
		assert.Equal(t, apimBaseURL, storedBaseURL(t, data.ID))
		assert.Equal(t, `{"api_version":"2024-10-21"}`, loadChannel(t, data.ID).OtherSettings)
		assert.Equal(t, f.supplierB.Id, loadChannel(t, data.ID).SupplierId)

		_, response = f.call(t, http.MethodPost, "/api/channel/", f.rootToken,
			`{"mode":"single","channel":{"supplier_id":`+strconv.Itoa(f.supplierB.Id)+`,"type":3,"key":"test-key-admin-bad","models":"gpt-z","base_url":"https://evil.example/cloud/v1/messages"}}`)
		assertInvalidBaseURL(t, response, "admin create")

		response = f.put(t, f.rootToken, data.ID, `"name":"admin-renamed","tpm_limit":3`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, apimBaseURL, storedBaseURL(t, data.ID))
		assert.Contains(t, string(response.Data), `"base_url":"`+apimBaseURL+`"`)
		assertInvalidBaseURL(t, f.put(t, f.adminToken, data.ID, `"base_url":""`), "admin clears the base URL")
		assert.Equal(t, apimBaseURL, storedBaseURL(t, data.ID))
		const moved = "https://admin-moved.azure-api.net/cloud/v1/messages"
		// Another address changes where the key's requests go, like
		// settings: an admin needs the channel sensitive write permission.
		response = f.put(t, f.adminToken, data.ID, `"base_url":"`+moved+`"`)
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "base_url requires the channel sensitive write permission")
		assert.Equal(t, apimBaseURL, storedBaseURL(t, data.ID))
		response = f.put(t, f.adminToken, data.ID, `"name":"admin-same","base_url":"`+apimBaseURL+`/","settings":"{\"azure_resource\":\"res-x\",\"api_version\":\"2024-10-21\"}"`)
		require.True(t, response.Success, "re-saving the same address and settings is no sensitive change: %s", response.Message)
		assertInvalidBaseURL(t, f.put(t, f.adminToken, data.ID, `"base_url":"https://evil.example"`), "admin invalid")
		resourceKey := f.uploadOne(t, f.vendorAToken, azureKey("test-key-admin-res", map[string]any{"settings": `{"azure_resource":"res-a"}`}))
		assertCredentialImmutable(t, f.put(t, f.adminToken, resourceKey, `"base_url":"`+apimBaseURL+`"`), "admin adds a base URL")
		response = f.put(t, f.rootToken, data.ID, `"base_url":"`+moved+`/"`)
		require.True(t, response.Success, response.Message)
		assert.Contains(t, string(response.Data), `"base_url":"`+moved+`"`)
		assert.Equal(t, moved, storedBaseURL(t, data.ID))

		views := f.adminKeyViews(t)
		assert.Equal(t, moved, views[data.ID]["base_url"])
	})

	t.Run("vendors read the base URL back", func(t *testing.T) {
		id := f.uploadOne(t, f.vendorAToken, azureKey("test-key-apim-read", map[string]any{"base_url": apimBaseURL}))
		views, _ := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, apimBaseURL, views[id].BaseURL)
		assert.Equal(t, "azure", views[id].CloudType)
		for otherID, view := range views {
			if loadChannel(t, otherID).Type != constant.ChannelTypeAzure {
				assert.Equal(t, "", view.BaseURL, otherID)
			}
		}

		recorder, response := f.call(t, http.MethodGet, "/api/channel/"+strconv.Itoa(id), f.vendorAToken, "")
		require.True(t, response.Success, recorder.Body.String())
		assert.Contains(t, string(response.Data), `"base_url":"`+apimBaseURL+`"`)

		response = f.put(t, f.vendorAToken, id, `"name":"read-renamed"`)
		require.True(t, response.Success, response.Message)
		assert.Contains(t, string(response.Data), `"base_url":"`+apimBaseURL+`"`)
	})
}

// adminKeyViews lists every supplier key through GET /api/pool/keys as raw
// JSON objects by id.
func (f *vendorFixture) adminKeyViews(t *testing.T) map[int]map[string]any {
	t.Helper()
	recorder, response := f.call(t, http.MethodGet, "/api/pool/keys?p=1&page_size=100", f.rootToken, "")
	require.True(t, response.Success, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	var page struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, common.Unmarshal(response.Data, &page))
	views := map[int]map[string]any{}
	for _, item := range page.Items {
		views[int(item["id"].(float64))] = item
	}
	return views
}

func countChannels(count *int64) error {
	return model.DB.Model(&model.Channel{}).Count(count).Error
}

// TestVendorAzureBaseURLUpdateColumns checks the column writes of PUTs
// themselves: an APIM key whose address does not change must not have
// base_url in the update (or an edit of its name could write back an
// address another edit has just changed); a new address is written, and
// every other key has it written empty.
func TestVendorAzureBaseURLUpdateColumns(t *testing.T) {
	f := setupVendorChannelTest(t)
	t.Setenv("VENDOR_AZURE_APIM_ENABLED", "true")
	apim := f.uploadOne(t, f.vendorAToken, azureKey("test-key-cols-apim", map[string]any{"base_url": apimBaseURL}))
	resource := f.uploadOne(t, f.vendorAToken, azureKey("test-key-cols-res", map[string]any{"settings": `{"azure_resource":"res-1"}`}))
	aws := f.uploadOne(t, f.vendorAToken, awsKey("test-key-cols-aws|us-east-1"))

	var captured []map[string]any
	const callback = "test:capture_channel_updates"
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if updates, ok := tx.Statement.Dest.(map[string]any); ok && tx.Statement.Table == "channels" {
			captured = append(captured, maps.Clone(updates))
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Update().Remove(callback) })
	put := func(id int, fields string) map[string]any {
		t.Helper()
		captured = nil
		response := f.put(t, f.vendorAToken, id, fields)
		require.True(t, response.Success, response.Message)
		require.Len(t, captured, 1, fields)
		return captured[0]
	}

	for _, fields := range []string{`"name":"only-name"`, `"name":"null","base_url":null`, `"name":"same","base_url":"` + apimBaseURL + `/"`} {
		_, written := put(apim, fields)["base_url"]
		assert.False(t, written, "an APIM key whose address does not change leaves base_url alone: %s", fields)
	}
	const moved = "https://ab.azure-api.net/cloud/v1/messages"
	assert.Equal(t, moved, put(apim, `"base_url":"`+moved+`"`)["base_url"])
	assert.Equal(t, "", put(resource, `"name":"res"`)["base_url"])
	assert.Equal(t, "", put(aws, `"name":"aws","base_url":"`+apimBaseURL+`"`)["base_url"])
}

// TestGatewayFullReadCarriesBaseURL runs the contract's recommended full read
// (section 3) as written: it returns base_url, the APIM address for an Azure
// APIM key and ” for every other key.
func TestGatewayFullReadCarriesBaseURL(t *testing.T) {
	f := setupVendorChannelTest(t)
	t.Setenv("VENDOR_AZURE_APIM_ENABLED", "true")
	apim := f.uploadOne(t, f.vendorAToken, azureKey("test-key-read-apim", map[string]any{"base_url": apimBaseURL}))
	resource := f.uploadOne(t, f.vendorAToken, azureKey("test-key-read-res", map[string]any{"settings": `{"azure_resource":"res-1"}`}))
	aws := f.uploadOne(t, f.vendorAToken, awsKey("test-key-read-aws|us-east-1"))
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", resource).Update("base_url", nil).Error)

	fullRead := sqlStatements(contractSQLBlock(t, "WHERE pool_removed_at = 0"))
	require.Len(t, fullRead, 1)
	var rows []struct {
		Id      int
		Type    int
		BaseURL string `gorm:"column:base_url"`
	}
	require.NoError(t, model.DB.Raw(fullRead[0]).Scan(&rows).Error)
	got := map[int]string{}
	for _, row := range rows {
		got[row.Id] = row.BaseURL
	}
	assert.Equal(t, apimBaseURL, got[apim])
	assert.Contains(t, got, resource)
	assert.Equal(t, "", got[resource], "a NULL base_url reads as ''")
	assert.Equal(t, "", got[aws])
}

// 12-05: with VENDOR_AZURE_APIM_ENABLED unset the APIM form is off. An upload
// with a base URL is refused and stores nothing; the resource form works; a
// key stored while the form was on keeps its address through other edits but
// cannot move to another one.
func TestVendorAzureAPIMDisabledByDefault(t *testing.T) {
	f := setupVendorChannelTest(t)
	t.Setenv("VENDOR_AZURE_APIM_ENABLED", "true")
	apim := f.uploadOne(t, f.vendorAToken, azureKey("test-key-off-apim", map[string]any{"base_url": apimBaseURL}))
	t.Setenv("VENDOR_AZURE_APIM_ENABLED", "")

	var before int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&before).Error)
	response, _, _ := f.upload(t, f.vendorAToken, "single", azureKey("test-key-off-new", map[string]any{"base_url": apimBaseURL}))
	assert.False(t, response.Success)
	assert.True(t, strings.HasPrefix(response.Message, "azure_apim_disabled"), response.Message)
	var after int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&after).Error)
	assert.Equal(t, before, after, "a refused upload stores nothing")

	resource := f.uploadOne(t, f.vendorAToken, azureKey("test-key-off-res", map[string]any{"settings": `{"azure_resource":"res-1"}`}))
	assert.Empty(t, storedBaseURL(t, resource))

	response = f.put(t, f.vendorAToken, apim, `"name":"apim-renamed"`)
	require.True(t, response.Success, response.Message)
	assert.Equal(t, apimBaseURL, storedBaseURL(t, apim), "other edits leave the address alone")
	assert.Equal(t, "apim-renamed", loadChannel(t, apim).Name)

	response = f.put(t, f.vendorAToken, apim, `"base_url":"https://other-apim.azure-api.net/cloud/v1/messages"`)
	assert.False(t, response.Success)
	assert.True(t, strings.HasPrefix(response.Message, "azure_apim_disabled"), response.Message)
	assert.Equal(t, apimBaseURL, storedBaseURL(t, apim))
}
