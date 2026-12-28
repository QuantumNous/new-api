package relay

import (
	"bytes"
	"net/url"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// Decide on the effective destination. An Advanced Custom route can override
// its base URL and a parameter override can replace the mapped model. Azure
// deployment names and third-party model aliases don't establish capability.
func unsupportedPromptCacheHints(info *relaycommon.RelayInfo, adaptor channel.Adaptor, body []byte) ([]string, error) {
	format := info.GetFinalRequestRelayFormat()
	if format != types.RelayFormatOpenAI && format != types.RelayFormatOpenAIResponses {
		return nil, nil
	}
	switch info.ChannelType {
	case constant.ChannelTypeOpenAI, constant.ChannelTypeCodex, constant.ChannelTypeAdvancedCustom:
	default:
		return nil, nil
	}
	if !bytes.Contains(body, []byte("prompt_cache_")) && !bytes.Contains(body, []byte(`\u`)) {
		return nil, nil
	}
	target, err := adaptor.GetRequestURL(info)
	if err != nil {
		return nil, nil
	}
	endpoint, err := url.Parse(target)
	if err != nil || endpoint.Scheme != "https" || (endpoint.Port() != "" && endpoint.Port() != "443") {
		return nil, nil
	}
	path := "/" + strings.Trim(endpoint.EscapedPath(), "/")
	switch strings.ToLower(endpoint.Hostname()) {
	case "chatgpt.com":
		if path != "/backend-api/codex/responses" && path != "/backend-api/codex/responses/compact" {
			return nil, nil
		}
	case "api.openai.com":
		if path != "/v1/chat/completions" && path != "/v1/responses" && path != "/v1/responses/compact" {
			return nil, nil
		}
		if !dto.RejectsOpenAIPromptCacheBreakpoints(ojson.GetBytesNoCopy(body, "model").String()) {
			return nil, nil
		}
	default:
		return nil, nil
	}
	return relayconvert.OpenAIPromptCacheHintPaths(body, format)
}

// finalizeTextRequest runs after conversion and parameter overrides. Egress
// must inspect exactly the body that will be sent, including any downgrade.
func finalizeTextRequest(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.Adaptor, body []byte) ([]byte, *types.NewAPIError) {
	paths, err := unsupportedPromptCacheHints(info, adaptor, body)
	if err != nil {
		return nil, newConvertRequestFailedError(c, info, err)
	}
	if len(paths) > 0 {
		diagnostics := []types.ConversionDiagnostic{{
			Code:     "explicit_cache_unsupported",
			Path:     paths[0],
			From:     info.RelayFormat,
			To:       info.GetFinalRequestRelayFormat(),
			Severity: types.ConversionDiagnosticWarning,
			Message:  "The upstream does not support explicit prompt cache options or breakpoints",
		}}
		if err := types.RejectConversionLoss(info.ConvOptions().EffectiveToolLossPolicy(), diagnostics); err != nil {
			return nil, newConvertRequestFailedError(c, info, err)
		}
		doc := ojson.NewDoc(body)
		for _, path := range paths {
			if err := relaycommon.DeleteJSONMember(doc, path); err != nil {
				return nil, newConvertRequestFailedError(c, info, err)
			}
		}
		body = doc.Bytes()
		info.RecordConversionDiagnostics(c, diagnostics)
	}
	return body, requestplugin.Egress(c, info, body)
}
