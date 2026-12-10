package gemini

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFindMarkdownBase64Images(t *testing.T) {
	t.Run("rejects_false_positives_and_code_literals", func(t *testing.T) {
		text := strings.Join([]string{
			"Placeholders ![image](data:...) and ![img](data:image/png;base64,...)",
			"Cross-line TS assertion tok.children![j]\n[data](data:text/plain,ok)",
			"Web image ![](https://example.com/a.png) followed by ![svg](data:image/svg+xml,%3Csvg%3E)",
			"Unsupported MIME ![svg64](data:image/svg+xml;base64,PHN2Zz4=) ![ico](data:image/x-icon;base64,AAAB)",
			"Inline code `![code](data:image/png;base64,aGVsbG8=)`",
			"```go\n// ![fenced](data:image/jpeg;base64,xxxxxxxxxxxx)\n```",
			`Invalid padding ![bad1](data:image/png;base64,A) ![bad2](data:image/png;base64,YQ=A) \![esc](data:image/png;base64,AA) ![esc\](data:image/png;base64,AA)`,
		}, "\n")
		assert.Empty(t, FindMarkdownBase64Images(text))
	})

	t.Run("extracts_valid_images_without_crossing_or_dropping_tail", func(t *testing.T) {
		text := "Before ![web](https://a.com/1.png) ![one](data:image/png;base64,AA) middle ![two](data:IMAGE/JPG;BASE64,aGVsbG8=) after"
		spans := FindMarkdownBase64Images(text)
		require.Len(t, spans, 2)

		assert.Equal(t, "![one](data:image/png;base64,AA)", text[spans[0].Start:spans[0].End])
		assert.Equal(t, "image/png", spans[0].MimeType)
		assert.Equal(t, "AA", spans[0].Data)

		assert.Equal(t, "![two](data:IMAGE/JPG;BASE64,aGVsbG8=)", text[spans[1].Start:spans[1].End])
		assert.Equal(t, "image/jpeg", spans[1].MimeType)
		assert.Equal(t, "aGVsbG8=", spans[1].Data)
	})

	t.Run("unclosed_backtick_or_fence_does_not_swallow_real_image", func(t *testing.T) {
		text := "stray ` backtick\n```python\nprint('`')\n```\n[![logo](data:image/png;base64,iVBO)](https://example.com)\n```unclosed\n![tail](data:image/webp;base64,YQ==)"
		spans := FindMarkdownBase64Images(text)
		require.Len(t, spans, 2)
		assert.Equal(t, "image/png", spans[0].MimeType)
		assert.Equal(t, "iVBO", spans[0].Data)
		assert.Equal(t, "image/webp", spans[1].MimeType)
		assert.Equal(t, "YQ==", spans[1].Data)
	})

	t.Run("linear_time_on_adversarial_input", func(t *testing.T) {
		var sb strings.Builder
		for i := 0; i < 5000; i++ {
			sb.WriteString("![x ")
			sb.WriteString(strings.Repeat("`", (i%5)+1))
			sb.WriteString(" ](data:image/png;base64,unclosed ")
		}
		sb.WriteString("![](data:image/webp;base64,YQ==)")

		start := time.Now()
		spans := FindMarkdownBase64Images(sb.String())
		require.Len(t, spans, 1)
		assert.Equal(t, "image/webp", spans[0].MimeType)
		assert.Equal(t, "YQ==", spans[0].Data)
		assert.Less(t, time.Since(start), 200*time.Millisecond)
	})
}
