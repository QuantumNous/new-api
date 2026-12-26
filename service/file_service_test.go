package service

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"net/http/httptest"
	"testing"

	"github.com/MoeForge/moego/base64"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func encodeSolidJPEG(t *testing.T, width, height int, fill color.RGBA) (raw []byte, b64 string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.SetRGBA(x, y, fill)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}))
	raw = buf.Bytes()
	return raw, base64.StdEncoding.EncodeToString(raw)
}

func TestLoadFileSource_Base64SamePrefixAndLengthNoCollision(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rawA, b64A := encodeSolidJPEG(t, 64, 64, color.RGBA{R: 20, G: 40, B: 60, A: 255})
	rawB, b64B := encodeSolidJPEG(t, 64, 64, color.RGBA{R: 200, G: 80, B: 30, A: 255})

	require.NotEqual(t, rawA, rawB)
	require.Greater(t, len(b64A), 128)
	require.Equal(t, len(b64A), len(b64B), "fixture JPEGs must share the same base64 length")
	require.Equal(t, b64A[:128], b64B[:128], "fixture JPEGs must share the first 128 base64 characters")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	defer CleanupFileSources(c)

	srcA := types.NewBase64FileSource(b64A, "image/jpeg")
	srcB := types.NewBase64FileSource(b64B, "image/jpeg")

	gotA, mimeA, err := GetBase64Data(c, srcA, "test_first_image")
	require.NoError(t, err)
	assert.Equal(t, "image/jpeg", mimeA)
	assert.Equal(t, b64A, gotA)

	gotB, mimeB, err := GetBase64Data(c, srcB, "test_second_image")
	require.NoError(t, err)
	assert.Equal(t, "image/jpeg", mimeB)
	assert.Equal(t, b64B, gotB)

	// Instance-level cache on the same Base64Source still returns its own data.
	gotBAgain, _, err := GetBase64Data(c, srcB, "test_second_image_reuse")
	require.NoError(t, err)
	assert.Equal(t, b64B, gotBAgain)

	// Multi-image Claude-to-Gemini conversion in the same gin.Context preserves both distinct images.
	req := &dto.ClaudeRequest{
		Model:     "gemini-2.5-pro",
		MaxTokens: ptrValue(uint(64)),
		Messages: []dto.ClaudeMessage{
			{
				Role: "user",
				Content: []dto.ClaudeMediaMessage{
					{
						Type: "image",
						Source: &dto.ClaudeMessageSource{
							Type:      "base64",
							MediaType: "image/jpeg",
							Data:      b64A,
						},
					},
					{
						Type: "image",
						Source: &dto.ClaudeMessageSource{
							Type:      "base64",
							MediaType: "image/jpeg",
							Data:      b64B,
						},
					},
				},
			},
		},
	}
	res, err := ConvertRequestVia(c, &relaycommon.RelayInfo{}, req, types.RelayFormatOpenAI, types.RelayFormatGemini)
	require.NoError(t, err)
	geminiReq, ok := res.Value.(*dto.GeminiChatRequest)
	require.True(t, ok)
	require.Len(t, geminiReq.Contents, 1)
	require.Len(t, geminiReq.Contents[0].Parts, 2)
	require.NotNil(t, geminiReq.Contents[0].Parts[0].InlineData)
	require.NotNil(t, geminiReq.Contents[0].Parts[1].InlineData)
	assert.Equal(t, b64A, geminiReq.Contents[0].Parts[0].InlineData.Data)
	assert.Equal(t, b64B, geminiReq.Contents[0].Parts[1].InlineData.Data)
}
