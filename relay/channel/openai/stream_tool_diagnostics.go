package openai

import (
	"fmt"
	"io"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
)

// Bound retained argument bytes across all choices, including parallel calls.
const (
	maxChatArgumentBytes = 64 << 10
	maxChatArgumentCalls = 32
)

type chatToolIndex struct{ choice, tool int }
type chatToolInput struct {
	data      []byte
	fragments int
	finished  bool
}

type chatToolDiagnostics struct {
	inputs     map[chatToolIndex]*chatToolInput
	size       int
	skipped    string
	toolFinish bool
}

func newChatToolDiagnostics(info *relaycommon.RelayInfo, body io.Reader) *chatToolDiagnostics {
	if info.RelayFormat != types.RelayFormatOpenAI || info.RelayMode != relayconstant.RelayModeChatCompletions ||
		!common.GetEnvOrDefaultBool("CHAT_TOOL_ARGUMENT_DIAGNOSTICS", false) {
		return nil
	}
	if info.ChannelMeta == nil || info.ChannelSetting.PassThroughBodyEnabled || model_setting.GetGlobalSettings().PassThroughRequestEnabled {
		return nil
	}
	// Provider plugins can emit Chat SSE after conversion even when RelayFormat
	// and RelayMode describe native Chat. Only diagnose the original stream.
	if converted, ok := body.(interface{ IsConvertedResponse() bool }); ok && converted.IsConvertedResponse() {
		return nil
	}
	return &chatToolDiagnostics{inputs: make(map[chatToolIndex]*chatToolInput)}
}

func (d *chatToolDiagnostics) observe(choice int, calls []dto.ToolCallResponse, finish *string) {
	if finish != nil && *finish == "tool_calls" {
		d.toolFinish = true
	}
	if d.skipped != "" {
		return
	}
	for _, call := range calls {
		if call.Custom != nil || (call.Type != nil && call.Type != "function" && call.Type != "") {
			continue
		}
		// Array position is not a stable identity when parallel calls interleave.
		if call.Index == nil || *call.Index < 0 || choice < 0 {
			d.skipped = "skipped_missing_index"
			return
		}
		key := chatToolIndex{choice, *call.Index}
		input := d.inputs[key]
		part := call.Function.Arguments
		if len(part) > maxChatArgumentBytes-d.size || (input == nil && len(d.inputs) >= maxChatArgumentCalls) {
			d.skipped = "skipped_limit"
			d.inputs = nil
			return
		}
		if input == nil {
			input = &chatToolInput{}
			d.inputs[key] = input
		}
		if part != "" {
			input.data = append(input.data, part...)
			input.fragments++
			d.size += len(part)
		}
	}
	if finish != nil && *finish != "" {
		for k, input := range d.inputs {
			if k.choice == choice {
				input.finished = *finish == "tool_calls"
			}
		}
	}
}

// Only inspect the final concatenation. A delta may split an escape sequence.
// Never put the tool name, input or decoder error in the log.
func (d *chatToolDiagnostics) warning() string {
	if !d.toolFinish {
		return ""
	}
	if d.skipped != "" {
		return d.skipped
	}
	var first chatToolIndex
	var bad *chatToolInput
	for k, input := range d.inputs {
		if !input.finished || len(input.data) == 0 || common.Valid(input.data) {
			continue
		}
		if bad == nil || k.choice < first.choice || k.choice == first.choice && k.tool < first.tool {
			first, bad = k, input
		}
	}
	if bad == nil {
		return ""
	}
	return fmt.Sprintf("invalid_json choice=%d tool=%d fragments=%d bytes=%d", first.choice, first.tool, bad.fragments, len(bad.data))
}
