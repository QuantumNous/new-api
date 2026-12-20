package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	"github.com/QuantumNous/new-api/relay/channel/newapi"
	"github.com/QuantumNous/new-api/relay/channel/volcengine"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"

	"github.com/gin-gonic/gin"
)

func TestPrepareAudioSpeechBodyAppliesLegacyOpenAIOverrideBeforeConversion(t *testing.T) {
	t.Parallel()

	c := gin.CreateTestContextOnly(httptest.NewRecorder(), gin.New())
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeAudioSpeech,
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: map[string]any{
				"input": "legacy input",
				"operations": []any{
					map[string]any{"path": "voice", "mode": "set", "value": "legacy-voice"},
					map[string]any{"path": "input", "mode": "replace", "from": "legacy", "to": "updated"},
				},
			},
		},
	}
	request := &dto.AudioRequest{
		Model:          "speech-02-hd",
		Input:          "original text",
		Voice:          "female-shaonv",
		ResponseFormat: "mp3",
	}

	reader, apiErr := prepareAudioSpeechBody(c, info, &minimax.Adaptor{}, request)
	if apiErr != nil {
		t.Fatalf("prepareAudioSpeechBody returned API error: %v", apiErr)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read prepared body: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode prepared body: %v", err)
	}
	if payload["text"] != "updated input" {
		t.Fatalf("text = %#v, want legacy input override after conversion", payload["text"])
	}
	voiceSetting, ok := payload["voice_setting"].(map[string]any)
	if !ok || voiceSetting["voice_id"] != "legacy-voice" {
		t.Fatalf("voice_setting = %#v, want legacy voice override after conversion", payload["voice_setting"])
	}
	if request.Input != "updated input" || request.Voice != "legacy-voice" {
		t.Fatalf("request = %#v, want converted local request updated", request)
	}
}

func TestPrepareAudioSpeechBodyAppliesProviderOverrideAfterConversion(t *testing.T) {
	t.Parallel()

	c := gin.CreateTestContextOnly(httptest.NewRecorder(), gin.New())
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeAudioSpeech,
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: map[string]any{
				"text": "provider text",
				"operations": []any{
					map[string]any{"path": "voice", "mode": "set", "value": "legacy-voice"},
					map[string]any{"path": "voice_setting.voice_id", "mode": "set", "value": "provider-voice"},
				},
			},
		},
	}
	request := &dto.AudioRequest{
		Model:          "speech-02-hd",
		Input:          "original text",
		Voice:          "female-shaonv",
		ResponseFormat: "mp3",
	}

	reader, apiErr := prepareAudioSpeechBody(c, info, &minimax.Adaptor{}, request)
	if apiErr != nil {
		t.Fatalf("prepareAudioSpeechBody returned API error: %v", apiErr)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read prepared body: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode prepared body: %v", err)
	}
	if payload["text"] != "provider text" {
		t.Fatalf("text = %#v, want provider text override", payload["text"])
	}
	voiceSetting, ok := payload["voice_setting"].(map[string]any)
	if !ok || voiceSetting["voice_id"] != "provider-voice" {
		t.Fatalf("voice_setting = %#v, want provider voice override", payload["voice_setting"])
	}
}

func TestPrepareAudioSpeechBodyFallsBackToOpenAIJSON(t *testing.T) {
	t.Parallel()

	c := gin.CreateTestContextOnly(httptest.NewRecorder(), gin.New())
	info := &relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeAudioSpeech,
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	request := &dto.AudioRequest{
		Model:          "gpt-4o-mini-tts",
		Input:          "hello",
		Voice:          "alloy",
		ResponseFormat: "mp3",
	}

	reader, apiErr := prepareAudioSpeechBody(c, info, &newapi.Adaptor{}, request)
	if apiErr != nil {
		t.Fatalf("prepareAudioSpeechBody returned API error: %v", apiErr)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read prepared body: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode prepared body: %v", err)
	}
	if payload["model"] != request.Model || payload["input"] != request.Input || payload["voice"] != request.Voice {
		t.Fatalf("payload = %#v, want original OpenAI-compatible fields", payload)
	}
}

func TestPrepareAudioSpeechBodyVolcengineFinalBodyUpdatesWebSocketContext(t *testing.T) {
	t.Parallel()

	c := gin.CreateTestContextOnly(httptest.NewRecorder(), gin.New())
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeAudioSpeech,
		ChannelMeta: &relaycommon.ChannelMeta{
			ApiKey: "app-id|access-token",
			ParamOverride: map[string]any{
				"operations": []any{
					map[string]any{"path": "request.text", "mode": "set", "value": "after override"},
					map[string]any{"path": "request.future_field", "mode": "set", "value": "preserve-me"},
				},
			},
		},
	}
	request := &dto.AudioRequest{
		Model:          "mapped-tts-model",
		Input:          "before override",
		Voice:          "alloy",
		ResponseFormat: "mp3",
	}
	adaptor := &volcengine.Adaptor{}

	reader, apiErr := prepareAudioSpeechBody(c, info, adaptor, request)
	if apiErr != nil {
		t.Fatalf("prepareAudioSpeechBody returned API error: %v", apiErr)
	}
	finalBody, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read final body: %v", err)
	}

	resp, err := adaptor.DoRequest(c, info, bytes.NewReader(finalBody))
	if err != nil {
		t.Fatalf("DoRequest returned error: %v", err)
	}
	if resp != nil {
		t.Fatalf("DoRequest response = %#v, want nil for the WebSocket path", resp)
	}

	value, exists := c.Get("volcengine_tts_request")
	if !exists {
		t.Fatal("final TTS request was not stored in context")
	}
	stored, ok := value.(volcengine.VolcengineTTSRequest)
	if !ok {
		t.Fatalf("stored TTS request type = %T, want VolcengineTTSRequest", value)
	}
	if stored.Request.Text != "after override" {
		t.Fatalf("stored text = %q, want final overridden text", stored.Request.Text)
	}

	rawValue, exists := c.Get("volcengine_tts_request_body")
	if !exists {
		t.Fatal("raw final TTS request was not stored in context")
	}
	rawBody, ok := rawValue.([]byte)
	if !ok {
		t.Fatalf("raw TTS request type = %T, want []byte", rawValue)
	}
	if !bytes.Equal(rawBody, finalBody) {
		t.Fatal("raw TTS request does not match the final JSON body")
	}
	if !bytes.Contains(rawBody, []byte(`"future_field":"preserve-me"`)) {
		t.Fatalf("raw TTS body = %s, want extension field preserved", rawBody)
	}
}

func TestPrepareAudioSpeechBodyRunsOutboundPluginOnOpenAIBody(t *testing.T) {
	const source = `export const meta = {apiVersion: 1, key: "rp-audio-speech-test", name: "Audio speech test", version: "1.0.0", author: {name: "Test"}};
export function outbound() {
  return {action: "continue", effects: [{type: "json.patch", ops: [{op: "replace", path: "/input", value: "plugin input"}]}]};
}`
	plugin, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
	if err != nil {
		t.Fatalf("register test plugin: %v", err)
	}
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	if err = config.GlobalConfig.LoadFromDB(map[string]string{
		request_plugin_setting.InstancesOption: `[{"id":"audio-test","name":"Audio test","plugin":"rp-audio-speech-test","enabled":true,"global":true}]`,
	}); err != nil {
		t.Fatalf("load plugin instances: %v", err)
	}
	t.Cleanup(func() {
		_ = config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"})
	})

	c := gin.CreateTestContextOnly(httptest.NewRecorder(), gin.New())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
	info := &relaycommon.RelayInfo{
		OriginModelName: "tts-1",
		RelayMode:       relayconstant.RelayModeAudioSpeech,
		RelayFormat:     types.RelayFormatOpenAI,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: 1},
	}
	if _, _, apiErr := requestplugin.Ingress(c, types.RelayFormatOpenAI); apiErr != nil {
		t.Fatalf("install request plugin plan: %v", apiErr)
	}
	request := &dto.AudioRequest{
		Model:          "speech-02-hd",
		Input:          "original text",
		Voice:          "female-shaonv",
		ResponseFormat: "mp3",
	}

	reader, apiErr := prepareAudioSpeechBody(c, info, &minimax.Adaptor{}, request)
	if apiErr != nil {
		t.Fatalf("prepareAudioSpeechBody returned API error: %v", apiErr)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read prepared body: %v", err)
	}
	var payload map[string]any
	if err = json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode prepared body: %v", err)
	}
	if payload["text"] != "plugin input" {
		t.Fatalf("text = %#v, want Outbound plugin input before provider conversion", payload["text"])
	}
}
