package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newMappingContext(t *testing.T, mapping string) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set("model_mapping", mapping)
	return c
}

func newMappingRelayInfo(tokenID, userID int, group, model string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		TokenId:         tokenID,
		UserId:          userID,
		UsingGroup:      group,
		OriginModelName: model,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: model,
		},
	}
}

func TestModelMappedHelperStringCompatibility(t *testing.T) {
	c := newMappingContext(t, `{"gpt-3.5-turbo":"gpt-3.5-turbo-0125"}`)
	info := newMappingRelayInfo(1, 1, "default", "gpt-3.5-turbo")

	require.NoError(t, ModelMappedHelper(c, info, nil))
	assert.True(t, info.IsModelMapped)
	assert.Equal(t, "gpt-3.5-turbo-0125", info.UpstreamModelName)
}

func TestModelMappedHelperSelfMappingIsNoMapping(t *testing.T) {
	c := newMappingContext(t, `{"gpt-4":"gpt-4"}`)
	info := newMappingRelayInfo(1, 1, "default", "gpt-4")

	require.NoError(t, ModelMappedHelper(c, info, nil))
	assert.False(t, info.IsModelMapped)
	assert.Equal(t, "gpt-4", info.UpstreamModelName)
}

func TestModelMappedHelperEmptyStringValueIsNoMapping(t *testing.T) {
	c := newMappingContext(t, `{"gpt-4":""}`)
	info := newMappingRelayInfo(1, 1, "default", "gpt-4")

	require.NoError(t, ModelMappedHelper(c, info, nil))
	assert.False(t, info.IsModelMapped)
	assert.Equal(t, "gpt-4", info.UpstreamModelName)
}

func TestModelMappedHelperSingleElementArray(t *testing.T) {
	c := newMappingContext(t, `{"DeepSeek-R1":["only-upstream"]}`)
	info := newMappingRelayInfo(1, 1, "default", "DeepSeek-R1")

	require.NoError(t, ModelMappedHelper(c, info, nil))
	assert.True(t, info.IsModelMapped)
	assert.Equal(t, "only-upstream", info.UpstreamModelName)
}

// TestModelMappedHelperDeterministicCandidate checks a fixed identity always
// selects the same candidate. The expected candidate is the FNV-1a 64 result of
// "7:11:default" modulo 3, i.e. index 0 -> "a".
func TestModelMappedHelperDeterministicCandidate(t *testing.T) {
	const mapping = `{"DeepSeek-R1":["a","b","c"]}`
	c := newMappingContext(t, mapping)

	for i := 0; i < 50; i++ {
		info := newMappingRelayInfo(7, 11, "default", "DeepSeek-R1")
		require.NoError(t, ModelMappedHelper(c, info, nil))
		require.True(t, info.IsModelMapped)
		assert.Equal(t, "a", info.UpstreamModelName, "iteration %d must be stable", i)
	}
}

// TestModelMappedHelperDifferentIdentity checks another fixed identity resolves
// to its own expected candidate (FNV-1a 64 of "42:100:vip" modulo 2 -> index 1).
// It intentionally does not assert that different identities must differ, since
// hash modulo may collide.
func TestModelMappedHelperDifferentIdentity(t *testing.T) {
	const mapping = `{"DeepSeek-R1":["Pro/deepseek-ai/DeepSeek-R1","deepseek-ai/DeepSeek-R1"]}`
	c := newMappingContext(t, mapping)

	info := newMappingRelayInfo(42, 100, "vip", "DeepSeek-R1")
	require.NoError(t, ModelMappedHelper(c, info, nil))
	require.True(t, info.IsModelMapped)
	assert.Equal(t, "deepseek-ai/DeepSeek-R1", info.UpstreamModelName)
}

func TestModelMappedHelperEmptyArrayFallsBackToBaseModel(t *testing.T) {
	// Exact name has an empty array (no mapping); the base name must still map.
	const mapping = `{"qwen3-max@thinking:on@temperature:0.2":[],"qwen3-max":"qwen3-max-upstream"}`
	c := newMappingContext(t, mapping)
	info := newMappingRelayInfo(1, 1, "default", "qwen3-max@thinking:on@temperature:0.2")

	require.NoError(t, ModelMappedHelper(c, info, nil))
	assert.True(t, info.IsModelMapped)
	assert.Equal(t, "qwen3-max-upstream", info.UpstreamModelName)
}

func TestModelMappedHelperAllEmptyArrayIsNoMapping(t *testing.T) {
	c := newMappingContext(t, `{"gpt-4":["",""]}`)
	info := newMappingRelayInfo(1, 1, "default", "gpt-4")

	require.NoError(t, ModelMappedHelper(c, info, nil))
	assert.False(t, info.IsModelMapped)
	assert.Equal(t, "gpt-4", info.UpstreamModelName)
}

func TestModelMappedHelperArrayParticipatesInChain(t *testing.T) {
	// The array-selected candidate must feed the original chain: A -> "X" -> "Y".
	const mapping = `{"A":["B","X"],"B":"C","X":"Y"}`
	c := newMappingContext(t, mapping)
	info := newMappingRelayInfo(7, 11, "default", "A")

	require.NoError(t, ModelMappedHelper(c, info, nil))
	assert.True(t, info.IsModelMapped)
	assert.Equal(t, "Y", info.UpstreamModelName)
}

func TestModelMappedHelperCycleDetection(t *testing.T) {
	c := newMappingContext(t, `{"A":"B","B":"A"}`)
	info := newMappingRelayInfo(1, 1, "default", "A")

	err := ModelMappedHelper(c, info, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "model_mapping_contains_cycle")
}

func TestModelMappedHelperInvalidJSON(t *testing.T) {
	c := newMappingContext(t, `{"A":`)
	info := newMappingRelayInfo(1, 1, "default", "A")

	err := ModelMappedHelper(c, info, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal_model_mapping_failed")
}

func TestModelMappedHelperInvalidMappingValues(t *testing.T) {
	for _, mapping := range []string{
		`{"A":[1,2]}`,
		`{"A":[true]}`,
		`{"A":[null]}`,
		`{"A":["a",null]}`,
		`{"A":["a",1]}`,
		`{"A":[["a"]]}`,
		`{"A":123}`,
		`{"A":true}`,
		// Top-level null is rejected as an unsupported mapping value. Note this
		// is stricter than the legacy map[string]string decode, which turned
		// top-level null into "" (no mapping).
		`{"A":null}`,
		`{"A":{"k":"v"}}`,
	} {
		t.Run(mapping, func(t *testing.T) {
			c := newMappingContext(t, mapping)
			info := newMappingRelayInfo(1, 1, "default", "A")

			err := ModelMappedHelper(c, info, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unmarshal_model_mapping_failed")
		})
	}
}
