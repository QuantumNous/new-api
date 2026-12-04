package router

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The egress proxy list of an external supplier (PUT
// /api/pool/suppliers/:id/egress, docs/vendor-pool-pg-contract.md 12-04):
// root only, at most 50 proxies, stored encrypted, never returned. Every
// proxy URL here is made up.

// storedSupplierEgress is the decrypted pool_egress of a supplier, as the
// JSON text the gateway reads.
func storedSupplierEgress(t *testing.T, id int) string {
	t.Helper()
	var supplier model.Supplier
	require.NoError(t, model.DB.First(&supplier, "id = ?", id).Error)
	if supplier.PoolEgress == "" {
		return ""
	}
	require.True(t, common.IsEncryptedPoolKey(supplier.PoolEgress), "the list is stored encrypted")
	assert.NotContains(t, supplier.PoolEgress, "proxy.example", "the column holds ciphertext only")
	plain, err := common.DecryptPoolKey(supplier.PoolEgress)
	require.NoError(t, err)
	return plain
}

func egressBody(urls ...string) string {
	quoted := make([]string, 0, len(urls))
	for _, u := range urls {
		quoted = append(quoted, strconv.Quote(u))
	}
	return `{"egress":[` + strings.Join(quoted, ",") + `]}`
}

func TestSupplierEgressList(t *testing.T) {
	f := setupVendorChannelTest(t)
	f.grantSensitiveWrite(t)
	path := func(id int) string { return "/api/pool/suppliers/" + strconv.Itoa(id) + "/egress" }
	set := func(token string, id int, body string) vendorResponse {
		t.Helper()
		_, response := f.call(t, http.MethodPut, path(id), token, body)
		return response
	}

	t.Run("root sets, replaces and clears the list", func(t *testing.T) {
		recorder, response := f.call(t, http.MethodPut, path(f.supplierA.Id), f.rootToken,
			egressBody("  "+testEgress+"/\n", testEgressMoved, testEgress))
		require.True(t, response.Success, response.Message)
		assertNoEgress(t, recorder.Body.String())
		var view model.Supplier
		require.NoError(t, common.Unmarshal(response.Data, &view))
		assert.Equal(t, 2, view.EgressCount, "a repeated proxy is stored once")
		assert.Equal(t, []string{testEgressHost, "socks5://proxy-b.example:1080"}, view.EgressHosts)
		assert.JSONEq(t, `["`+testEgress+`","`+testEgressMoved+`"]`, storedSupplierEgress(t, f.supplierA.Id))

		// The list shows as a count and hosts only, to every admin.
		recorder, response = f.call(t, http.MethodGet, "/api/pool/suppliers", f.adminToken, "")
		require.True(t, response.Success, response.Message)
		assertNoEgress(t, recorder.Body.String())
		var suppliers []model.Supplier
		require.NoError(t, common.Unmarshal(response.Data, &suppliers))
		counts := map[int]int{}
		for _, supplier := range suppliers {
			counts[supplier.Id] = supplier.EgressCount
		}
		assert.Equal(t, 2, counts[f.supplierA.Id])
		assert.Equal(t, 0, counts[f.supplierB.Id])

		// Other supplier fields change without touching the list.
		_, response = f.call(t, http.MethodPut, "/api/pool/suppliers/"+strconv.Itoa(f.supplierA.Id), f.rootToken, `{"name":"A renamed"}`)
		require.True(t, response.Success, response.Message)
		assert.JSONEq(t, `["`+testEgress+`","`+testEgressMoved+`"]`, storedSupplierEgress(t, f.supplierA.Id))

		require.True(t, set(f.rootToken, f.supplierA.Id, egressBody(testEgressMoved)).Success)
		assert.JSONEq(t, `["`+testEgressMoved+`"]`, storedSupplierEgress(t, f.supplierA.Id))

		response = set(f.rootToken, f.supplierA.Id, `{"egress":[]}`)
		require.True(t, response.Success, response.Message)
		assert.Equal(t, "", storedSupplierEgress(t, f.supplierA.Id))
	})

	t.Run("only root", func(t *testing.T) {
		require.True(t, set(f.rootToken, f.supplierA.Id, egressBody(testEgress)).Success)
		for name, token := range map[string]string{
			"an admin with sensitive write": f.adminToken, "the supplier's own vendor": f.vendorAToken, "a plain user": f.plainToken,
		} {
			recorder, response := f.call(t, http.MethodPut, path(f.supplierA.Id), token, egressBody(testEgressMoved))
			assert.False(t, recorder.Code == http.StatusOK && response.Success, name)
		}
		assert.JSONEq(t, `["`+testEgress+`"]`, storedSupplierEgress(t, f.supplierA.Id), "nothing changed")
	})

	t.Run("at most 50, each one valid", func(t *testing.T) {
		require.True(t, set(f.rootToken, f.supplierB.Id, egressBody(testEgress)).Success)
		urls := func(n int) []string {
			out := make([]string, 0, n)
			for i := 0; i < n; i++ {
				out = append(out, fmt.Sprintf("http://proxy-%d.example:8080", i))
			}
			return out
		}
		response := set(f.rootToken, f.supplierB.Id, egressBody(urls(model.MaxSupplierEgress+1)...))
		assert.False(t, response.Success)
		assert.True(t, strings.HasPrefix(response.Message, "too_many_egress"), response.Message)

		for _, bad := range []string{"", "   ", "ftp://proxy.example:21", "http://proxy.example:8080/path", "http://proxy.example:8080?x=1", "proxy.example:8080", "http://"} {
			response = set(f.rootToken, f.supplierB.Id, egressBody(testEgress, bad))
			assert.False(t, response.Success, bad)
			assert.True(t, strings.HasPrefix(response.Message, "invalid_egress"), response.Message)
		}
		for _, body := range []string{`{}`, `{"egress":null}`, `{"egress":"` + testEgress + `"}`} {
			assert.False(t, set(f.rootToken, f.supplierB.Id, body).Success, body)
		}
		assert.JSONEq(t, `["`+testEgress+`"]`, storedSupplierEgress(t, f.supplierB.Id), "a refused request changes nothing")

		response = set(f.rootToken, f.supplierB.Id, egressBody(urls(model.MaxSupplierEgress)...))
		require.True(t, response.Success, response.Message)
		var view model.Supplier
		require.NoError(t, common.Unmarshal(response.Data, &view))
		assert.Equal(t, model.MaxSupplierEgress, view.EgressCount)
	})

	t.Run("not for an internal supplier, nor a missing one", func(t *testing.T) {
		response := set(f.rootToken, f.internal.Id, egressBody(testEgress))
		assert.False(t, response.Success)
		assert.True(t, strings.HasPrefix(response.Message, "egress_not_allowed"), response.Message)
		assert.Equal(t, "", storedSupplierEgress(t, f.internal.Id))
		assert.False(t, set(f.rootToken, 999999, egressBody(testEgress)).Success)
	})

	t.Run("a vendor never sees it", func(t *testing.T) {
		require.True(t, set(f.rootToken, f.supplierA.Id, egressBody(testEgress)).Success)
		for _, target := range []string{"/api/channel/?p=1&page_size=100", "/api/supplier/summary"} {
			recorder, _ := f.call(t, http.MethodGet, target, f.vendorAToken, "")
			assertNoEgress(t, recorder.Body.String())
			assert.NotContains(t, recorder.Body.String(), "proxy.example", target)
		}
	})
}
