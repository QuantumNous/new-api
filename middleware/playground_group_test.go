package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlaygroundGroupResolvesGroupBeforeNextHandler(t *testing.T) {
	require.NoError(t, i18n.Init())
	originalGroups := setting.UserUsableGroups2JSONString()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalGroups))
	})
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))

	for _, tc := range []struct {
		name       string
		body       string
		wantStatus int
		wantGroup  string
	}{
		{name: "omitted group keeps user group", body: `{"model":"gpt-image-1"}`, wantStatus: http.StatusOK, wantGroup: "default"},
		{name: "same group is accepted", body: `{"group":"default"}`, wantStatus: http.StatusOK, wantGroup: "default"},
		{name: "usable group overrides", body: `{"group":"vip"}`, wantStatus: http.StatusOK, wantGroup: "vip"},
		{name: "unusable group is denied", body: `{"group":"internal"}`, wantStatus: http.StatusForbidden, wantGroup: ""},
		{name: "invalid json is rejected", body: `{`, wantStatus: http.StatusBadRequest, wantGroup: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.POST("/pg/images/generations", func(c *gin.Context) {
				common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
				common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
			}, PlaygroundGroup(), func(c *gin.Context) {
				c.String(http.StatusOK, common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
			})
			req := httptest.NewRequest(http.MethodPost, "/pg/images/generations", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept-Language", "en")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, tc.wantStatus, w.Code, w.Body.String())
			if tc.wantStatus == http.StatusOK {
				assert.Equal(t, tc.wantGroup, w.Body.String())
			}
		})
	}
}
