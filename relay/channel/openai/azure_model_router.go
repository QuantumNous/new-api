package openai

import (
	"slices"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
)

// azureModelRouterDeployment returns the Model Router deployment an Azure
// channel sends this request to, and whether the router applies at all.
//
// With Model Router enabled, chat completions, Claude Messages (relayed as
// chat completions) and Responses requests go to the router deployment; the
// router picks the underlying model from the routing mode and model subset
// configured on the deployment in Azure. If AzureModelRouterModels is set,
// only requests for those client model names (or their names without a
// reasoning effort suffix) are routed and other models keep their own
// deployments; if it is empty, every model on the channel is routed. Model
// Router serves no other endpoints, so embeddings, images, audio and
// realtime keep using their own deployments.
//
// Only the deployment in the URL and the model in the request body change.
// info.UpstreamModelName keeps the requested model so its request rules
// still apply, and billing keeps using the requested model.
func azureModelRouterDeployment(info *relaycommon.RelayInfo) (string, bool) {
	if info == nil || info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeAzure {
		return "", false
	}
	settings := info.ChannelOtherSettings
	if !settings.AzureModelRouterEnabled {
		return "", false
	}
	switch info.RelayMode {
	case relayconstant.RelayModeChatCompletions, relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
	default:
		if info.RelayFormat != types.RelayFormatClaude {
			return "", false
		}
	}
	if len(settings.AzureModelRouterModels) > 0 &&
		!slices.Contains(settings.AzureModelRouterModels, info.OriginModelName) &&
		!slices.Contains(settings.AzureModelRouterModels, hostreasoning.BaseModelName(info.OriginModelName)) {
		return "", false
	}
	return settings.AzureModelRouterDeploymentName(), true
}
