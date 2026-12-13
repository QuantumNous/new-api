package service

import (
	stdbase64 "encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildTestWAVDataURL(sampleRate uint32, channels, bitsPerSample uint16, seconds int, forgedDataSize *uint32) string {
	byteRate := sampleRate * uint32(channels) * uint32(bitsPerSample/8)
	dataLen := byteRate * uint32(seconds)
	buf := make([]byte, 44+dataLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(buf)-8))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], channels)
	binary.LittleEndian.PutUint32(buf[24:28], sampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], byteRate)
	binary.LittleEndian.PutUint16(buf[32:34], channels*(bitsPerSample/8))
	binary.LittleEndian.PutUint16(buf[34:36], bitsPerSample)
	copy(buf[36:40], "data")
	if forgedDataSize != nil {
		binary.LittleEndian.PutUint32(buf[40:44], *forgedDataSize)
	} else {
		binary.LittleEndian.PutUint32(buf[40:44], dataLen)
	}
	return "data:audio/wav;base64," + stdbase64.StdEncoding.EncodeToString(buf)
}

func TestCountRequestTokenAudioEstimate(t *testing.T) {
	oldMode := gin.Mode()
	oldCountToken := constant.CountToken
	oldMedia := constant.GetMediaToken
	oldMediaNotStream := constant.GetMediaTokenNotStream
	gin.SetMode(gin.TestMode)
	constant.CountToken = true
	constant.GetMediaToken = true
	constant.GetMediaTokenNotStream = false
	t.Cleanup(func() {
		gin.SetMode(oldMode)
		constant.CountToken = oldCountToken
		constant.GetMediaToken = oldMedia
		constant.GetMediaTokenNotStream = oldMediaNotStream
	})

	var remoteHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	wav10 := buildTestWAVDataURL(24000, 1, 16, 10, nil)
	rawWav5 := strings.TrimPrefix(buildTestWAVDataURL(24000, 1, 16, 5, nil), "data:audio/wav;base64,")
	forgedSize := uint32(0xFFFFFFFE)
	wavForged := buildTestWAVDataURL(24000, 1, 16, 1, &forgedSize)

	pcm24k10s := "data:audio/pcm;base64," + stdbase64.StdEncoding.EncodeToString(make([]byte, 24000*2*10))
	pcm16k10s := "data:audio/pcm;base64," + stdbase64.StdEncoding.EncodeToString(make([]byte, 16000*2*10))
	pcm16k25m := "data:audio/pcm;base64," + stdbase64.StdEncoding.EncodeToString(make([]byte, 16000*2*1500))
	pcmu8k10s := "data:audio/pcmu;base64," + stdbase64.StdEncoding.EncodeToString(make([]byte, 8000*10))
	compressedSmall := "data:audio/mpeg;base64," + stdbase64.StdEncoding.EncodeToString(make([]byte, 16000))
	compressed320KB := "data:audio/mpeg;base64," + stdbase64.StdEncoding.EncodeToString(make([]byte, 320000))
	compressedOversized := "data:audio/webm;base64," + stdbase64.StdEncoding.EncodeToString(make([]byte, 24000000))

	for _, tc := range []struct {
		name       string
		model      string
		stream     bool
		body       string
		wantTokens int
	}{
		{
			name:   "pcm default 24kHz",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q,"format":{"type":"audio/pcm"}}]}]}`,
				pcm24k10s,
			),
			wantTokens: 200,
		},
		{
			name:   "pcm custom 16kHz sample_rate",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q,"format":{"type":"audio/pcm","sample_rate":16000}}]}]}`,
				pcm16k10s,
			),
			wantTokens: 200,
		},
		{
			name:   "pcm out-of-range sample_rate falls back to 24kHz",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q,"format":{"type":"audio/pcm","sample_rate":999999999}}]}]}`,
				pcm16k10s,
			),
			wantTokens: 134,
		},
		{
			name:   "g711 ulaw 8kHz",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q,"format":{"type":"audio/pcmu"}}]}]}`,
				pcmu8k10s,
			),
			wantTokens: 200,
		},
		{
			name:   "pcm clamped at 20-minute openai ceiling",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q,"format":{"type":"audio/pcm","sample_rate":16000}}]}]}`,
				pcm16k25m,
			),
			wantTokens: 24000,
		},
		{
			name:   "wav 10s stream",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"type":"message","role":"user","content":[{"type":"input_audio","audio_url":%q}]}]}`,
				wav10,
			),
			wantTokens: 200,
		},
		{
			name:   "wav 10s non-stream without GetMediaTokenNotStream",
			model:  "gpt-6.3-astra",
			stream: false,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"type":"message","role":"user","content":[{"type":"input_audio","audio_url":%q}]}]}`,
				wav10,
			),
			wantTokens: 200,
		},
		{
			name:   "wav forged oversized dataSize clamped to decoded bytes",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q}]}]}`,
				wavForged,
			),
			wantTokens: 20,
		},
		{
			name:   "legacy nested wav inside function_call_output",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"type":"function_call_output","call_id":"c1","output":[{"type":"input_audio","input_audio":{"data":%q,"format":"wav"}}]}]}`,
				rawWav5,
			),
			wantTokens: 100,
		},
		{
			name:   "small compressed audio keeps 256 token floor",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q}]}]}`,
				compressedSmall,
			),
			wantTokens: 256,
		},
		{
			name:   "compressed audio uses 128 kbps byte-rate fallback",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q}]}]}`,
				compressed320KB,
			),
			wantTokens: 400,
		},
		{
			name:   "oversized compressed audio clamped at 20-minute ceiling",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q}]}]}`,
				compressedOversized,
			),
			wantTokens: 24000,
		},
		{
			name:       "file_id uses conservative fallback without network",
			model:      "gpt-6.3-astra",
			stream:     true,
			body:       `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","file_id":"file-abc123"}]}]}`,
			wantTokens: 256,
		},
		{
			name:   "remote url uses conservative fallback without network fetch",
			model:  "gpt-6.3-astra",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q}]}]}`,
				srv.URL+"/clip.wav",
			),
			wantTokens: 256,
		},
		{
			name:       "malformed base64 falls back safely without panic",
			model:      "gpt-6.3-astra",
			stream:     true,
			body:       `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,!!!not-base64!!!"}]}]}`,
			wantTokens: 256,
		},
		{
			name:       "non-base64 data url falls back safely",
			model:      "gpt-6.3-astra",
			stream:     true,
			body:       `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav,plain-text"}]}]}`,
			wantTokens: 256,
		},
		{
			name:   "gemini uses 32 tokens per second",
			model:  "gemini-2.5-flash",
			stream: true,
			body: fmt.Sprintf(
				`{"model":"gemini-2.5-flash","input":[{"role":"user","content":[{"type":"input_audio","audio_url":%q}]}]}`,
				wav10,
			),
			wantTokens: 320,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Set(string(constant.ContextKeyOriginalModel), tc.model)

			var req dto.OpenAIResponsesRequest
			require.NoError(t, kitutil.UnmarshalJsonStr(tc.body, &req))

			info := &relaycommon.RelayInfo{
				RelayFormat:     types.RelayFormatOpenAIResponses,
				OriginModelName: tc.model,
				IsStream:        tc.stream,
			}
			got, err := CountRequestToken(c, req.GetTokenCountMeta(), info)
			require.NoError(t, err)
			assert.Equal(t, tc.wantTokens, got)
		})
	}

	assert.Zero(t, remoteHits.Load(), "audio token estimation must never download remote audio URLs")
}

func TestResponsesStreamDisconnectAudioPromptFallback(t *testing.T) {
	oldMode := gin.Mode()
	oldCountToken := constant.CountToken
	gin.SetMode(gin.TestMode)
	constant.CountToken = true
	t.Cleanup(func() {
		gin.SetMode(oldMode)
		constant.CountToken = oldCountToken
	})

	wav10 := buildTestWAVDataURL(24000, 1, 16, 10, nil)
	body := fmt.Sprintf(
		`{"model":"gpt-6.3-astra","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_audio","audio_url":%q}]}]}`,
		wav10,
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(string(constant.ContextKeyOriginalModel), "gpt-6.3-astra")

	var req dto.OpenAIResponsesRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(body, &req))

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAIResponses,
		OriginModelName: "gpt-6.3-astra",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-6.3-astra"},
		IsStream:        true,
		StreamStatus:    &relaycommon.StreamStatus{},
	}
	estimated, err := EstimateRequestToken(c, req.GetTokenCountMeta(), info)
	require.NoError(t, err)
	require.Equal(t, 200, estimated)
	info.SetEstimatePromptTokens(estimated)

	accumulator := NewResponsesUsageAccumulator(info)
	accumulator.Observe(
		&dto.ResponsesStreamResponse{Type: "response.output_text.delta", Delta: "hello world"},
		[]byte(`{"type":"response.output_text.delta","delta":"hello world"}`),
	)
	usage := accumulator.Finish()
	assert.Equal(t, 200, usage.PromptTokens)
	assert.Greater(t, usage.CompletionTokens, 0)
	assert.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
}
