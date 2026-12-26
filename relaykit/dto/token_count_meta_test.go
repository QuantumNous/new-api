package dto

import (
	"testing"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Agent loops replay tool definitions, tool calls, and tool output on every
// turn; the prompt estimate must see all of them as the model reads them.
func TestTokenCountMetaCountsAgentLoopContent(t *testing.T) {
	const toolOutput = "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}"
	const imageData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

	for _, tc := range []struct {
		name      string
		raw       string
		request   interface{ GetTokenCountMeta() *types.TokenCountMeta }
		contains  []string
		files     int
		detail    string
		toolCount int
	}{
		{
			name: "chat",
			raw: `{"model":"m","messages":[
				{"role":"user","content":[{"type":"text","text":"show main.go"},{"type":"image_url","image_url":{"url":"data:image/png;base64,` + imageData + `"}}]},
				{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"main.go\"}"}}]},
				{"role":"tool","tool_call_id":"c1","content":"package main\n\nfunc main() {\n\tprintln(\"hi\")\n}"}],
				"tools":[{"type":"function","function":{"name":"read_file","description":"Read a file","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}]}`,
			request:  &GeneralOpenAIRequest{},
			contains: []string{"read_file", `{"path":"main.go"}`, toolOutput, "Read a file", `"properties":{"path":{"type":"string"}}`},
			// An omitted detail stays empty so the estimate uses the upstream default (auto).
			files:     1,
			toolCount: 1,
		},
		{
			name: "responses",
			raw: `{"model":"m","instructions":"Be brief.\nUse tools.","input":[
				{"type":"message","role":"user","content":[{"type":"input_text","text":"show main.go"}]},
				{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Reading it now."}]},
				{"type":"function_call","call_id":"c1","name":"read_file","arguments":"{\"path\":\"main.go\"}"},
				{"type":"function_call_output","call_id":"c1","output":"package main\n\nfunc main() {\n\tprintln(\"hi\")\n}"},
				{"type":"custom_tool_call","call_id":"c2","name":"apply_patch","input":"*** Begin Patch"},
				{"type":"custom_tool_call_output","call_id":"c2","output":[{"type":"input_text","text":"Done!"}]}]}`,
			request:  &OpenAIResponsesRequest{},
			contains: []string{"Be brief.\nUse tools.", "Reading it now.", "read_file", `{"path":"main.go"}`, toolOutput, "apply_patch", "*** Begin Patch", "Done!"},
		},
		{
			name: "claude",
			raw: `{"model":"m","max_tokens":1,"messages":[
				{"role":"user","content":"show main.go"},
				{"role":"assistant","content":[{"type":"tool_use","id":"c1","name":"read_file","input":{"path":"main.go"}}]},
				{"role":"user","content":[
					{"type":"tool_result","tool_use_id":"c1","content":"package main\n\nfunc main() {\n\tprintln(\"hi\")\n}"},
					{"type":"tool_result","tool_use_id":"c2","content":[{"type":"text","text":"screenshot taken"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + imageData + `"}}]}]}],
				"tools":[{"name":"read_file","description":"Read a file","input_schema":{"type":"object","properties":{"path":{"type":"string"}}}}]}`,
			request:   &ClaudeRequest{},
			contains:  []string{"read_file", `{"path":"main.go"}`, toolOutput, "screenshot taken", "Read a file", `"properties":{"path":{"type":"string"}}`},
			files:     1,
			toolCount: 1,
		},
		{
			name: "gemini",
			raw: `{"systemInstruction":{"parts":[{"text":"Be brief."}]},"contents":[
				{"role":"user","parts":[{"text":"show main.go"}]},
				{"role":"model","parts":[{"functionCall":{"name":"read_file","args":{"path":"main.go"}}}]},
				{"role":"user","parts":[{"functionResponse":{"name":"read_file","response":{"output":"package main\n\nfunc main() {\n\tprintln(\"hi\")\n}","exit_code":0}}}]},
				{"role":"user","parts":[{"functionResponse":{"name":"screenshot","response":{},"parts":[{"inlineData":{"mimeType":"image/png","data":"` + imageData + `"}}]}}]}],
				"generationConfig":{"mediaResolution":"MEDIA_RESOLUTION_LOW"},
				"tools":[{"functionDeclarations":[{"name":"read_file","description":"Read a file"}]}]}`,
			request:  &GeminiChatRequest{},
			contains: []string{"Be brief.", "read_file", `{"path":"main.go"}`, toolOutput, "Read a file"},
			files:    1,
			detail:   "MEDIA_RESOLUTION_LOW",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, kitutil.Unmarshal([]byte(tc.raw), tc.request))
			meta := tc.request.GetTokenCountMeta()
			for _, want := range tc.contains {
				assert.Contains(t, meta.CombineText, want)
			}
			// Tool output and instructions are counted as raw text, not JSON-escaped,
			// and images stay out of the text.
			assert.NotContains(t, meta.CombineText, `\n`)
			assert.NotContains(t, meta.CombineText, "map[")
			assert.NotContains(t, meta.CombineText, imageData)
			require.Len(t, meta.Files, tc.files)
			for _, file := range meta.Files {
				assert.Equal(t, types.FileTypeImage, file.FileType)
				assert.Equal(t, tc.detail, file.Detail)
			}
			assert.Equal(t, tc.toolCount, meta.ToolsCount)
		})
	}
}

// Embedding input can mix bare strings with chat-style parts; text parts count
// as text and image and video parts as files, like chat message content.
func TestEmbeddingTokenCountMetaCountsChatStyleParts(t *testing.T) {
	const imageData = "data:image/png;base64,iVBORw0KGgo="
	var request EmbeddingRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"model":"m","input":["a cat",{"type":"text","text":"on a mat"},`+
		`{"type":"image_url","image_url":{"url":"`+imageData+`","detail":"low"}},`+
		`{"type":"video_url","video_url":{"url":"https://example.com/cat.mp4"}}]}`, &request))

	meta := request.GetTokenCountMeta()
	assert.Equal(t, "a cat\non a mat", meta.CombineText)
	assert.Equal(t, []*types.FileMeta{
		{FileType: types.FileTypeImage, Source: types.NewBase64FileSource(imageData, ""), Detail: "low"},
		{FileType: types.FileTypeVideo, Source: types.NewURLFileSource("https://example.com/cat.mp4")},
	}, meta.Files)
}

func TestResponsesTokenCountMetaCountsInputAudio(t *testing.T) {
	const pcmDataURL = "data:audio/pcm;base64,AAAA"
	const wavBase64 = "UklGRgAAAABXQVZF"

	for _, tc := range []struct {
		name           string
		raw            string
		wantText       string
		wantFiles      int
		wantFormat     string
		wantSampleRate int
		wantNilSource  bool
		wantIsURL      bool
		wantRawData    string
		wantSourceMime string
	}{
		{
			name: "flat audio_url with pcm format object",
			raw: `{"model":"gpt-6.3-astra","input":[{"type":"message","role":"user","content":[` +
				`{"type":"input_text","text":"transcribe"},` +
				`{"type":"input_audio","audio_url":"` + pcmDataURL + `","format":{"type":"audio/pcm","sample_rate":16000}}]}]}`,
			wantText:       "transcribe",
			wantFiles:      1,
			wantFormat:     "audio/pcm",
			wantSampleRate: 16000,
			wantRawData:    pcmDataURL,
			wantSourceMime: "audio/pcm",
		},
		{
			name: "flat file_id without inline bytes",
			raw: `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[` +
				`{"type":"input_audio","file_id":"file-abc123"}]}]}`,
			wantFiles:     1,
			wantNilSource: true,
		},
		{
			name: "tool output content array with input_audio",
			raw: `{"model":"gpt-6.3-astra","input":[{"type":"function_call_output","call_id":"c1","output":[` +
				`{"type":"input_text","text":"recorded clip"},` +
				`{"type":"input_audio","audio_url":"data:audio/wav;base64,` + wavBase64 + `","format":"wav"}]}]}`,
			wantText:       "recorded clip",
			wantFiles:      1,
			wantFormat:     "wav",
			wantRawData:    "data:audio/wav;base64," + wavBase64,
			wantSourceMime: "audio/wav",
		},
		{
			name: "legacy nested chat-style input_audio",
			raw: `{"model":"gpt-6.3-astra","input":[{"type":"message","role":"user","content":[` +
				`{"type":"input_audio","input_audio":{"data":"` + wavBase64 + `","format":"wav"}}]}]}`,
			wantFiles:      1,
			wantFormat:     "wav",
			wantRawData:    wavBase64,
			wantSourceMime: "audio/wav",
		},
		{
			name: "out-of-range sample_rate ignored",
			raw: `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[` +
				`{"type":"input_audio","audio_url":"` + pcmDataURL + `","format":{"type":"audio/pcm","sample_rate":999999999}}]}]}`,
			wantFiles:      1,
			wantFormat:     "audio/pcm",
			wantSampleRate: 0,
			wantRawData:    pcmDataURL,
			wantSourceMime: "audio/pcm",
		},
		{
			name: "too-small sample_rate ignored",
			raw: `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[` +
				`{"type":"input_audio","audio_url":"` + pcmDataURL + `","format":{"type":"audio/pcm","sample_rate":100}}]}]}`,
			wantFiles:      1,
			wantFormat:     "audio/pcm",
			wantSampleRate: 0,
			wantRawData:    pcmDataURL,
			wantSourceMime: "audio/pcm",
		},
		{
			name: "format rate alias and object audio_url",
			raw: `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[` +
				`{"type":"input_audio","audio_url":{"url":"https://example.com/clip.mp3"},"format":{"type":"audio/pcm","rate":24000}}]}]}`,
			wantFiles:      1,
			wantFormat:     "audio/pcm",
			wantSampleRate: 24000,
			wantIsURL:      true,
			wantRawData:    "https://example.com/clip.mp3",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req OpenAIResponsesRequest
			require.NoError(t, kitutil.UnmarshalJsonStr(tc.raw, &req))

			meta := req.GetTokenCountMeta()
			assert.Equal(t, tc.wantText, meta.CombineText)
			assert.NotContains(t, meta.CombineText, wavBase64)
			assert.NotContains(t, meta.CombineText, pcmDataURL)
			require.Len(t, meta.Files, tc.wantFiles)

			file := meta.Files[0]
			assert.Equal(t, types.FileTypeAudio, file.FileType)
			assert.Equal(t, tc.wantFormat, file.AudioFormat)
			assert.Equal(t, tc.wantSampleRate, file.AudioSampleRate)
			if tc.wantNilSource {
				assert.Nil(t, file.Source)
				return
			}
			require.NotNil(t, file.Source)
			assert.Equal(t, tc.wantIsURL, file.Source.IsURL())
			assert.Equal(t, tc.wantRawData, file.Source.GetRawData())
			if !tc.wantIsURL {
				b64Source, ok := file.Source.(*types.Base64Source)
				require.True(t, ok)
				assert.Equal(t, tc.wantSourceMime, b64Source.MimeType)
			}
		})
	}
}
