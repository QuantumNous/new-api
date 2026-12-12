package gemini

import (
	"strings"
	"testing"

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
			"Span crossing bracket ![a `b](data:image/png;base64,YQ==)`",
			"```go\n// ![fenced](data:image/jpeg;base64,xxxxxxxxxxxx)\n```",
			`Invalid padding ![bad1](data:image/png;base64,A) ![bad2](data:image/png;base64,YQ=A) \![esc](data:image/png;base64,AA) ![esc\](data:image/png;base64,AA)`,
		}, "\n")
		assert.Empty(t, FindMarkdownBase64Images(text))
	})

	t.Run("extracts_valid_images_including_inline_code_in_alt_text", func(t *testing.T) {
		text := "Before ![web](https://a.com/1.png) ![one](data:image/png;base64,AA) middle ![a `b`](data:IMAGE/JPG;BASE64,aGVsbG8=) after"
		spans := FindMarkdownBase64Images(text)
		require.Len(t, spans, 2)

		assert.Equal(t, "![one](data:image/png;base64,AA)", text[spans[0].Start:spans[0].End])
		assert.Equal(t, "image/png", spans[0].MimeType)
		assert.Equal(t, "AA", spans[0].Data)

		assert.Equal(t, "![a `b`](data:IMAGE/JPG;BASE64,aGVsbG8=)", text[spans[1].Start:spans[1].End])
		assert.Equal(t, "image/jpeg", spans[1].MimeType)
		assert.Equal(t, "aGVsbG8=", spans[1].Data)
	})

	t.Run("escaped_backticks_and_unclosed_fences_preserve_semantics", func(t *testing.T) {
		text := "stray ` backtick\n" +
			"\\`not_code ![escaped_tick](data:image/png;base64,AA) `real_code`\n" +
			"\\``code_from_second_tick` ![after_multi_escape](data:image/png;base64,BB)\n" +
			"```python\nprint('`')\n```\n" +
			"[![logo](data:image/png;base64,iVBO)](https://example.com)\n" +
			"```unclosed\n![tail](data:image/webp;base64,YQ==)"
		spans := FindMarkdownBase64Images(text)
		require.Len(t, spans, 4)
		assert.Equal(t, "AA", spans[0].Data)
		assert.Equal(t, "BB", spans[1].Data)
		assert.Equal(t, "iVBO", spans[2].Data)
		assert.Equal(t, "YQ==", spans[3].Data)
	})

	t.Run("distinct_unmatched_backtick_lengths_do_not_hide_trailing_image", func(t *testing.T) {
		input := buildDistinctBacktickAdversarialInput(120)
		spans := FindMarkdownBase64Images(input)
		require.Len(t, spans, 1)
		assert.Equal(t, "image/webp", spans[0].MimeType)
		assert.Equal(t, "YQ==", spans[0].Data)
	})
}

func BenchmarkFindMarkdownBase64Images_DistinctBacktickLengths(b *testing.B) {
	input := buildDistinctBacktickAdversarialInput(512)
	b.SetBytes(int64(len(input)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		spans := FindMarkdownBase64Images(input)
		if len(spans) != 1 {
			b.Fatalf("unexpected span count: %d", len(spans))
		}
	}
}

func buildDistinctBacktickAdversarialInput(maxRun int) string {
	var sb strings.Builder
	for run := 1; run <= maxRun; run++ {
		sb.WriteString("![x ")
		sb.WriteString(strings.Repeat("`", run))
		sb.WriteString(" ](data:image/png;base64,unclosed ")
	}
	sb.WriteString("![](data:image/webp;base64,YQ==)")
	return sb.String()
}
