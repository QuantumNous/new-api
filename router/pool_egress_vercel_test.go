package router

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Internal suppliers, the egress proxy of their keys and the Vercel AI
// Gateway channel type (docs/vendor-pool-pg-contract.md, "变更记录", 12-03
// 内部供应商与 Vercel). Every proxy URL here is made up.

const (
	testEgress      = "http://egress-user:egress-pass@proxy.example:8080"
	testEgressHost  = "http://proxy.example:8080"
	testEgressMoved = "socks5://egress-user:egress-pass@proxy-b.example:1080"
)

// assertNoEgress checks a response body for the proxy URL, its credentials
// and its ciphertext.
func assertNoEgress(t *testing.T, body string) {
	t.Helper()
	for _, fragment := range []string{"egress-user", "egress-pass", common.PoolKeyPrefix, "pool_egress"} {
		assert.NotContains(t, body, fragment)
	}
}

func storedEgress(t *testing.T, id int) string {
	t.Helper()
	stored := loadChannel(t, id).PoolEgress
	if stored == "" {
		return ""
	}
	require.True(t, common.IsEncryptedPoolKey(stored), "an egress proxy is stored encrypted")
	plain, err := common.DecryptPoolKey(stored)
	require.NoError(t, err)
	return plain
}

func assertRefusedEgress(t *testing.T, response vendorResponse, prefix, what string) {
	t.Helper()
	assert.False(t, response.Success, what)
	assert.True(t, strings.HasPrefix(response.Message, prefix), "%s: %s", what, response.Message)
	assertNoEgress(t, response.Message)
}

func anthropicKey(key string, fields map[string]any) map[string]any {
	channel := map[string]any{"type": constant.ChannelTypeAnthropic, "key": key}
	for name, value := range fields {
		channel[name] = value
	}
	return channel
}

func supplierByCode(code string) (*model.Supplier, error) {
	var supplier model.Supplier
	err := model.DB.First(&supplier, "code = ?", code).Error
	return &supplier, err
}

// createSupplier calls POST /api/pool/suppliers.
func (f *vendorFixture) createSupplier(t *testing.T, token, body string) (vendorResponse, model.Supplier) {
	t.Helper()
	recorder, response := f.call(t, http.MethodPost, "/api/pool/suppliers", token, body)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var supplier model.Supplier
	if response.Success {
		require.NoError(t, common.Unmarshal(response.Data, &supplier))
	}
	return response, supplier
}

// grantSensitiveWrite gives the fixture's plain admin the channel sensitive
// write permission, so it differs from root only by role.
func (f *vendorFixture) grantSensitiveWrite(t *testing.T) {
	t.Helper()
	var admin model.User
	require.NoError(t, model.DB.First(&admin, "username = ?", "vendor-test-admin").Error)
	require.NoError(t, authz.SetUserPermissions(admin.Id, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionRead: true, authz.ActionOperate: true, authz.ActionWrite: true, authz.ActionSensitiveWrite: true},
	}))
}

func TestInternalSuppliers(t *testing.T) {
	f := setupVendorChannelTest(t)

	t.Run("migration marks the built-in supplier and can run again", func(t *testing.T) {
		assert.True(t, f.internal.IsInternal)
		assert.False(t, f.supplierA.IsInternal)
		// An upgraded database: the row is there, the mark is not.
		require.NoError(t, model.DB.Model(&model.Supplier{}).Where("id = ?", f.internal.Id).UpdateColumn("is_internal", false).Error)
		for range 2 {
			require.NoError(t, model.EnsureInternalSupplier(model.DB))
		}
		internal, err := model.GetInternalSupplier()
		require.NoError(t, err)
		assert.True(t, internal.IsInternal)
		assert.Equal(t, f.internal.Id, internal.Id)
		external, err := model.GetSupplierByID(f.supplierA.Id)
		require.NoError(t, err)
		assert.False(t, external.IsInternal, "no other supplier is marked")
	})

	t.Run("only root creates an internal supplier", func(t *testing.T) {
		f.grantSensitiveWrite(t)
		response, _ := f.createSupplier(t, f.adminToken, `{"code":"internal-admin","name":"x","is_internal":true}`)
		assert.False(t, response.Success, "an admin with sensitive write is not root")
		var count int64
		require.NoError(t, model.DB.Model(&model.Supplier{}).Where("code = ?", "internal-admin").Count(&count).Error)
		assert.Zero(t, count)

		response, external := f.createSupplier(t, f.adminToken, `{"code":"external-admin","name":"x"}`)
		require.True(t, response.Success, response.Message)
		assert.False(t, external.IsInternal)
		response, external = f.createSupplier(t, f.adminToken, `{"code":"external-admin-2","name":"x","is_internal":false}`)
		require.True(t, response.Success, response.Message)
		assert.False(t, external.IsInternal)

		response, internal := f.createSupplier(t, f.rootToken, `{"code":"internal-vercel","name":"Vercel","is_internal":true}`)
		require.True(t, response.Success, response.Message)
		assert.True(t, internal.IsInternal)

		recorder, response := f.call(t, http.MethodGet, "/api/pool/suppliers", f.adminToken, "")
		require.True(t, response.Success, recorder.Body.String())
		var listed []model.Supplier
		require.NoError(t, common.Unmarshal(response.Data, &listed))
		marks := map[string]bool{}
		for _, supplier := range listed {
			marks[supplier.Code] = supplier.IsInternal
		}
		assert.Equal(t, map[string]bool{"internal": true, "internal-vercel": true, "supplier-a": false, "supplier-b": false,
			"external-admin": false, "external-admin-2": false}, marks)
		assert.Contains(t, recorder.Body.String(), `"is_internal":true`)
	})

	t.Run("is_internal never changes", func(t *testing.T) {
		internal, err := supplierByCode("internal-vercel")
		require.NoError(t, err)
		for _, test := range []struct {
			id   int
			body string
		}{
			{internal.Id, `{"is_internal":false}`},
			{f.supplierA.Id, `{"is_internal":true}`},
			{f.supplierA.Id, `{"name":"renamed","is_internal":true}`},
		} {
			_, response := f.call(t, http.MethodPut, "/api/pool/suppliers/"+strconv.Itoa(test.id), f.rootToken, test.body)
			assert.False(t, response.Success, test.body)
			assert.Contains(t, response.Message, "is_internal", test.body)
		}
		stored, err := model.GetSupplierByID(f.supplierA.Id)
		require.NoError(t, err)
		assert.False(t, stored.IsInternal)
		assert.Equal(t, "A", stored.Name, "a refused update writes nothing")
		stored, err = model.GetSupplierByID(internal.Id)
		require.NoError(t, err)
		assert.True(t, stored.IsInternal)

		// The same value is not a change.
		_, response := f.call(t, http.MethodPut, "/api/pool/suppliers/"+strconv.Itoa(internal.Id), f.rootToken,
			`{"name":"Vercel accounts","is_internal":true}`)
		require.True(t, response.Success, response.Message)
		stored, err = model.GetSupplierByID(internal.Id)
		require.NoError(t, err)
		assert.Equal(t, "Vercel accounts", stored.Name)
		assert.True(t, stored.IsInternal)
	})

	t.Run("no vendor acts for any internal supplier", func(t *testing.T) {
		internal, err := supplierByCode("internal-vercel")
		require.NoError(t, err)
		_, response := f.call(t, http.MethodPost, "/api/pool/supplier_users", f.rootToken,
			`{"user_id":`+strconv.Itoa(f.unbound.Id)+`,"supplier_id":`+strconv.Itoa(internal.Id)+`}`)
		assert.False(t, response.Success, "a vendor cannot be bound to a new internal supplier")
		supplierID, err := model.GetUserSupplierID(f.unbound.Id)
		require.NoError(t, err)
		assert.Zero(t, supplierID)

		// A binding that got there some other way opens nothing.
		id := f.uploadOne(t, f.rootToken, anthropicKey("sk-ant-api03-test-key-internal-vendor", map[string]any{"supplier_id": internal.Id}))
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", f.unbound.Id).UpdateColumn("supplier_id", internal.Id).Error)
		t.Cleanup(func() {
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", f.unbound.Id).UpdateColumn("supplier_id", 0).Error)
		})
		for _, route := range [][2]string{
			{http.MethodGet, "/api/channel/?p=1&page_size=10"}, {http.MethodGet, "/api/channel/" + strconv.Itoa(id)},
			{http.MethodGet, "/api/supplier/summary"},
		} {
			recorder, _ := f.call(t, route[0], route[1], f.unboundToken, "")
			assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", route[0], route[1])
			assertNoVendorKey(t, recorder.Body.String())
		}
	})
}

func TestSupplierKeyEgress(t *testing.T) {
	f := setupVendorChannelTest(t)
	response, internal := f.createSupplier(t, f.rootToken, `{"code":"internal-vercel","name":"Vercel","is_internal":true}`)
	require.True(t, response.Success, response.Message)

	t.Run("a key of an internal supplier takes an egress proxy", func(t *testing.T) {
		// channel.supplier_id absent is the built-in internal supplier.
		id := f.uploadOne(t, f.rootToken, anthropicKey("sk-ant-api03-test-key-egress-1", map[string]any{"egress": "  " + testEgress + "/\n"}))
		stored := loadChannel(t, id)
		assert.Equal(t, f.internal.Id, stored.SupplierId)
		assert.Equal(t, testEgress, storedEgress(t, id))
		assert.NotContains(t, stored.PoolEgress, "proxy.example", "the column holds ciphertext only")
		assert.Empty(t, stored.GetSetting().Proxy, "the original proxy setting stays empty")

		other := f.uploadOne(t, f.rootToken, anthropicKey("sk-ant-api03-test-key-egress-2",
			map[string]any{"supplier_id": internal.Id, "egress": testEgress}))
		assert.Equal(t, testEgress, storedEgress(t, other), "another internal supplier, the same proxy")
		assert.NotEqual(t, stored.PoolEgress, loadChannel(t, other).PoolEgress, "each row has its own ciphertext")

		none := f.uploadOne(t, f.rootToken, anthropicKey("sk-ant-api03-test-key-egress-none", nil))
		assert.Equal(t, "", loadChannel(t, none).PoolEgress, "an internal key may have none yet")

		views := f.adminKeyViews(t)
		assert.Equal(t, testEgressHost, views[id]["egress_host"])
		assert.Equal(t, true, views[id]["has_egress"])
		assert.Equal(t, true, views[id]["supplier_is_internal"])
		assert.Equal(t, "", views[none]["egress_host"])
		assert.Equal(t, false, views[none]["has_egress"])
		assert.Equal(t, true, views[none]["supplier_is_internal"])
	})

	t.Run("a batch writes the proxy to every key", func(t *testing.T) {
		batch := anthropicKey("sk-ant-api03-test-key-batch-a\nsk-ant-api03-test-key-batch-b", map[string]any{"egress": testEgress})
		response, data, body := f.upload(t, f.rootToken, "batch", batch)
		require.True(t, response.Success, body)
		require.Len(t, data.IDs, 2, body)
		assertNoEgress(t, body)
		for _, id := range data.IDs {
			assert.Equal(t, testEgress, storedEgress(t, id))
		}
	})

	t.Run("an invalid proxy refuses the whole request", func(t *testing.T) {
		var before int64
		require.NoError(t, countChannels(&before))
		for _, egress := range []string{"proxy.example:8080", "ftp://proxy.example", "http://egress-user:egress-pass@proxy.example:8080/path",
			"http://proxy.example:8080?a=1", "http://proxy.example:8080#x", "http://"} {
			response, _, _ := f.upload(t, f.rootToken, "single", anthropicKey("sk-ant-api03-test-key-bad-egress", map[string]any{"egress": egress}))
			assertRefusedEgress(t, response, "invalid_egress", egress)
		}
		var after int64
		require.NoError(t, countChannels(&after))
		assert.Equal(t, before, after, "nothing is created")
	})

	t.Run("a key of an external supplier takes one too", func(t *testing.T) {
		withEgress := awsKey("test-key-ext-egress|us-east-1")
		withEgress["supplier_id"], withEgress["egress"] = f.supplierA.Id, testEgress
		id := f.uploadOne(t, f.rootToken, withEgress)
		assert.Equal(t, testEgress, storedEgress(t, id))
		assert.Empty(t, loadChannel(t, id).GetSetting().Proxy, "the original proxy setting stays empty")

		// Several keys may share one proxy; an admin may name a private one.
		shared := awsKey("test-key-ext-egress-2|us-east-1")
		shared["supplier_id"], shared["egress"] = f.supplierA.Id, testEgress
		assert.Equal(t, testEgress, storedEgress(t, f.uploadOne(t, f.rootToken, shared)))
		private := awsKey("test-key-ext-egress-3|us-east-1")
		private["supplier_id"], private["egress"] = f.supplierA.Id, "http://10.0.0.7:3128"
		assert.Equal(t, "http://10.0.0.7:3128", storedEgress(t, f.uploadOne(t, f.rootToken, private)))

		var before int64
		require.NoError(t, countChannels(&before))
		withEgress["key"], withEgress["egress"] = "test-key-ext-bad|us-east-1", "not a url"
		response, _, _ := f.upload(t, f.rootToken, "single", withEgress)
		assertRefusedEgress(t, response, "invalid_egress", "admin, external supplier, invalid")
		var after int64
		require.NoError(t, countChannels(&after))
		assert.Equal(t, before, after)

		// An empty one is no proxy; one may be added later, and cleared.
		empty := awsKey("test-key-ext-empty|us-east-1")
		empty["supplier_id"], empty["egress"] = f.supplierA.Id, "  "
		none := f.uploadOne(t, f.rootToken, empty)
		assert.Equal(t, "", loadChannel(t, none).PoolEgress)
		response = f.put(t, f.rootToken, none, `"egress":"`+testEgress+`"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, testEgress, storedEgress(t, none))
		views := f.adminKeyViews(t)
		assert.Equal(t, testEgressHost, views[none]["egress_host"])
		assert.Equal(t, true, views[none]["has_egress"])
		assert.Equal(t, false, views[none]["supplier_is_internal"])
		response = f.put(t, f.rootToken, none, `"name":"ext-renamed","egress":""`)
		require.True(t, response.Success, response.Message)
		views = f.adminKeyViews(t)
		assert.Equal(t, "", views[none]["egress_host"])
		assert.Equal(t, false, views[none]["has_egress"])
	})

	t.Run("a vendor sets the proxy of its own keys", func(t *testing.T) {
		withEgress := awsKey("test-key-vendor-egress|us-east-1")
		withEgress["egress"] = " " + testEgress + "/ "
		response, data, body := f.upload(t, f.vendorAToken, "single", withEgress)
		require.True(t, response.Success, body)
		require.Len(t, data.IDs, 1, body)
		assertNoEgress(t, body)
		id := data.IDs[0]
		assert.Equal(t, testEgress, storedEgress(t, id))
		assert.NotContains(t, loadChannel(t, id).PoolEgress, "proxy.example", "the column holds ciphertext only")

		// The vendor sees where its key leaves from, never the credentials.
		for _, path := range []string{"/api/channel/?p=1&page_size=100", "/api/channel/" + strconv.Itoa(id), "/api/channel/search?keyword=upload"} {
			recorder, _ := f.call(t, http.MethodGet, path, f.vendorAToken, "")
			require.Equal(t, http.StatusOK, recorder.Code, path)
			assertNoEgress(t, recorder.Body.String())
			assert.Contains(t, recorder.Body.String(), `"egress_host":"`+testEgressHost+`"`, path)
			assert.Contains(t, recorder.Body.String(), `"has_egress":true`, path)
			assert.NotContains(t, recorder.Body.String(), "supplier_is_internal", path)
		}

		// A vendor edit needs no further permission: keep, replace, clear.
		ciphertext := loadChannel(t, id).PoolEgress
		response = f.put(t, f.vendorAToken, id, `"name":"vendor-renamed"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, ciphertext, loadChannel(t, id).PoolEgress, "an edit without the field keeps it")
		rev := poolRevOf(t, id)
		response = f.put(t, f.vendorAToken, id, `"egress":"`+testEgressMoved+`"`)
		require.True(t, response.Success, response.Message)
		assertNoEgress(t, string(response.Data))
		assert.Equal(t, testEgressMoved, storedEgress(t, id))
		assert.Greater(t, poolRevOf(t, id), rev, "the gateway sees the row change")
		response = f.put(t, f.vendorAToken, id, `"egress":""`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, "", loadChannel(t, id).PoolEgress)

		// A batch writes the same proxy to every key.
		batch := awsKey("test-key-vendor-batch-a|us-east-1\ntest-key-vendor-batch-b|us-east-1")
		batch["egress"] = testEgress
		response, data, body = f.upload(t, f.vendorAToken, "batch", batch)
		require.True(t, response.Success, body)
		require.Len(t, data.IDs, 2, body)
		for _, batchID := range data.IDs {
			assert.Equal(t, testEgress, storedEgress(t, batchID))
		}

		// Malformed, or pointing into a private network: the whole request is refused.
		var before int64
		require.NoError(t, countChannels(&before))
		for _, egress := range []string{"proxy.example:8080", "ftp://proxy.example", "http://proxy.example:8080/path",
			"http://egress-user:egress-pass@10.0.0.7:3128", "http://127.0.0.1:8080", "http://localhost:3128", "http://jump.internal:3128"} {
			bad := awsKey("test-key-vendor-bad-egress|us-east-1")
			bad["egress"] = egress
			response, _, _ := f.upload(t, f.vendorAToken, "single", bad)
			assertRefusedEgress(t, response, "invalid_egress", egress)
			assertRefusedEgress(t, f.put(t, f.vendorAToken, id, `"egress":"`+egress+`"`), "invalid_egress", "edit: "+egress)
		}
		var after int64
		require.NoError(t, countChannels(&after))
		assert.Equal(t, before, after, "nothing is created")
		assert.Equal(t, "", loadChannel(t, id).PoolEgress, "a refused edit writes nothing")

		// Another vendor's key is out of reach as before.
		response = f.put(t, f.vendorBToken, id, `"egress":"`+testEgress+`"`)
		assert.False(t, response.Success)
		assert.Equal(t, "", loadChannel(t, id).PoolEgress)
	})

	t.Run("an edit keeps, replaces or clears the proxy", func(t *testing.T) {
		id := f.uploadOne(t, f.rootToken, anthropicKey("sk-ant-api03-test-key-edit", map[string]any{"egress": testEgress}))
		ciphertext := loadChannel(t, id).PoolEgress

		response := f.put(t, f.rootToken, id, `"name":"renamed","tpm_limit":5`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, ciphertext, loadChannel(t, id).PoolEgress, "an edit without the field keeps it")
		assertNoEgress(t, string(response.Data))

		response = f.put(t, f.rootToken, id, `"egress":null`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, ciphertext, loadChannel(t, id).PoolEgress, "null is not sent")

		response = f.put(t, f.rootToken, id, `"egress":" `+testEgress+`/ "`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, ciphertext, loadChannel(t, id).PoolEgress, "the same proxy is not written again")
		rev := poolRevOf(t, id)

		response = f.put(t, f.rootToken, id, `"egress":"`+testEgressMoved+`"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, testEgressMoved, storedEgress(t, id))
		assertNoEgress(t, string(response.Data))
		assert.Greater(t, poolRevOf(t, id), rev, "the gateway sees the row change")
		assert.Equal(t, "socks5://proxy-b.example:1080", f.adminKeyViews(t)[id]["egress_host"])

		assertRefusedEgress(t, f.put(t, f.rootToken, id, `"egress":"http://proxy.example:8080/path"`), "invalid_egress", "invalid edit")
		assert.Equal(t, testEgressMoved, storedEgress(t, id))

		response = f.put(t, f.rootToken, id, `"egress":""`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, "", loadChannel(t, id).PoolEgress, "an empty one clears it")
		assert.Equal(t, false, f.adminKeyViews(t)[id]["has_egress"])
	})

	t.Run("changing the proxy needs channel sensitive write", func(t *testing.T) {
		id := f.uploadOne(t, f.rootToken, anthropicKey("sk-ant-api03-test-key-perm", map[string]any{"egress": testEgress}))
		ciphertext := loadChannel(t, id).PoolEgress

		// The plain admin cannot upload at all: POST needs the permission.
		recorder, _ := f.call(t, http.MethodPost, "/api/channel/", f.adminToken,
			`{"mode":"single","channel":{"name":"x","type":14,"key":"sk-ant-api03-test-key-perm-2","egress":"`+testEgress+`"}}`)
		assert.Equal(t, http.StatusForbidden, recorder.Code, "a new key with a proxy")

		for _, fields := range []string{`"egress":"` + testEgressMoved + `"`, `"egress":""`, `"name":"x","egress":"` + testEgressMoved + `"`} {
			response := f.put(t, f.adminToken, id, fields)
			assert.False(t, response.Success, fields)
			assert.Contains(t, response.Message, "changing egress requires the channel sensitive write permission", fields)
			assertNoEgress(t, response.Message)
		}
		stored := loadChannel(t, id)
		assert.Equal(t, ciphertext, stored.PoolEgress)
		assert.Equal(t, "upload", stored.Name, "a refused edit writes nothing")

		// The same proxy re-sent is no change, so the rest of the edit goes through.
		response := f.put(t, f.adminToken, id, `"name":"admin-renamed","egress":"`+testEgress+`/"`)
		require.True(t, response.Success, response.Message)
		stored = loadChannel(t, id)
		assert.Equal(t, "admin-renamed", stored.Name)
		assert.Equal(t, ciphertext, stored.PoolEgress)
		response = f.put(t, f.adminToken, id, `"name":"admin-renamed-2"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, ciphertext, loadChannel(t, id).PoolEgress)

		// Adding one to a key that has none is a change too.
		none := f.uploadOne(t, f.rootToken, anthropicKey("sk-ant-api03-test-key-perm-none", nil))
		response = f.put(t, f.adminToken, none, `"egress":"`+testEgress+`"`)
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "changing egress")
		assert.Equal(t, "", loadChannel(t, none).PoolEgress)
		response = f.put(t, f.adminToken, none, `"name":"none-renamed","egress":""`)
		require.True(t, response.Success, response.Message)

		f.grantSensitiveWrite(t)
		response = f.put(t, f.adminToken, id, `"egress":"`+testEgressMoved+`"`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, testEgressMoved, storedEgress(t, id))
	})

	t.Run("no response carries the proxy URL", func(t *testing.T) {
		id := f.uploadOne(t, f.rootToken, anthropicKey("sk-ant-api03-test-key-view", map[string]any{"egress": testEgress}))
		for _, path := range []string{"/api/pool/keys?p=1&page_size=100", "/api/channel/?p=1&page_size=100", "/api/channel/" + strconv.Itoa(id),
			"/api/channel/search?keyword=upload", "/api/pool/suppliers"} {
			recorder, _ := f.call(t, http.MethodGet, path, f.rootToken, "")
			require.Equal(t, http.StatusOK, recorder.Code, path)
			assertNoEgress(t, recorder.Body.String())
		}
		recorder, _ := f.call(t, http.MethodPost, "/api/channel/"+strconv.Itoa(id)+"/key", f.rootToken, "")
		assertNoEgress(t, recorder.Body.String())
		// The model itself never serializes the column.
		stored := loadChannel(t, id)
		require.NotEmpty(t, stored.PoolEgress)
		stored.Key = ""
		raw, err := common.Marshal(stored)
		require.NoError(t, err)
		assertNoEgress(t, string(raw))
	})
}

func TestVercelSupplierKeys(t *testing.T) {
	f := setupVendorChannelTest(t)
	vercelKey := func(key string, fields map[string]any) map[string]any {
		channel := map[string]any{"type": constant.ChannelTypeVercelAIGateway, "key": key, "models": "claude-v"}
		for name, value := range fields {
			channel[name] = value
		}
		return channel
	}

	// The type is held back (12-04): the default list does not have it, so
	// neither a vendor nor root can add such a key until it is allowed.
	t.Run("refused by default", func(t *testing.T) {
		for _, token := range []string{f.vendorAToken, f.rootToken} {
			response, _, _ := f.upload(t, token, "single", vercelKey("test-key-vercel-held", nil))
			assert.False(t, response.Success)
			assert.Contains(t, response.Message, "not allowed")
		}
	})
	t.Setenv("VENDOR_ALLOWED_CHANNEL_TYPES", "33,3,41,14,1001")

	t.Run("pool_model_map takes cloud_type vercel", func(t *testing.T) {
		response, _, _ := f.upload(t, f.vendorAToken, "single", vercelKey("test-key-vercel-early", nil))
		assert.False(t, response.Success, "no mapping yet")

		_, response = f.call(t, http.MethodPost, "/api/pool/model_map", f.rootToken,
			`{"model":"claude-v","cloud_type":"vercel","upstream_model":"anthropic/claude-v"}`)
		require.True(t, response.Success, response.Message)
		var entry model.PoolModelMap
		require.NoError(t, common.Unmarshal(response.Data, &entry))
		assert.Equal(t, model.PoolCloudVercel, entry.CloudType)
		assert.Equal(t, model.PoolModelMapAnyRegion, entry.Region)

		_, response = f.call(t, http.MethodPost, "/api/pool/model_map", f.rootToken,
			`{"model":"claude-v","cloud_type":"vercel-ai","upstream_model":"x"}`)
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "vercel")
	})

	t.Run("vendors and admins upload Vercel keys", func(t *testing.T) {
		id := f.uploadOne(t, f.vendorAToken, vercelKey(" test-key-vercel-a\n", map[string]any{
			"base_url": "https://evil.example", "settings": `{"azure_resource":"evil"}`}))
		stored := loadChannel(t, id)
		assert.Equal(t, constant.ChannelTypeVercelAIGateway, stored.Type)
		assert.Equal(t, f.supplierA.Id, stored.SupplierId)
		assert.Equal(t, "test-key-vercel-a", storedPlainKey(t, id))
		assert.Equal(t, "", storedBaseURL(t, id), "the address is the gateway's, never the vendor's")
		assert.Contains(t, []string{"", "{}"}, stored.OtherSettings, "Vercel has no settings")
		assert.Equal(t, "", stored.PoolRegion, "Vercel has no region")
		assert.Equal(t, "claude-v", stored.Models)

		response, _, _ := f.upload(t, f.vendorAToken, "single", vercelKey("test key vercel", nil))
		assert.False(t, response.Success, "a key with a space")
		response, _, _ = f.upload(t, f.vendorAToken, "single", vercelKey("test-key-vercel-b", map[string]any{"models": "claude-x"}))
		assert.False(t, response.Success, "claude-x has no vercel mapping")

		internal := f.uploadOne(t, f.rootToken, vercelKey("test-key-vercel-internal", map[string]any{"egress": testEgress}))
		assert.Equal(t, f.internal.Id, loadChannel(t, internal).SupplierId)
		assert.Equal(t, testEgress, storedEgress(t, internal))

		views := f.adminKeyViews(t)
		assert.Equal(t, float64(constant.ChannelTypeVercelAIGateway), views[id]["type"])
		assert.Equal(t, testEgressHost, views[internal]["egress_host"])

		recorder, _ := f.call(t, http.MethodGet, "/api/channel/?p=1&page_size=100", f.vendorAToken, "")
		require.Equal(t, http.StatusOK, recorder.Code)
		assertNoVendorKey(t, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), `"type":1001`)
	})

	t.Run("a quota group takes cloud_type vercel", func(t *testing.T) {
		_, response := f.call(t, http.MethodPost, "/api/supplier/quota_groups", f.vendorAToken, `{"name":"vercel-account","cloud_type":"vercel"}`)
		require.True(t, response.Success, response.Message)
	})

	t.Run("VENDOR_ALLOWED_CHANNEL_TYPES still decides", func(t *testing.T) {
		t.Setenv("VENDOR_ALLOWED_CHANNEL_TYPES", "33,3,41,14")
		response, _, _ := f.upload(t, f.vendorAToken, "single", vercelKey("test-key-vercel-env", nil))
		assert.False(t, response.Success, "the deployed list without 1001 refuses it")
		t.Setenv("VENDOR_ALLOWED_CHANNEL_TYPES", "33,3,41,14,1001")
		f.uploadOne(t, f.vendorAToken, vercelKey("test-key-vercel-env", nil))
	})

	t.Run("a platform channel cannot have the type", func(t *testing.T) {
		var before int64
		require.NoError(t, countChannels(&before))
		recorder, response := f.call(t, http.MethodPost, "/api/channel/", f.rootToken,
			`{"mode":"single","channel":{"supplier_id":0,"name":"platform-vercel","type":1001,"key":"test-platform-key-vercel","models":"claude-v","group":"default"}}`)
		assert.False(t, recorder.Code == http.StatusOK && response.Success, recorder.Body.String())
		var after int64
		require.NoError(t, countChannels(&after))
		assert.Equal(t, before, after)

		recorder, response = f.call(t, http.MethodPut, "/api/channel/", f.rootToken, `{"id":`+strconv.Itoa(f.platformID)+`,"type":1001}`)
		assert.False(t, recorder.Code == http.StatusOK && response.Success, recorder.Body.String())
		assert.Equal(t, 1, loadChannel(t, f.platformID).Type)
	})
}

// An OpenRouter key is ours only (12-07): a key of an internal supplier is
// accepted whatever VENDOR_ALLOWED_CHANNEL_TYPES says; a vendor's, or an
// admin's for an external supplier, is refused until 20 is allowed.
func TestOpenRouterSupplierKeys(t *testing.T) {
	f := setupVendorChannelTest(t)
	openRouterKey := func(key string, fields map[string]any) map[string]any {
		channel := map[string]any{"type": constant.ChannelTypeOpenRouter, "key": key, "models": "claude-o"}
		for name, value := range fields {
			channel[name] = value
		}
		return channel
	}
	_, response := f.call(t, http.MethodPost, "/api/pool/model_map", f.rootToken,
		`{"model":"claude-o","cloud_type":"openrouter","upstream_model":"anthropic/claude-o"}`)
	require.True(t, response.Success, response.Message)
	var entry model.PoolModelMap
	require.NoError(t, common.Unmarshal(response.Data, &entry))
	assert.Equal(t, model.PoolCloudOpenRouter, entry.CloudType)
	assert.Equal(t, model.PoolModelMapAnyRegion, entry.Region)

	t.Run("a key of an internal supplier is accepted", func(t *testing.T) {
		id := f.uploadOne(t, f.rootToken, openRouterKey(" sk-or-v1-test-key-internal-0001\n", map[string]any{
			"egress": testEgress, "base_url": "https://evil.example", "settings": `{"azure_resource":"evil"}`}))
		stored := loadChannel(t, id)
		assert.Equal(t, constant.ChannelTypeOpenRouter, stored.Type)
		assert.Equal(t, f.internal.Id, stored.SupplierId)
		assert.Equal(t, "sk-or-v1-test-key-internal-0001", storedPlainKey(t, id))
		assert.Equal(t, "", storedBaseURL(t, id), "the address is the gateway's")
		assert.Contains(t, []string{"", "{}"}, stored.OtherSettings, "OpenRouter has no settings")
		assert.Equal(t, "", stored.PoolRegion, "OpenRouter has no region")
		assert.Equal(t, testEgress, storedEgress(t, id))
		assert.Equal(t, float64(constant.ChannelTypeOpenRouter), f.adminKeyViews(t)[id]["type"])

		response, data, _ := f.upload(t, f.rootToken, "single", openRouterKey("test-key-not-openrouter-0001", nil))
		_ = response
		assert.Nil(t, data.ID, "a key without the sk-or- prefix is not created")
	})

	t.Run("a vendor cannot upload one", func(t *testing.T) {
		response, _, _ := f.upload(t, f.vendorAToken, "single", openRouterKey("sk-or-v1-test-key-vendor-0001", nil))
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "not allowed")
		assert.NotContains(t, response.Message, ",20", "the type is not named as allowed to a vendor")
	})

	t.Run("an admin cannot upload one for an external supplier", func(t *testing.T) {
		response, _, _ := f.upload(t, f.rootToken, "single",
			openRouterKey("sk-or-v1-test-key-external-0001", map[string]any{"supplier_id": f.supplierA.Id}))
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "not allowed")
	})

	t.Run("VENDOR_ALLOWED_CHANNEL_TYPES opens it to vendors", func(t *testing.T) {
		t.Setenv("VENDOR_ALLOWED_CHANNEL_TYPES", "33,3,41,14,20")
		id := f.uploadOne(t, f.vendorAToken, openRouterKey("sk-or-v1-test-key-vendor-0002", nil))
		assert.Equal(t, f.supplierA.Id, loadChannel(t, id).SupplierId)
	})

	t.Run("no response carries the key", func(t *testing.T) {
		recorder, _ := f.call(t, http.MethodGet, "/api/pool/keys?p=1&page_size=100", f.rootToken, "")
		require.Equal(t, http.StatusOK, recorder.Code)
		assert.NotContains(t, recorder.Body.String(), "sk-or-v1-test-key")
	})
}
