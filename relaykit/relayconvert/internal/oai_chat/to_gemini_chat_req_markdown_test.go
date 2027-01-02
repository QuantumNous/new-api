package oaichat

import (
	"context"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	sharedgemini "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/gemini"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIChatRequestToGeminiGenerateContent_MarkdownBase64Images(t *testing.T) {
	info := &convmeta.Values{
		ChannelType:       24,
		UpstreamModelName: "gemini-2.5-flash",
		Options: &convmeta.Options{
			Gemini: convmeta.GeminiOptions{
				FunctionCallThoughtSignatureEnabled: true,
			},
		},
	}

	t.Run("false_positives_and_code_blocks_fallback_to_plain_text", func(t *testing.T) {
		cases := []struct {
			name string
			text string
		}{
			{
				name: "placeholders",
				text: "Examples: ![image](data:...), ![alt](data:image/...), ![img](data:image/png;base64,...)",
			},
			{
				name: "typescript_non_null_assertion_across_lines",
				text: "const token = tok.children![j]\n" + strings.Repeat("const x = 1\n", 500) + "[data](data:text/plain,ok)",
			},
			{
				name: "regular_image_before_non_base64_svg_data_uri",
				text: "![](https://example.com/icon.svg)\n![Logo](data:image/svg+xml,%3Csvg%3E%3C/svg%3E \"Logo\")",
			},
			{
				name: "unsupported_svg_base64_and_code_blocks",
				text: "Inline `![code](data:image/png;base64,iVBO)` and ![svg](data:image/svg+xml;base64,PHN2Zz4=)\n```go\n// ![fenced](data:image/jpeg;base64,xxxxxxxxxxxx)\n```",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := dto.GeneralOpenAIRequest{
					Model: "gemini-2.5-flash",
					Messages: []dto.Message{
						{Role: "user", Content: tc.text},
					},
				}
				out, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, info)
				require.NoError(t, err)
				require.Len(t, out.Contents, 1)
				require.Len(t, out.Contents[0].Parts, 1)
				assert.Equal(t, tc.text, out.Contents[0].Parts[0].Text)
				assert.Nil(t, out.Contents[0].Parts[0].InlineData)
			})
		}
	})

	t.Run("valid_images_preserve_surrounding_and_trailing_text", func(t *testing.T) {
		const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNgYAAAAAMAASsJTYQAAAAASUVORK5CYII="
		prefix := "See ![web](https://example.com/1.png) and ![fake](data:...):\n"
		middle := "\nMiddle text with truncated ![trunc](data:image/png;base64,iVBOR\n...omitted...)\n"
		suffix := "\nDone."

		req := dto.GeneralOpenAIRequest{
			Model: "gemini-2.5-flash",
			Messages: []dto.Message{
				{Role: "user", Content: "draw"},
				{
					Role:    "assistant",
					Content: prefix + "![one `1`](data:image/png;base64," + tinyPNG + ")" + middle + "![two](data:IMAGE/JPG;BASE64,aGVsbG8=)" + suffix,
				},
			},
		}

		out, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, info)
		require.NoError(t, err)
		require.Len(t, out.Contents, 2)
		parts := out.Contents[1].Parts
		require.Len(t, parts, 5)

		assert.Equal(t, prefix, parts[0].Text)
		require.NotNil(t, parts[1].InlineData)
		assert.Equal(t, "image/png", parts[1].InlineData.MimeType)
		assert.Equal(t, tinyPNG, parts[1].InlineData.Data)
		var bypassSig string
		require.NoError(t, kitutil.Unmarshal(parts[1].ThoughtSignature, &bypassSig))
		assert.Equal(t, sharedgemini.ThoughtSignatureBypassValue, bypassSig)

		assert.Equal(t, middle, parts[2].Text)
		require.NotNil(t, parts[3].InlineData)
		assert.Equal(t, "image/jpeg", parts[3].InlineData.MimeType)
		assert.Equal(t, "aGVsbG8=", parts[3].InlineData.Data)
		assert.Equal(t, suffix, parts[4].Text)
	})
}
