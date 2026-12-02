package router

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Quota groups (docs/vendor-pool-pg-contract.md section 5.1 and section 7).

type groupView struct {
	ID                int     `json:"id"`
	SupplierID        int     `json:"supplier_id"`
	Name              string  `json:"name"`
	CloudType         string  `json:"cloud_type"`
	Region            string  `json:"region"`
	AwsApiType        string  `json:"aws_api_type"`
	DeclaredTPM       int64   `json:"declared_tpm"`
	DeclaredTPD       int64   `json:"declared_tpd"`
	DailyUSDLimit     float64 `json:"daily_usd_limit"`
	Status            int     `json:"status"`
	KeyCount          int64   `json:"key_count"`
	KeyDeclaredTPMSum int64   `json:"key_declared_tpm_sum"`
	Limits            []struct {
		Model       string `json:"model"`
		DeclaredTPM int64  `json:"declared_tpm"`
		DeclaredRPM int64  `json:"declared_rpm"`
	} `json:"limits"`
	Stats []struct {
		Model        string `json:"model"`
		Ep           string `json:"ep"`
		State        string `json:"state"`
		StateReason  string `json:"state_reason"`
		EffectiveTPM int64  `json:"effective_tpm"`
		DayTokens    int64  `json:"day_tokens"`
	} `json:"stats"`
	Usage struct {
		Requests int64 `json:"requests_total"`
	} `json:"usage"`
}

type groupKeyView struct {
	ID             int    `json:"id"`
	QuotaGroupID   int    `json:"quota_group_id"`
	QuotaGroupName string `json:"quota_group_name"`
	PoolRegion     string `json:"pool_region"`
}

func (f *vendorFixture) groupCall(t *testing.T, method, path, token, body string) vendorResponse {
	t.Helper()
	recorder, response := f.call(t, method, path, token, body)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "account_fingerprint")
	return response
}

func (f *vendorFixture) createGroup(t *testing.T, path, token, body string) groupView {
	t.Helper()
	response := f.groupCall(t, http.MethodPost, path, token, body)
	require.True(t, response.Success, response.Message)
	var group groupView
	require.NoError(t, common.Unmarshal(response.Data, &group))
	require.Positive(t, group.ID)
	return group
}

func (f *vendorFixture) getGroup(t *testing.T, path, token string) groupView {
	t.Helper()
	response := f.groupCall(t, http.MethodGet, path, token, "")
	require.True(t, response.Success, response.Message)
	var group groupView
	require.NoError(t, common.Unmarshal(response.Data, &group))
	return group
}

func (f *vendorFixture) listGroups(t *testing.T, path, token string) map[int]groupView {
	t.Helper()
	response := f.groupCall(t, http.MethodGet, path, token, "")
	require.True(t, response.Success, response.Message)
	var groups []groupView
	require.NoError(t, common.Unmarshal(response.Data, &groups))
	byID := map[int]groupView{}
	for _, group := range groups {
		byID[group.ID] = group
	}
	return byID
}

func (f *vendorFixture) groupKeys(t *testing.T, path, token, body string) vendorResponse {
	t.Helper()
	return f.groupCall(t, http.MethodPost, path+"/keys", token, body)
}

func (f *vendorFixture) keyGroupView(t *testing.T, token string, id int) groupKeyView {
	t.Helper()
	recorder, response := f.call(t, http.MethodGet, "/api/channel/"+strconv.Itoa(id), token, "")
	require.True(t, response.Success, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	var view groupKeyView
	require.NoError(t, common.Unmarshal(response.Data, &view))
	return view
}

func groupPath(prefix string, id int) string {
	return prefix + "/quota_groups/" + strconv.Itoa(id)
}

func assertRefused(t *testing.T, response vendorResponse, prefix, what string) {
	t.Helper()
	assert.False(t, response.Success, what)
	assert.True(t, strings.HasPrefix(response.Message, prefix), "%s: %s", what, response.Message)
}

func storedGroupID(t *testing.T, channelID int) int {
	t.Helper()
	return loadChannel(t, channelID).QuotaGroupId
}

func TestQuotaGroups(t *testing.T) {
	f := setupVendorChannelTest(t)
	const vendor, admin = "/api/supplier", "/api/pool"

	east := f.createGroup(t, vendor+"/quota_groups", f.vendorAToken,
		`{"name":"acct-1","cloud_type":"aws","region":"us-east-1","declared_tpm":3000,"declared_tpd":900000,"daily_usd_limit":12.5,`+
			`"supplier_id":`+strconv.Itoa(f.supplierB.Id)+`,"limits":[{"model":"claude-x","declared_tpm":2000,"declared_rpm":50}]}`)
	anyRegion := f.createGroup(t, vendor+"/quota_groups", f.vendorAToken, `{"name":"acct-any","cloud_type":"aws"}`)
	other := f.createGroup(t, vendor+"/quota_groups", f.vendorBToken, `{"name":"acct-1","cloud_type":"aws","region":"*"}`)

	t.Run("create takes the caller's supplier and fills the defaults", func(t *testing.T) {
		assert.Equal(t, f.supplierA.Id, east.SupplierID, "a supplier_id in the body is ignored")
		assert.Equal(t, "invoke_model", east.AwsApiType)
		assert.Equal(t, []any{int64(3000), int64(900000), 12.5, 1}, []any{east.DeclaredTPM, east.DeclaredTPD, east.DailyUSDLimit, east.Status})
		require.Len(t, east.Limits, 1)
		assert.Equal(t, "claude-x", east.Limits[0].Model)
		assert.Equal(t, int64(50), east.Limits[0].DeclaredRPM)
		assert.Equal(t, "*", anyRegion.Region)
		assert.Equal(t, f.supplierB.Id, other.SupplierID, "names are unique per supplier")
		assert.Empty(t, east.Stats, "no group_stats table yet")

		for _, body := range []string{
			`{"name":"acct-1","cloud_type":"aws"}`,
			`{"name":"x","cloud_type":"oracle"}`,
			`{"name":"x","cloud_type":"azure","aws_api_type":"mantle"}`,
			`{"name":"x","cloud_type":"aws","aws_api_type":"other"}`,
			`{"name":"x","cloud_type":"aws","region":"US East"}`,
			`{"name":"x","cloud_type":"aws","declared_tpm":-1}`,
			`{"name":"","cloud_type":"aws"}`,
			`{"name":"x","cloud_type":"aws","limits":[{"model":"a"},{"model":"a"}]}`,
		} {
			assert.False(t, f.groupCall(t, http.MethodPost, vendor+"/quota_groups", f.vendorAToken, body).Success, body)
		}
	})

	t.Run("a vendor sees and touches only its own groups", func(t *testing.T) {
		groups := f.listGroups(t, vendor+"/quota_groups", f.vendorAToken)
		assert.Len(t, groups, 2)
		assert.Contains(t, groups, east.ID)
		assert.NotContains(t, groups, other.ID)
		path := groupPath(vendor, other.ID)
		for method, body := range map[string]string{http.MethodGet: "", http.MethodPut: `{"name":"stolen"}`, http.MethodDelete: ""} {
			assertRefused(t, f.groupCall(t, method, path, f.vendorAToken, body), "quota_group_not_found", method)
		}
		assertRefused(t, f.groupKeys(t, path, f.vendorAToken, `{"add":[1]}`), "quota_group_not_found", "keys")
		var stored model.QuotaGroup
		require.NoError(t, model.DB.First(&stored, other.ID).Error)
		assert.Equal(t, "acct-1", stored.Name, "nothing was written")
		_, response := f.call(t, http.MethodGet, vendor+"/quota_groups", f.plainToken, "")
		assert.False(t, response.Success, "a user that is not a vendor has no quota groups")
	})

	keyIn := func(token, key string, group int) (vendorResponse, uploadResult) {
		channel := awsKey(key)
		if group != 0 {
			channel["quota_group_id"] = group
		}
		response, data, _ := f.upload(t, token, "batch", channel)
		return response, data
	}

	var eastKey, westKey, mantleKey, azureKey, bKey int
	t.Run("an upload naming a group checks each key and writes pool_region", func(t *testing.T) {
		response, data := keyIn(f.vendorAToken, "test-key-g1|us-east-1\ntest-key-g2|us-west-2", east.ID)
		require.True(t, response.Success, response.Message)
		require.Len(t, data.IDs, 1)
		require.Len(t, data.Rejected, 1)
		assert.Equal(t, 1, data.Rejected[0].InputIndex)
		assert.Equal(t, "quota_group_mismatch", data.Rejected[0].Reason, "us-west-2 is not the group's region")
		eastKey = data.IDs[0]
		stored := loadChannel(t, eastKey)
		assert.Equal(t, east.ID, stored.QuotaGroupId)
		assert.Equal(t, "us-east-1", stored.PoolRegion)
		view := f.keyGroupView(t, f.vendorAToken, eastKey)
		assert.Equal(t, groupKeyView{ID: eastKey, QuotaGroupID: east.ID, QuotaGroupName: "acct-1", PoolRegion: "us-east-1"}, view)

		response, data = keyIn(f.vendorAToken, "test-key-g3|us-east-1", other.ID)
		assertRefused(t, response, "quota_group_not_found", "another supplier's group refuses the whole upload")
		assert.Empty(t, data.IDs)

		mantle := awsKey("test-key-g4|us-east-1")
		mantle["settings"], mantle["quota_group_id"] = `{"aws_api_type":"mantle"}`, east.ID
		response, data, _ = f.upload(t, f.vendorAToken, "single", mantle)
		assert.False(t, response.Success)
		require.Len(t, data.Rejected, 1)
		assert.Equal(t, "quota_group_mismatch", data.Rejected[0].Reason, "a mantle key does not fit an invoke_model group")

		westKey = f.uploadOne(t, f.vendorAToken, awsKey("test-key-g5|us-west-2"))
		assert.Equal(t, "us-west-2", loadChannel(t, westKey).PoolRegion)
		assert.Zero(t, storedGroupID(t, westKey))
		delete(mantle, "quota_group_id")
		mantleKey = f.uploadOne(t, f.vendorAToken, mantle)
		azureKey = f.uploadOne(t, f.vendorAToken, map[string]any{"type": 3, "key": "test-key-gaz", "models": "gpt-z",
			"settings": `{"azure_resource":"res-1"}`})
		assert.Empty(t, loadChannel(t, azureKey).PoolRegion)
		bKey = f.uploadOne(t, f.vendorBToken, awsKey("test-key-gb|us-east-1"))
	})

	t.Run("assigning keys checks each one and writes all or nothing", func(t *testing.T) {
		path := groupPath(vendor, east.ID)
		removedKey := f.uploadOne(t, f.vendorAToken, awsKey("test-key-g6|us-east-1"))
		_, response := f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(removedKey), f.vendorAToken, "")
		require.True(t, response.Success)
		legacyKey := f.uploadOne(t, f.vendorAToken, awsKey("test-key-g7|us-east-1"))
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", legacyKey).UpdateColumn("pool_region", "").Error)
		fresh := f.uploadOne(t, f.vendorAToken, awsKey("test-key-g8|us-east-1"))

		for what, add := range map[string]int{"cloud type": azureKey, "aws_api_type": mantleKey, "region": westKey,
			"unknown region": legacyKey, "another supplier's key": bKey, "removed key": removedKey, "missing key": 999999} {
			response := f.groupKeys(t, path, f.vendorAToken, `{"add":[`+strconv.Itoa(fresh)+`,`+strconv.Itoa(add)+`]}`)
			assertRefused(t, response, "quota_group_mismatch", what)
			assert.Zero(t, storedGroupID(t, fresh), "%s: nothing is written", what)
		}
		assertRefused(t, f.groupKeys(t, path, f.vendorAToken, `{"remove":[`+strconv.Itoa(fresh)+`]}`), "quota_group_mismatch", "not in the group")

		response = f.groupKeys(t, path, f.vendorAToken, `{"add":[`+strconv.Itoa(fresh)+`]}`)
		require.True(t, response.Success, response.Message)
		assert.JSONEq(t, `{"added":1,"removed":0}`, string(response.Data))
		assert.Equal(t, east.ID, storedGroupID(t, fresh))

		anyPath := groupPath(vendor, anyRegion.ID)
		response = f.groupKeys(t, anyPath, f.vendorAToken, `{"add":[`+strconv.Itoa(legacyKey)+`,`+strconv.Itoa(westKey)+`,`+strconv.Itoa(fresh)+`]}`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, anyRegion.ID, storedGroupID(t, fresh), "a key moves from another group")
		assert.Equal(t, anyRegion.ID, storedGroupID(t, legacyKey), "a key of unknown region fits a * group")

		group := f.getGroup(t, groupPath(vendor, east.ID), f.vendorAToken)
		assert.Equal(t, int64(1), group.KeyCount)
		response = f.groupKeys(t, anyPath, f.vendorAToken, `{"remove":[`+strconv.Itoa(legacyKey)+`,`+strconv.Itoa(westKey)+`,`+strconv.Itoa(fresh)+`]}`)
		require.True(t, response.Success, response.Message)
		assert.JSONEq(t, `{"added":0,"removed":3}`, string(response.Data))
		assert.Zero(t, storedGroupID(t, westKey))
	})

	t.Run("PUT moves a key into, between and out of groups", func(t *testing.T) {
		response := f.put(t, f.vendorAToken, westKey, `"quota_group_id":`+strconv.Itoa(anyRegion.ID))
		require.True(t, response.Success, response.Message)
		assert.Equal(t, anyRegion.ID, storedGroupID(t, westKey))
		assertRefused(t, f.put(t, f.vendorAToken, westKey, `"quota_group_id":`+strconv.Itoa(east.ID)), "quota_group_mismatch", "region")
		assertRefused(t, f.put(t, f.vendorAToken, westKey, `"quota_group_id":`+strconv.Itoa(other.ID)), "quota_group_not_found", "another supplier's group")
		assert.Equal(t, anyRegion.ID, storedGroupID(t, westKey), "a refused PUT writes nothing")
		assertRefused(t, f.put(t, f.vendorAToken, westKey, `"settings":"{\"aws_api_type\":\"mantle\"}"`), "quota_group_mismatch",
			"the key in the group cannot change its aws_api_type away from the group's")
		response = f.put(t, f.vendorAToken, westKey, `"name":"renamed"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, anyRegion.ID, storedGroupID(t, westKey), "a PUT without quota_group_id keeps the group")
		response = f.put(t, f.vendorAToken, westKey, `"quota_group_id":0`)
		require.True(t, response.Success, response.Message)
		assert.Zero(t, storedGroupID(t, westKey))
		assert.Equal(t, "us-west-2", loadChannel(t, westKey).PoolRegion)
	})

	t.Run("a group with keys cannot be deleted or change its shape", func(t *testing.T) {
		path := groupPath(vendor, east.ID)
		assertRefused(t, f.groupCall(t, http.MethodDelete, path, f.vendorAToken, ""), "quota_group_not_empty", "delete")
		assertRefused(t, f.groupCall(t, http.MethodPut, path, f.vendorAToken, `{"region":"us-west-2"}`), "quota_group_not_empty", "region")
		response := f.groupCall(t, http.MethodPut, path, f.vendorAToken,
			`{"name":"acct-east","declared_tpm":5000,"status":2,"region":"us-east-1","limits":[{"model":"claude-y","declared_tpm":10}]}`)
		require.True(t, response.Success, response.Message)
		group := f.getGroup(t, path, f.vendorAToken)
		assert.Equal(t, "acct-east", group.Name)
		assert.Equal(t, int64(5000), group.DeclaredTPM)
		assert.Equal(t, 2, group.Status)
		require.Len(t, group.Limits, 1)
		assert.Equal(t, "claude-y", group.Limits[0].Model, "limits are replaced")
		assert.Equal(t, "acct-east", f.keyGroupView(t, f.vendorAToken, eastKey).QuotaGroupName)
		assertRefused(t, f.groupCall(t, http.MethodPut, groupPath(vendor, anyRegion.ID), f.vendorAToken, `{"name":"acct-east"}`), "quota group name already exists", "duplicate name")

		_, response = f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(eastKey), f.vendorAToken, "")
		require.True(t, response.Success)
		assert.Equal(t, east.ID, storedGroupID(t, eastKey), "a removed key keeps its group")
		response = f.groupCall(t, http.MethodPut, path, f.vendorAToken, `{"cloud_type":"gcp"}`)
		require.True(t, response.Success, response.Message)
		group = f.getGroup(t, path, f.vendorAToken)
		assert.Equal(t, []string{"gcp", "us-east-1", ""}, []string{group.CloudType, group.Region, group.AwsApiType})

		createGroupStatsTable(t)
		require.NoError(t, model.DB.Exec("INSERT INTO group_stats (group_id, model, ep, effective_tpm) VALUES (?, '*', 'rt', 10)", east.ID).Error)
		response = f.groupCall(t, http.MethodDelete, path, f.vendorAToken, "")
		require.True(t, response.Success, response.Message)
		var left int64
		require.NoError(t, model.DB.Table("group_stats").Where("group_id = ?", east.ID).Count(&left).Error)
		assert.Zero(t, left, "the group's group_stats rows go with it")
		require.NoError(t, model.DB.Model(&model.QuotaGroupLimit{}).Where("group_id = ?", east.ID).Count(&left).Error)
		assert.Zero(t, left)
		assertRefused(t, f.groupCall(t, http.MethodGet, path, f.vendorAToken, ""), "quota_group_not_found", "deleted")
	})

	t.Run("the group list carries group_stats and the keys' key_stats", func(t *testing.T) {
		if !model.GroupStatsTableExists() {
			createGroupStatsTable(t)
		}
		createKeyStatsTable(t)
		key := f.uploadOne(t, f.vendorAToken, func() map[string]any {
			c := awsKey("test-key-g9|us-east-1")
			c["quota_group_id"], c["tpm_limit"] = anyRegion.ID, 700
			return c
		}())
		require.NoError(t, model.DB.Exec("INSERT INTO key_stats (channel_id, requests) VALUES (?, 7)", key).Error)
		require.NoError(t, model.DB.Exec(`INSERT INTO group_stats (group_id, model, ep, state, state_reason, effective_tpm, day_tokens)
			VALUES (?, '*', 'rt', 'cooling', 'daily_limit', 400, 123)`, anyRegion.ID).Error)
		group := f.listGroups(t, vendor+"/quota_groups", f.vendorAToken)[anyRegion.ID]
		assert.Equal(t, int64(1), group.KeyCount)
		assert.Equal(t, int64(700), group.KeyDeclaredTPMSum)
		assert.Equal(t, int64(7), group.Usage.Requests)
		require.Len(t, group.Stats, 1)
		assert.Equal(t, "cooling", group.Stats[0].State)
		assert.Equal(t, "daily_limit", group.Stats[0].StateReason)
		assert.Equal(t, int64(400), group.Stats[0].EffectiveTPM)
		assert.Equal(t, int64(123), group.Stats[0].DayTokens)
	})

	// Admins read with the channel read permission (adminToken) and write
	// with the channel sensitive write permission (rootToken).
	t.Run("admins see and edit every group but keys only join their own supplier's", func(t *testing.T) {
		var response vendorResponse
		all := f.listGroups(t, admin+"/quota_groups", f.adminToken)
		assert.Contains(t, all, other.ID)
		assert.Contains(t, all, anyRegion.ID)
		onlyB := f.listGroups(t, admin+"/quota_groups?supplier_id="+strconv.Itoa(f.supplierB.Id), f.adminToken)
		assert.Equal(t, []int{other.ID}, func() []int {
			ids := []int{}
			for id := range onlyB {
				ids = append(ids, id)
			}
			return ids
		}())
		response = f.groupCall(t, http.MethodPut, groupPath(admin, other.ID), f.rootToken, `{"account_label":"B main"}`)
		require.True(t, response.Success, response.Message)
		assertRefused(t, f.groupKeys(t, groupPath(admin, other.ID), f.rootToken, `{"add":[`+strconv.Itoa(westKey)+`]}`),
			"quota_group_mismatch", "an admin cannot put A's key into B's group")
		response = f.groupKeys(t, groupPath(admin, other.ID), f.rootToken, `{"add":[`+strconv.Itoa(bKey)+`]}`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, other.ID, storedGroupID(t, bKey))
		assertRefused(t, f.put(t, f.rootToken, westKey, `"quota_group_id":`+strconv.Itoa(other.ID)), "quota_group_not_found",
			"an admin PUT cannot either")
		assert.False(t, f.groupCall(t, http.MethodPost, admin+"/quota_groups", f.rootToken, `{"name":"x","cloud_type":"aws"}`).Success,
			"an admin names the supplier")
		internal := f.createGroup(t, admin+"/quota_groups", f.rootToken,
			`{"name":"ours","cloud_type":"anthropic","supplier_id":`+strconv.Itoa(f.internal.Id)+`}`)
		assert.Equal(t, f.internal.Id, internal.SupplierID)
		recorder, response := f.call(t, http.MethodPost, vendor+"/quota_groups", f.adminToken, `{"name":"x","cloud_type":"aws"}`)
		assert.False(t, recorder.Code == http.StatusOK && response.Success, "the vendor routes are for vendors")
	})
}

func TestPoolModelMapOutputBurndown(t *testing.T) {
	f := setupVendorChannelTest(t)
	create := func(body string) (vendorResponse, model.PoolModelMap) {
		_, response := f.call(t, http.MethodPost, "/api/pool/model_map", f.rootToken, body)
		var entry model.PoolModelMap
		if response.Success {
			require.NoError(t, common.Unmarshal(response.Data, &entry))
		}
		return response, entry
	}
	response, entry := create(`{"model":"m1","cloud_type":"aws","upstream_model":"u1"}`)
	require.True(t, response.Success, response.Message)
	assert.InDelta(t, 1.0, entry.OutputBurndown, 1e-9, "default 1")
	response, entry = create(`{"model":"m2","cloud_type":"aws","upstream_model":"u2","output_burndown":5}`)
	require.True(t, response.Success, response.Message)
	assert.InDelta(t, 5.0, entry.OutputBurndown, 1e-9)
	response, entry = create(`{"model":"m4","cloud_type":"aws","upstream_model":"u4","output_burndown":0.01}`)
	require.True(t, response.Success, response.Message)
	assert.InDelta(t, 0.01, entry.OutputBurndown, 1e-9, "the smallest value numeric(6,2) holds")
	response, entry = create(`{"model":"m5","cloud_type":"aws","upstream_model":"u5","output_burndown":100}`)
	require.True(t, response.Success, response.Message)
	for _, value := range []string{"0", "-1", "100.5", "0.001", "0.015", "1.234"} {
		response, _ = create(`{"model":"m3","cloud_type":"aws","upstream_model":"u3","output_burndown":` + value + `}`)
		assert.False(t, response.Success, value)
	}
	path := "/api/pool/model_map/" + strconv.Itoa(entry.Id)
	_, response = f.call(t, http.MethodPut, path, f.rootToken, `{"output_burndown":2.5}`)
	require.True(t, response.Success, response.Message)
	var stored model.PoolModelMap
	require.NoError(t, model.DB.First(&stored, entry.Id).Error)
	assert.InDelta(t, 2.5, stored.OutputBurndown, 1e-9)
	_, response = f.call(t, http.MethodPut, path, f.rootToken, `{"output_burndown":0}`)
	assert.False(t, response.Success)
	var fallback model.PoolModelMap
	require.NoError(t, model.DB.Where("model = ?", "claude-x").First(&fallback).Error)
	assert.InDelta(t, 1.0, fallback.OutputBurndown, 1e-9, "rows created without it read 1")
}

// TestGatewayPoolQuotaGroupGrants checks, as gateway_pool, the quota group
// tables under the contract section 6 grants (12-02 evening: full read/write).
func TestGatewayPoolQuotaGroupGrants(t *testing.T) {
	if !strings.HasPrefix(os.Getenv("TEST_CHANNEL_SQL_DSN"), "postgres") {
		t.Skip("grants run on PostgreSQL (TEST_CHANNEL_SQL_DSN)")
	}
	f := setupVendorChannelTest(t)
	createKeyStatsTable(t)
	createGroupStatsTable(t)
	group := f.createGroup(t, "/api/supplier/quota_groups", f.vendorAToken,
		`{"name":"gw","cloud_type":"aws","region":"us-east-1","declared_tpm":100,"limits":[{"model":"claude-x","declared_tpm":50}]}`)
	key := f.uploadOne(t, f.vendorAToken, func() map[string]any {
		c := awsKey("test-key-gwg|us-east-1")
		c["quota_group_id"] = group.ID
		return c
	}())
	createGatewayPoolRole(t)

	var channelRow struct {
		QuotaGroupId int
		PoolRegion   string
	}
	require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
		return tx.Raw("SELECT quota_group_id, pool_region FROM channels WHERE id = ?", key).Scan(&channelRow).Error
	}))
	assert.Equal(t, group.ID, channelRow.QuotaGroupId)
	assert.Equal(t, "us-east-1", channelRow.PoolRegion)

	var groupRow struct {
		Id          int
		SupplierId  int
		AwsApiType  string
		DeclaredTPM int64
		Status      int
	}
	require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
		return tx.Raw(`SELECT id, supplier_id, cloud_type, region, aws_api_type, declared_tpm, declared_tpm_start, declared_rpm,
			declared_tpd, daily_usd_limit, status FROM quota_groups`).Scan(&groupRow).Error
	}))
	assert.Equal(t, group.ID, groupRow.Id)
	assert.Equal(t, "invoke_model", groupRow.AwsApiType)
	var limits int64
	require.NoError(t, asGatewayPool(func(tx *gorm.DB) error { return tx.Raw("SELECT count(*) FROM quota_group_limits").Scan(&limits).Error }))
	assert.Equal(t, int64(1), limits)

	var hidden struct {
		Name               string
		AccountLabel       string
		AccountFingerprint string
	}
	require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
		return tx.Raw("SELECT name, account_label, account_fingerprint FROM quota_groups WHERE name = 'gw'").Scan(&hidden).Error
	}), "12-02 evening: every column of quota_groups is readable")
	assert.Equal(t, "gw", hidden.Name)

	for _, query := range []string{
		"UPDATE quota_groups SET status = 2",
		"DELETE FROM quota_group_limits",
		"UPDATE channels SET quota_group_id = 0 WHERE id = " + strconv.Itoa(key),
	} {
		require.NoError(t, asGatewayPoolRollback(func(tx *gorm.DB) error { return tx.Exec(query).Error }), query)
	}

	require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO group_stats (group_id, model, ep, state, state_reason, effective_tpm, at_ms, updated_at)
			VALUES (?, '*', 'rt', 'cooling', 'rate_limited', 80, 1, now())
			ON CONFLICT (group_id, model, ep) DO UPDATE SET state = EXCLUDED.state, effective_tpm = EXCLUDED.effective_tpm`, group.ID).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE group_stats SET cooldown_count = cooldown_count + 1, day_tokens = 10 WHERE group_id = ?`, group.ID).Error
	}))
	view := f.listGroups(t, "/api/supplier/quota_groups", f.vendorAToken)[group.ID]
	require.Len(t, view.Stats, 1)
	assert.Equal(t, int64(80), view.Stats[0].EffectiveTPM)
	var deleted int64
	require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
		result := tx.Exec("DELETE FROM group_stats")
		deleted = result.RowsAffected
		return result.Error
	}), "12-02 evening: the gateway may delete group_stats rows")
	assert.Equal(t, int64(1), deleted)
}

// TestGatewayGrantsSQLMatchesContract keeps deploy SQL 03 and 02b equal to
// the contract blocks the tests run.
func TestGatewayGrantsSQLMatchesContract(t *testing.T) {
	read := func(name string) string {
		raw, err := os.ReadFile("../deploy/vendor-iso/sql/" + name)
		require.NoError(t, err)
		return string(raw)
	}
	assert.Equal(t, contractGatewayGrants(t), sqlStatements(read("03_gateway_grants.sql")))
	assert.Equal(t, sqlStatements(contractSQLBlock(t, "CREATE TABLE IF NOT EXISTS group_stats")), sqlStatements(read("02b_group_stats.sql")))
}

// TestQuotaGroupReviewFixes covers the 12-02 review: moving a key between
// quota groups through the admin channel PUT needs the channel sensitive
// write permission, daily_usd_limit stays below 1e12, and a platform
// channel is never in a quota group.
func TestQuotaGroupReviewFixes(t *testing.T) {
	f := setupVendorChannelTest(t)
	group := f.createGroup(t, "/api/supplier/quota_groups", f.vendorAToken, `{"name":"acct","cloud_type":"aws"}`)
	key := f.uploadOne(t, f.vendorAToken, awsKey("test-key-rv1|us-east-1"))

	t.Run("an admin without sensitive write cannot change a key's quota group", func(t *testing.T) {
		in := `"quota_group_id":` + strconv.Itoa(group.ID)
		response := f.put(t, f.adminToken, key, in)
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "quota_group_id requires the channel sensitive write permission")
		assert.Zero(t, storedGroupID(t, key))
		response = f.put(t, f.rootToken, key, in)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, group.ID, storedGroupID(t, key))
		response = f.put(t, f.adminToken, key, in+`,"name":"same-group"`)
		require.True(t, response.Success, "sending the group the key is already in changes nothing: %s", response.Message)
		for _, other := range []string{`"quota_group_id":0`, `"quota_group_id":null`} {
			response = f.put(t, f.adminToken, key, other)
			assert.False(t, response.Success, other)
			assert.Equal(t, group.ID, storedGroupID(t, key), other)
		}
		response = f.put(t, f.rootToken, key, `"quota_group_id":0`)
		require.True(t, response.Success, response.Message)
		assert.Zero(t, storedGroupID(t, key))
	})

	t.Run("daily_usd_limit is below 1e12 for groups and keys", func(t *testing.T) {
		path := groupPath("/api/supplier", group.ID)
		assert.False(t, f.groupCall(t, http.MethodPut, path, f.vendorAToken, `{"daily_usd_limit":1e12}`).Success)
		assert.False(t, f.groupCall(t, http.MethodPost, "/api/supplier/quota_groups", f.vendorAToken,
			`{"name":"big","cloud_type":"aws","daily_usd_limit":1000000000000}`).Success)
		response := f.groupCall(t, http.MethodPut, path, f.vendorAToken, `{"daily_usd_limit":999999999999.5}`)
		require.True(t, response.Success, response.Message)
		assert.InDelta(t, 999999999999.5, f.getGroup(t, path, f.vendorAToken).DailyUSDLimit, 1e-3)
		assert.False(t, f.put(t, f.vendorAToken, key, `"daily_usd_limit":1e12`).Success)
	})

	t.Run("a platform channel is never in a quota group", func(t *testing.T) {
		recorder, response := f.call(t, http.MethodPost, "/api/channel/", f.rootToken,
			`{"mode":"single","channel":{"supplier_id":0,"type":1,"key":"test-platform-key-rv","base_url":"https://platform.example",`+
				`"models":"gpt-x","group":"default","name":"platform-rv","quota_group_id":`+strconv.Itoa(group.ID)+`,"pool_region":"us-east-1"}}`)
		require.True(t, response.Success, recorder.Body.String())
		var created model.Channel
		require.NoError(t, model.DB.Where("name = ?", "platform-rv").First(&created).Error)
		assert.Zero(t, created.SupplierId)
		assert.Zero(t, created.QuotaGroupId)
		assert.Empty(t, created.PoolRegion)

		recorder, response = f.call(t, http.MethodPut, "/api/channel/", f.rootToken,
			`{"id":`+strconv.Itoa(f.platformID)+`,"name":"platform-renamed","quota_group_id":`+strconv.Itoa(group.ID)+`,"pool_region":"us-east-1"}`)
		require.True(t, response.Success, recorder.Body.String())
		platform := loadChannel(t, f.platformID)
		assert.Equal(t, "platform-renamed", platform.Name)
		assert.Zero(t, platform.QuotaGroupId)
		assert.Empty(t, platform.PoolRegion)
	})
}
