package openai

import (
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// azureModelRouterDeployment returns the Model Router deployment an Azure
// channel sends this request to, and whether the router applies at all.
//
// With Model Router enabled, every chat completions, Claude Messages (relayed
// as chat completions) and Responses request on the channel goes to the
// router deployment, whatever model the client asked for; the router picks
// the underlying model from the routing mode and model subset configured on
// the deployment in Azure. Model Router serves no other endpoints, so
// embeddings, images, audio and realtime keep using their own deployments.
//
// Only the deployment in the URL and the model in the request body change.
// info.UpstreamModelName keeps the requested model so its request rules
// still apply, and billing keeps using the requested model.
func azureModelRouterDeployment(info *relaycommon.RelayInfo) (string, bool) {
	if info == nil || info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeAzure {
		return "", false
	}
	if !info.ChannelOtherSettings.AzureModelRouterEnabled {
		return "", false
	}
	switch info.RelayMode {
	case relayconstant.RelayModeChatCompletions, relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		return info.ChannelOtherSettings.AzureModelRouterDeploymentName(), true
	}
	if info.RelayFormat == types.RelayFormatClaude {
		return info.ChannelOtherSettings.AzureModelRouterDeploymentName(), true
	}
	return "", false
}
