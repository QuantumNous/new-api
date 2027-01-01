package oauth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestGenericOAuthUsernameMapping(t *testing.T) {
	const profile = `{"data":{
        "id":"stable-id","name":"Alex","email":"Alex.Smith@example.org",
        "login":"existing","bad":"alex@@example.org","empty":"@example.org",
        "long":"averylongnameforatest@example.org"
    }}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(profile))
	}))
	defer server.Close()

	for _, tc := range []struct{ field, want string }{
		{"data.login", "existing"},
		{"data.email", "Alex.Smith@example.org"},
		{"data.email|@emailLocalPart", "alex.smith"},
		{"data.unknown|@emailLocalPart", ""},
		{"data.login|@emailLocalPart", ""},
		{"data.bad|@emailLocalPart", ""},
		{"data.empty|@emailLocalPart", ""},
		{"data.long|@emailLocalPart", ""},
	} {
		t.Run(tc.field, func(t *testing.T) {
			provider := NewGenericOAuthProvider(&model.CustomOAuthProvider{
				Slug: "example", UserInfoEndpoint: server.URL,
				UserIdField: "data.id", UsernameField: tc.field,
				DisplayNameField: "data.name", EmailField: "data.email",
			})
			user, err := provider.GetUserInfo(t.Context(), &OAuthToken{AccessToken: "fixture"})
			require.NoError(t, err)
			require.Equal(t, tc.want, user.Username)
			require.Equal(t, "stable-id", user.ProviderUserID)
			require.Equal(t, "Alex", user.DisplayName)
			require.Equal(t, "Alex.Smith@example.org", user.Email)
		})
	}
}
