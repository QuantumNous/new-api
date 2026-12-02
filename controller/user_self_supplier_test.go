package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The dashboard decides whether to show vendor-only pages from supplier_id,
// so every self profile path must carry it.
func TestSelfProfileIncludesSupplierID(t *testing.T) {
	for _, supplierID := range []int{0, 42} {
		t.Run(map[bool]string{true: "vendor", false: "non vendor"}[supplierID > 0], func(t *testing.T) {
			user, identity := setupSecurityEnrollmentTest(t)
			require.NoError(t, model.SetUserSupplierID(user.Id, supplierID))

			profile, err := model.GetSelfUserById(user.Id)
			require.NoError(t, err)
			assert.Equal(t, supplierID, profile.SupplierId)

			response := securityEnrollmentRequest(http.MethodGet, "/api/user/self", "", "", identity, GetSelf)
			var result struct {
				Success bool           `json:"success"`
				Data    map[string]any `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			assert.EqualValues(t, supplierID, result.Data["supplier_id"])

			bundle, err := service.CreateLoginSession(user.Id, "supplier-profile-test", "127.0.0.1", "supplier-profile-test")
			require.NoError(t, err)
			_, refreshed, err := service.RefreshLoginSession(bundle.RefreshToken, "", "127.0.0.1", "supplier-profile-test")
			require.NoError(t, err)
			assert.Equal(t, supplierID, refreshed.SupplierId)
		})
	}
}
