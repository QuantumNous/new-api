package router

import (
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// The 12-01 alignment with the gateway (docs/vendor-pool-pg-contract.md,
// "变更记录"): immutable credentials, removed, the new key_stats columns,
// regions in pool_model_map, the renamed limit columns and gateway_pool.

func (f *vendorFixture) put(t *testing.T, token string, id int, fields string) vendorResponse {
	t.Helper()
	body := `{"id":` + strconv.Itoa(id)
	if fields != "" {
		body += "," + fields
	}
	recorder, response := f.call(t, http.MethodPut, "/api/channel/", token, body+"}")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	if token == f.rootToken || token == f.adminToken {
		// Admins get the channel back, with the key field emptied.
		assert.NotContains(t, recorder.Body.String(), common.PoolKeyPrefix)
		assert.NotContains(t, recorder.Body.String(), "test-key")
	} else {
		assertNoVendorKey(t, recorder.Body.String())
	}
	return response
}

func assertCredentialImmutable(t *testing.T, response vendorResponse, what string) {
	t.Helper()
	assert.False(t, response.Success, what)
	assert.True(t, strings.HasPrefix(response.Message, "credential_immutable"), "%s: %s", what, response.Message)
	assert.Contains(t, response.Message, "要换凭证请下线后重新上传", what)
}

func TestVendorKeyCredentialIsImmutable(t *testing.T) {
	f := setupVendorChannelTest(t)
	for _, entry := range []model.PoolModelMap{
		{Model: "claude-x", CloudType: "gcp", UpstreamModel: "claude-x@20260101", Enabled: true},
		{Model: "claude-x", CloudType: "anthropic", UpstreamModel: "claude-x-20260101", Enabled: true},
	} {
		require.NoError(t, model.DB.Create(&entry).Error)
	}

	aws := func() map[string]any {
		c := awsKey("test-key-imm|us-east-1")
		c["settings"] = `{"aws_key_type":"api_key"}`
		return c
	}()
	id := f.uploadOne(t, f.vendorAToken, aws)
	original := loadChannel(t, id)

	t.Run("the key, the type and the credential settings are refused", func(t *testing.T) {
		for what, fields := range map[string]string{
			"key":                 `"key":"test-key-imm2|us-east-1"`,
			"same key re-sent":    `"key":"test-key-imm|us-east-1"`,
			"type":                `"type":14`,
			"aws_key_type":        `"settings":"{\"aws_key_type\":\"ak_sk\"}"`,
			"aws_key_type unset":  `"settings":"{}"`,
			"key with other edit": `"name":"x","key":"test-key-imm3|us-east-1"`,
		} {
			assertCredentialImmutable(t, f.put(t, f.vendorAToken, id, fields), what)
		}
		stored := loadChannel(t, id)
		assert.Equal(t, original.Key, stored.Key)
		assert.Equal(t, original.KeyFingerprint, stored.KeyFingerprint)
		assert.Equal(t, original.Type, stored.Type)
		assert.Equal(t, original.OtherSettings, stored.OtherSettings)
		assert.Equal(t, original.Name, stored.Name)
		assert.Equal(t, original.PoolRev, stored.PoolRev, "nothing was written")
	})

	t.Run("name, remark, tag, models, limits and aws_api_type stay editable", func(t *testing.T) {
		response := f.put(t, f.vendorAToken, id, `"name":"renamed","remark":"r","tag":"t1","models":"claude-y","type":33,"key":"",`+
			`"tpm_limit":900,"tpm_start":90,"rpm_limit":30,"daily_usd_limit":7.5,"settings":"{\"aws_key_type\":\"api_key\",\"aws_api_type\":\"mantle\"}"`)
		require.True(t, response.Success, response.Message)
		stored := loadChannel(t, id)
		assert.Equal(t, "renamed", stored.Name)
		assert.Equal(t, "r", *stored.Remark)
		assert.Equal(t, "t1", *stored.Tag)
		assert.Equal(t, "claude-y", stored.Models)
		assert.Equal(t, []any{int64(900), int64(90), int64(30), 7.5}, []any{stored.DeclaredTPM, stored.DeclaredTPMStart, stored.DeclaredRPM, stored.DailyUSDLimit})
		assert.Equal(t, `{"aws_key_type":"api_key","aws_api_type":"mantle"}`, stored.OtherSettings)
		assert.Equal(t, original.Key, stored.Key)
		assert.Equal(t, original.KeyFingerprint, stored.KeyFingerprint, "aws_api_type is not part of the credential")
		assert.Greater(t, stored.PoolRev, original.PoolRev)
		views, _ := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, "mantle", views[id].AwsApiType)
		assert.Equal(t, int64(90), views[id].TPMStart)
		assert.Equal(t, int64(30), views[id].RPMLimit)
	})

	t.Run("azure_resource and vertex_key_type are part of the credential, api_version and vertex_region are not", func(t *testing.T) {
		azure := f.uploadOne(t, f.vendorAToken, map[string]any{"type": constant.ChannelTypeAzure, "key": "test-key-az-imm", "models": "gpt-z",
			"settings": `{"azure_resource":"res-1"}`})
		assertCredentialImmutable(t, f.put(t, f.vendorAToken, azure, `"settings":"{\"azure_resource\":\"res-2\"}"`), "azure_resource")
		response := f.put(t, f.vendorAToken, azure, `"settings":"{\"azure_resource\":\"res-1\",\"api_version\":\"2024-10-21\"}"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, `{"azure_resource":"res-1","api_version":"2024-10-21"}`, loadChannel(t, azure).OtherSettings)

		vertex := f.uploadOne(t, f.vendorAToken, map[string]any{"type": constant.ChannelTypeVertexAi, "key": "test-gcp-api-key-imm",
			"settings": `{"vertex_key_type":"api_key"}`})
		assertCredentialImmutable(t, f.put(t, f.vendorAToken, vertex, `"settings":"{\"vertex_key_type\":\"json\"}"`), "vertex_key_type")
		response = f.put(t, f.vendorAToken, vertex, `"settings":"{\"vertex_key_type\":\"api_key\",\"vertex_region\":\"us-east5\"}"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, `{"vertex_key_type":"api_key","vertex_region":"us-east5"}`, loadChannel(t, vertex).OtherSettings)
		views, _ := f.listKeys(t, f.vendorAToken, "")
		assert.Empty(t, views[vertex].AwsApiType, "only AWS keys have aws_api_type")
	})

	t.Run("admins cannot change a supplier key's credential either", func(t *testing.T) {
		for _, token := range []string{f.rootToken, f.adminToken} {
			assertCredentialImmutable(t, f.put(t, token, id, `"key":"test-key-admin|us-east-1"`), "admin key")
			assertCredentialImmutable(t, f.put(t, token, id, `"type":3`), "admin type")
		}
		response := f.put(t, f.rootToken, id, `"name":"root-renamed","tpm_limit":1`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, original.Key, loadChannel(t, id).Key)
	})
}

func TestVendorAwsApiType(t *testing.T) {
	f := setupVendorChannelTest(t)
	upload := func(key, settings string) (vendorResponse, uploadResult) {
		c := awsKey(key)
		if settings != "" {
			c["settings"] = settings
		}
		response, data, _ := f.upload(t, f.vendorAToken, "single", c)
		return response, data
	}

	response, data := upload("test-key-api-1|us-east-1", `{"aws_api_type":"mantle","base_url":"https://evil.example"}`)
	require.True(t, response.Success, response.Message)
	mantle := *data.ID
	assert.Equal(t, `{"aws_api_type":"mantle"}`, loadChannel(t, mantle).OtherSettings)
	response, data = upload("test-key-api-2|us-east-1", `{"aws_api_type":"invoke_model"}`)
	require.True(t, response.Success, response.Message)
	invoke := *data.ID
	response, data = upload("test-key-api-3|us-east-1", "")
	require.True(t, response.Success, response.Message)
	unset := *data.ID

	for _, bad := range []string{`{"aws_api_type":"converse"}`, `{"aws_api_type":"MANTLE"}`, `{"aws_api_type":"https://evil.example"}`} {
		response, _ = upload("test-key-api-bad|us-east-1", bad)
		assert.False(t, response.Success, bad)
		assert.True(t, strings.HasPrefix(response.Message, "invalid_format"), response.Message)
		assert.False(t, f.put(t, f.vendorAToken, unset, `"settings":`+strconv.Quote(bad)).Success, bad)
	}

	views, _ := f.listKeys(t, f.vendorAToken, "")
	assert.Equal(t, "mantle", views[mantle].AwsApiType)
	assert.Equal(t, "invoke_model", views[invoke].AwsApiType)
	assert.Equal(t, "invoke_model", views[unset].AwsApiType, "unset reads invoke_model")

	// The same key called through Mantle is the same credential.
	response, data = upload("test-key-api-3|us-east-1", `{"aws_api_type":"mantle"}`)
	assert.False(t, response.Success)
	require.Len(t, data.Rejected, 1)
	assert.Equal(t, "credential_unavailable", data.Rejected[0].Reason)
	before := loadChannel(t, unset)
	response = f.put(t, f.vendorAToken, unset, `"settings":"{\"aws_api_type\":\"mantle\"}"`)
	require.True(t, response.Success, response.Message)
	after := loadChannel(t, unset)
	assert.Equal(t, before.KeyFingerprint, after.KeyFingerprint)
	assert.Equal(t, before.Key, after.Key)
	assert.Equal(t, `{"aws_api_type":"mantle"}`, after.OtherSettings)
}

func TestVendorKeyStatsAligned(t *testing.T) {
	f := setupVendorChannelTest(t)
	declared := func(key string, tpm int) int {
		c := awsKey(key)
		c["tpm_limit"] = tpm
		return f.uploadOne(t, f.vendorAToken, c)
	}
	withEffective := declared("test-key-eff-1|us-east-1", 1000)
	fallback := declared("test-key-eff-2|us-east-1", 500)
	paused := declared("test-key-eff-3|us-east-1", 800)
	cooling := declared("test-key-eff-4|us-east-1", 700)
	removed := declared("test-key-eff-5|us-east-1", 600)
	unknown := declared("test-key-eff-6|us-east-1", 100)

	t.Run("an old key_stats table without the new columns still lists", func(t *testing.T) {
		createKeyStatsTableFrom(t, legacyKeyStatsDDL)
		require.NoError(t, model.DB.Exec(`INSERT INTO key_stats (channel_id, state, ramp_pct, last_min_tokens) VALUES (?, 'active', 50, 10)`, withEffective).Error)
		views, _ := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, "active", views[withEffective].PoolStatus)
		assert.Zero(t, views[withEffective].EffectiveTPM)
		assert.Zero(t, views[withEffective].RPMUsedLastMinute)
		_, response := f.call(t, http.MethodGet, "/api/supplier/summary", f.vendorAToken, "")
		require.True(t, response.Success, response.Message)
		assert.Contains(t, string(response.Data), `"capacity_tpm_current":500`, "1000 × 50 / 100")
	})

	createKeyStatsTable(t)
	now := time.Now().UTC().Truncate(time.Second)
	insert := `INSERT INTO key_stats (channel_id, state, state_reason, active_at, ramp_pct, effective_tpm, last_min_tokens,
		last_min_requests, last_min_rate_limited, last_min_errors, at_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	for _, row := range [][]any{
		{withEffective, "active", "", now, 60, 450, 300, 37, 2, 1},
		{fallback, "active", "", now, 40, 0, 100, 5, 0, 0},
		{paused, "active", "", now, 100, 800, 50, 3, 0, 0},
		{cooling, "cooling", "daily_limit", now, 100, 700, 0, 0, 0, 0},
		{removed, "removed", "removed", now, 0, 0, 0, 0, 0, 0},
		{unknown, "dead", "some_new_reason", now, 0, 0, 0, 0, 0, 0},
	} {
		require.NoError(t, model.DB.Exec(insert, append(row, now.UnixMilli())...).Error)
	}
	_, response := f.call(t, http.MethodPost, "/api/channel/status/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(paused)+`],"status":2}`)
	require.True(t, response.Success)
	_, response = f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(removed), f.vendorAToken, "")
	require.True(t, response.Success)

	t.Run("the view carries effective_tpm and rpm_used_last_minute, reasons pass through", func(t *testing.T) {
		views, _ := f.listKeys(t, f.vendorAToken, "")
		got := views[withEffective]
		assert.Equal(t, int64(450), got.EffectiveTPM)
		assert.Equal(t, int64(37), got.RPMUsedLastMinute)
		assert.Equal(t, int64(300), got.TPMUsedLastMinute)
		assert.Equal(t, "cooling", views[cooling].PoolStatus)
		assert.Equal(t, "daily_limit", views[cooling].PoolReason)
		assert.Equal(t, "removed", views[removed].PoolStatus)
		assert.Equal(t, "removed", views[removed].PoolReason)
		assert.Equal(t, "dead", views[unknown].PoolStatus)
		assert.Equal(t, "some_new_reason", views[unknown].PoolReason, "an unknown reason is passed through as is")
		_, total := f.listKeys(t, f.vendorAToken, "&pool_status=removed")
		assert.Equal(t, 1, total)
		_, total = f.listKeys(t, f.vendorAToken, "&pool_status=retired")
		assert.Zero(t, total, "retired is no longer a status")
		_, response := f.call(t, http.MethodGet, "/api/channel/", f.vendorAToken, "")
		assert.Contains(t, string(response.Data), `"pool_status_counts":{"active":3,"cooling":1,"dead":1,"pending":0,"removed":1,"standby":0}`)
	})

	t.Run("capacity_tpm_current sums effective_tpm, falling back to tpm_limit × ramp", func(t *testing.T) {
		_, response := f.call(t, http.MethodGet, "/api/supplier/summary", f.vendorAToken, "")
		require.True(t, response.Success)
		var summary struct {
			Keys                map[string]int64 `json:"keys"`
			CapacityTPMDeclared int64            `json:"capacity_tpm_declared"`
			CapacityTPMCurrent  int64            `json:"capacity_tpm_current"`
			TPMUsedLastMinute   int64            `json:"tpm_used_last_minute"`
			Utilization         float64          `json:"utilization"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &summary))
		// Enabled active keys: withEffective (450) and fallback (500 × 40 / 100 = 200);
		// paused is active but disabled, so it adds nothing.
		assert.Equal(t, int64(1500), summary.CapacityTPMDeclared)
		assert.Equal(t, int64(650), summary.CapacityTPMCurrent)
		assert.Equal(t, int64(450), summary.TPMUsedLastMinute)
		assert.InDelta(t, 450.0/650.0, summary.Utilization, 1e-9)
		assert.Equal(t, map[string]int64{"pending": 0, "active": 3, "cooling": 1, "dead": 1, "removed": 1, "standby": 0}, summary.Keys)
	})
}

func TestPoolModelMapRegion(t *testing.T) {
	f := setupVendorChannelTest(t)
	create := func(body string) (vendorResponse, model.PoolModelMap) {
		recorder, response := f.call(t, http.MethodPost, "/api/pool/model_map", f.rootToken, body)
		require.Equal(t, http.StatusOK, recorder.Code)
		var entry model.PoolModelMap
		if response.Success {
			require.NoError(t, common.Unmarshal(response.Data, &entry))
		}
		return response, entry
	}

	response, fallback := create(`{"model":"claude-r","cloud_type":"aws","upstream_model":"anthropic.claude-r"}`)
	require.True(t, response.Success, response.Message)
	assert.Equal(t, "*", fallback.Region, "no region is the fallback")
	response, eu := create(`{"model":"claude-r","cloud_type":"aws","region":"eu-central-1","upstream_model":"eu.anthropic.claude-r"}`)
	require.True(t, response.Success, response.Message)
	assert.Equal(t, "eu-central-1", eu.Region)
	response, _ = create(`{"model":"claude-r","cloud_type":"aws","region":"us","upstream_model":"us.anthropic.claude-r"}`)
	require.True(t, response.Success, "a region group is a region too")

	response, _ = create(`{"model":"claude-r","cloud_type":"aws","region":"eu-central-1","upstream_model":"again"}`)
	assert.False(t, response.Success, "model, cloud_type and region are unique together")
	response, _ = create(`{"model":"claude-r","cloud_type":"aws","region":"*","upstream_model":"again"}`)
	assert.False(t, response.Success)
	for _, region := range []string{"EU", "eu central", "https://evil.example", strings.Repeat("a", 65)} {
		response, _ = create(`{"model":"claude-r","cloud_type":"aws","region":` + strconv.Quote(region) + `,"upstream_model":"x"}`)
		assert.False(t, response.Success, region)
	}
	duplicate := model.PoolModelMap{Model: "claude-r", CloudType: "aws", Region: "eu-central-1", UpstreamModel: "x", Enabled: true}
	assert.Error(t, model.DB.Create(&duplicate).Error, "the unique index backs the check")

	_, response = f.call(t, http.MethodPut, "/api/pool/model_map/"+strconv.Itoa(eu.Id), f.rootToken, `{"region":"eu-west-1"}`)
	assert.False(t, response.Success, "region cannot be edited")
	_, response = f.call(t, http.MethodGet, "/api/pool/model_map", f.adminToken, "")
	require.True(t, response.Success)
	var listed []model.PoolModelMap
	require.NoError(t, common.Unmarshal(response.Data, &listed))
	regions := []string{}
	for _, entry := range listed {
		if entry.Model == "claude-r" {
			regions = append(regions, entry.Region)
		}
	}
	assert.Equal(t, []string{"*", "eu-central-1", "us"}, regions)

	t.Run("a vendor key passes when any region of the model is enabled", func(t *testing.T) {
		for _, entry := range []model.PoolModelMap{fallback} {
			_, response = f.call(t, http.MethodPut, "/api/pool/model_map/"+strconv.Itoa(entry.Id), f.rootToken, `{"enabled":false}`)
			require.True(t, response.Success)
		}
		id := f.uploadOne(t, f.vendorAToken, map[string]any{"type": constant.ChannelTypeAws, "key": "test-key-region|us-east-1", "models": "claude-r"})
		assert.Equal(t, "claude-r", loadChannel(t, id).Models)

		all := f.uploadOne(t, f.vendorAToken, map[string]any{"type": constant.ChannelTypeAws, "key": "test-key-region-all|us-east-1"})
		assert.Equal(t, "claude-r,claude-x,claude-y", loadChannel(t, all).Models, "no models lists each enabled model once")

		var ids []int
		require.NoError(t, model.DB.Model(&model.PoolModelMap{}).Where("model = ?", "claude-r").Pluck("id", &ids).Error)
		for _, mapID := range ids {
			_, response = f.call(t, http.MethodPut, "/api/pool/model_map/"+strconv.Itoa(mapID), f.rootToken, `{"enabled":false}`)
			require.True(t, response.Success)
		}
		response, _, _ := f.upload(t, f.vendorAToken, "single", map[string]any{"type": constant.ChannelTypeAws, "key": "test-key-region-2|us-east-1", "models": "claude-r"})
		assert.False(t, response.Success, "no enabled region left")
		assert.Contains(t, response.Message, "claude-r")
		response, _, _ = f.upload(t, f.vendorAToken, "single", map[string]any{"type": constant.ChannelTypeAzure, "key": "test-key-region-az", "models": "claude-r",
			"settings": `{"azure_resource":"res-r"}`})
		assert.False(t, response.Success, "regions of another cloud type do not count")
	})
}

// TestSupplierPoolUpgradeMigration turns a fresh database back into the
// schema PR #2 deployed (rpm_limit, tpm_start, pool_model_map without
// region, no quota groups) and runs startup migration on it again, twice.
func TestSupplierPoolUpgradeMigration(t *testing.T) {
	f := setupVendorChannelTest(t)
	limited := func() map[string]any {
		c := awsKey("test-key-upgrade-1|us-east-1")
		c["tpm_start"], c["rpm_limit"] = 111, 22
		return c
	}()
	id := f.uploadOne(t, f.vendorAToken, limited)
	other := f.uploadOne(t, f.vendorAToken, awsKey("test-key-upgrade-2|us-east-1"))

	for _, statement := range []string{
		"ALTER TABLE channels RENAME COLUMN declared_rpm TO rpm_limit",
		"ALTER TABLE channels RENAME COLUMN declared_tpm_start TO tpm_start",
		"DROP INDEX idx_pool_model_map_model_cloud_region",
		"ALTER TABLE pool_model_map DROP COLUMN region",
		"CREATE UNIQUE INDEX idx_pool_model_map_model_cloud ON pool_model_map (model, cloud_type)",
		// main@0e3745625, before quota groups (12-02).
		"DROP INDEX idx_channels_quota_group_id",
		"ALTER TABLE channels DROP COLUMN quota_group_id",
		"ALTER TABLE channels DROP COLUMN pool_region",
		"ALTER TABLE pool_model_map DROP COLUMN output_burndown",
		"DROP TABLE quota_group_limits",
		"DROP TABLE quota_groups",
	} {
		require.NoError(t, model.DB.Exec(statement).Error, statement)
	}
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		require.NoError(t, model.DB.Exec(`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gateway_pool') THEN CREATE ROLE gateway_pool NOLOGIN; END IF;
		END $$`).Error)
		require.NoError(t, model.DB.Exec("GRANT USAGE ON SCHEMA public TO gateway_pool").Error)
		require.NoError(t, model.DB.Exec("GRANT SELECT (id, rpm_limit, tpm_start) ON channels TO gateway_pool").Error)
	}

	rerun := func() {
		t.Helper()
		require.NoError(t, model.InitDB())
		sqlDB, err := model.DB.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = sqlDB.Close() })
		model.LOG_DB = model.DB
	}
	rerun()

	migrator := model.DB.Migrator()
	for _, column := range []string{"rpm_limit", "tpm_start"} {
		assert.False(t, migrator.HasColumn(&model.Channel{}, column), column)
	}
	stored := loadChannel(t, id)
	assert.Equal(t, []int64{111, 22}, []int64{stored.DeclaredTPMStart, stored.DeclaredRPM}, "values move with the renamed columns")
	assert.False(t, migrator.HasIndex(&model.PoolModelMap{}, "idx_pool_model_map_model_cloud"))
	assert.True(t, migrator.HasIndex(&model.PoolModelMap{}, "idx_pool_model_map_model_cloud_region"))
	var regions []string
	require.NoError(t, model.DB.Model(&model.PoolModelMap{}).Distinct("region").Pluck("region", &regions).Error)
	assert.Equal(t, []string{"*"}, regions, "existing mappings become the fallback")
	require.NoError(t, model.DB.Create(&model.PoolModelMap{Model: "claude-x", CloudType: "aws", Region: "eu-west-1", UpstreamModel: "eu.claude-x", Enabled: true}).Error,
		"the old (model, cloud_type) index is gone")
	for _, column := range []string{"quota_group_id", "pool_region"} {
		assert.True(t, migrator.HasColumn(&model.Channel{}, column), column)
	}
	assert.True(t, migrator.HasTable(&model.QuotaGroup{}))
	assert.True(t, migrator.HasTable(&model.QuotaGroupLimit{}))
	assert.Zero(t, loadChannel(t, id).QuotaGroupId, "existing keys are in no group")
	assert.Empty(t, loadChannel(t, id).PoolRegion, "pool_region is not backfilled")
	var burndowns []float64
	require.NoError(t, model.DB.Model(&model.PoolModelMap{}).Distinct("output_burndown").Pluck("output_burndown", &burndowns).Error)
	assert.Equal(t, []float64{1}, burndowns, "existing mappings read output_burndown 1")
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
			var values []int64
			return tx.Raw("SELECT declared_rpm FROM channels WHERE id = ?", id).Scan(&values).Error
		}), "a column grant follows the rename")
	}

	// A build without the rename step ran AutoMigrate: both columns exist.
	require.NoError(t, model.DB.Exec("ALTER TABLE channels ADD COLUMN rpm_limit BIGINT DEFAULT 0").Error)
	require.NoError(t, model.DB.Exec("UPDATE channels SET rpm_limit = 33 WHERE id IN (?, ?)", id, other).Error)
	rerun()
	assert.Equal(t, int64(22), loadChannel(t, id).DeclaredRPM, "a value already in the new column is kept")
	assert.Equal(t, int64(33), loadChannel(t, other).DeclaredRPM, "an empty new column takes the old value")
	rerun()
	assert.Equal(t, int64(33), loadChannel(t, other).DeclaredRPM, "startup stays idempotent")
	views, _ := f.listKeys(t, f.vendorAToken, "")
	assert.Equal(t, int64(111), views[id].TPMStart)
	assert.Equal(t, int64(22), views[id].RPMLimit)
}

// placeholders matches the $n parameters of the contract's statements; each
// appears once, in order, so ? takes its place.
var placeholders = regexp.MustCompile(`\$\d+`)

func TestGatewayPoolGrants(t *testing.T) {
	if !strings.HasPrefix(os.Getenv("TEST_CHANNEL_SQL_DSN"), "postgres") {
		t.Skip("grants and row level security run on PostgreSQL (TEST_CHANNEL_SQL_DSN)")
	}
	f := setupVendorChannelTest(t)
	createKeyStatsTable(t)
	holder := f.uploadOne(t, f.vendorAToken, func() map[string]any {
		c := awsKey("test-key-pool|us-east-1")
		c["tpm_start"], c["rpm_limit"] = 40, 12
		return c
	}())
	standby := f.uploadOne(t, f.vendorBToken, awsKey("test-key-pool|us-east-1"))
	removed := f.uploadOne(t, f.vendorBToken, awsKey("test-key-pool-2|us-east-1"))
	_, response := f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(removed), f.vendorBToken, "")
	require.True(t, response.Success)
	require.True(t, loadChannel(t, standby).PoolStandby)
	createGatewayPoolRole(t)

	t.Run("the recommended full read sees listed holders with the renamed limit columns", func(t *testing.T) {
		fullRead := sqlStatements(contractSQLBlock(t, "WHERE pool_removed_at = 0"))
		require.Len(t, fullRead, 1)
		var rows []struct {
			Id               int
			DeclaredTPMStart int64
			DeclaredRPM      int64
		}
		require.NoError(t, asGatewayPool(func(tx *gorm.DB) error { return tx.Raw(fullRead[0]).Scan(&rows).Error }))
		ids := map[int][2]int64{}
		for _, row := range rows {
			ids[row.Id] = [2]int64{row.DeclaredTPMStart, row.DeclaredRPM}
		}
		assert.Equal(t, map[int][2]int64{holder: {40, 12}}, ids, "no standby, removed or platform row")
	})

	t.Run("12-02 evening: every column of channels and every table is readable", func(t *testing.T) {
		for _, query := range []string{
			"SELECT base_url FROM channels LIMIT 1",
			"SELECT key_fingerprint FROM channels LIMIT 1",
			"SELECT pool_standby FROM channels LIMIT 1",
		} {
			require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
				var value []any
				return tx.Raw(query).Scan(&value).Error
			}), query)
		}
		var ids []int
		require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
			return tx.Raw("SELECT id FROM channels WHERE pool_removed_at = 0 AND pool_standby = false").Scan(&ids).Error
		}))
		assert.Equal(t, []int{holder}, ids, "pool_standby may appear in WHERE; the row filter still applies")
		var users int64
		require.NoError(t, asGatewayPool(func(tx *gorm.DB) error { return tx.Raw("SELECT count(*) FROM users").Scan(&users).Error }))
		assert.Positive(t, users, "users is readable")
	})

	t.Run("the contract's key_stats writes add up counters and overwrite the current values", func(t *testing.T) {
		statements := sqlStatements(contractSQLBlock(t, "INSERT INTO key_stats"))
		require.Len(t, statements, 3)
		state, counters, current := statements[0], statements[1], statements[2]
		require.Contains(t, state, "state_reason")
		require.Contains(t, counters, "key_stats.requests + EXCLUDED.requests")
		require.Contains(t, current, "effective_tpm = EXCLUDED.effective_tpm")
		exec := func(statement string, args ...any) error {
			return asGatewayPool(func(tx *gorm.DB) error {
				return tx.Exec(placeholders.ReplaceAllString(statement, "?"), args...).Error
			})
		}
		now := time.Now().UTC().Truncate(time.Second)
		ms := now.UnixMilli()
		require.NoError(t, exec(state, holder, "active", "", now, nil, ms))
		for replica := range 2 {
			require.NoError(t, exec(counters, holder, 10, 1, 2, 100, 200, 3, 4, 0.5, 1, now.Add(time.Duration(replica)*time.Second), ms+int64(replica)))
		}
		require.NoError(t, exec(current, holder, 60, 900, 300, 40, 2, 1, nil, ms))
		require.NoError(t, exec(current, holder, 80, 1200, 310, 41, 3, 0, now.Add(time.Minute), ms-1000))
		require.NoError(t, exec(state, holder, "cooling", "rate_limited", now, nil, ms))

		var row struct {
			State              string
			StateReason        string
			Requests           int64
			RateLimited        int64
			ErrorsTotal        int64
			InputTokens        int64
			CooldownCount      int64
			ListCostUsd        float64
			RampPct            int64
			EffectiveTPM       int64
			LastMinRequests    int64
			LastMinRateLimited int64
			LastMinErrors      int64
			AtMs               int64
			ActiveAt           *time.Time
		}
		require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
			return tx.Raw(`SELECT state, state_reason, requests, rate_limited, errors_total, input_tokens, cooldown_count, list_cost_usd,
				ramp_pct, effective_tpm, last_min_requests, last_min_rate_limited, last_min_errors, at_ms, active_at
				FROM key_stats WHERE channel_id = ?`, holder).Scan(&row).Error
		}))
		assert.Equal(t, "cooling", row.State)
		assert.Equal(t, "rate_limited", row.StateReason)
		assert.Equal(t, []int64{20, 2, 4, 200, 2}, []int64{row.Requests, row.RateLimited, row.ErrorsTotal, row.InputTokens, row.CooldownCount}, "two replicas' increments add up")
		assert.InDelta(t, 1.0, row.ListCostUsd, 1e-9)
		assert.Equal(t, []int64{80, 1200, 41, 3, 0}, []int64{row.RampPct, row.EffectiveTPM, row.LastMinRequests, row.LastMinRateLimited, row.LastMinErrors},
			"the current values are overwritten, even by a write with a smaller at_ms")
		assert.Equal(t, ms, row.AtMs, "at_ms is the last write's time")
		require.NotNil(t, row.ActiveAt)

		views, _ := f.listKeys(t, f.vendorAToken, "")
		assert.Equal(t, int64(1200), views[holder].EffectiveTPM)
		assert.Equal(t, int64(41), views[holder].RPMUsedLastMinute)
		assert.Equal(t, int64(20), views[holder].RequestsTotal)

		var deleted int64
		require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
			result := tx.Exec("DELETE FROM key_stats WHERE channel_id = ?", holder)
			deleted = result.RowsAffected
			return result.Error
		}), "12-02 evening: the gateway may delete key_stats rows")
		assert.Equal(t, int64(1), deleted)
	})

	t.Run("writes to channels reach only the rows the gateway can see", func(t *testing.T) {
		affected := func(query string, args ...any) int64 {
			t.Helper()
			var rows int64
			require.NoError(t, asGatewayPoolRollback(func(tx *gorm.DB) error {
				result := tx.Exec(query, args...)
				rows = result.RowsAffected
				return result.Error
			}), query)
			return rows
		}
		assert.Equal(t, int64(1), affected("UPDATE channels SET status = 2 WHERE id = ?", holder), "a visible row can be updated")
		assert.Equal(t, int64(1), affected("DELETE FROM channels WHERE id = ?", holder), "a visible row can be deleted")
		for name, id := range map[string]int{"platform": f.platformID, "standby": standby} {
			assert.Zero(t, affected("UPDATE channels SET status = 2 WHERE id = ?", id), name)
			assert.Zero(t, affected("DELETE FROM channels WHERE id = ?", id), name)
		}
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, holder).Status, "the rolled back update left nothing")

		for _, query := range []string{
			"INSERT INTO channels (name, supplier_id, pool_standby) VALUES ('gw-insert', 0, false)",
			"INSERT INTO channels (name, supplier_id, pool_standby) VALUES ('gw-insert', 1, true)",
			"UPDATE channels SET supplier_id = 0 WHERE id = " + strconv.Itoa(holder),
		} {
			err := asGatewayPoolRollback(func(tx *gorm.DB) error { return tx.Exec(query).Error })
			require.Error(t, err, query)
			assert.Contains(t, err.Error(), "row-level security policy", query)
		}
	})

	t.Run("tables created later are readable and writable without another grant", func(t *testing.T) {
		require.NoError(t, model.DB.Exec("CREATE TABLE gw_default_privileges_probe (id BIGSERIAL PRIMARY KEY, note TEXT NOT NULL DEFAULT '')").Error)
		t.Cleanup(func() { require.NoError(t, model.DB.Exec("DROP TABLE IF EXISTS gw_default_privileges_probe").Error) })
		require.NoError(t, asGatewayPool(func(tx *gorm.DB) error {
			for _, statement := range []string{
				"INSERT INTO gw_default_privileges_probe (note) VALUES ('a')", // nextval needs the sequence default privilege
				"UPDATE gw_default_privileges_probe SET note = 'b'",
				"DELETE FROM gw_default_privileges_probe",
			} {
				if err := tx.Exec(statement).Error; err != nil {
					return err
				}
			}
			var count int64
			return tx.Raw("SELECT count(*) FROM gw_default_privileges_probe").Scan(&count).Error
		}))
	})

	t.Run("TRUNCATE and CREATE stay refused", func(t *testing.T) {
		for _, query := range []string{
			"TRUNCATE key_stats",
			"CREATE TABLE public.gw_create_probe (id BIGINT)",
		} {
			err := asGatewayPoolRollback(func(tx *gorm.DB) error { return tx.Exec(query).Error })
			require.Error(t, err, query)
			assert.Contains(t, err.Error(), "permission denied", query)
		}
	})
}
