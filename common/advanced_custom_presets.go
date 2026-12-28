package common

import (
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// GetAdvancedCustomPreset returns fresh defaults.
func GetAdvancedCustomPreset(channelType int) *dto.AdvancedCustomConfig {
	switch channelType {
	case constant.ChannelTypeVLLM, constant.ChannelTypeSGLang, constant.ChannelTypeGPUStack:
	default:
		return nil
	}
	config := &dto.AdvancedCustomConfig{}
	addRoute := func(incomingPath, upstreamPath string) {
		config.Routes = append(config.Routes, dto.AdvancedCustomRoute{
			IncomingPath: incomingPath, UpstreamPath: upstreamPath, Converter: "none",
			Auth: &dto.AdvancedCustomRouteAuth{Type: dto.AdvancedCustomAuthTypeHeader, Name: "Authorization", Value: "Bearer {api_key}"},
		})
	}
	for _, path := range []string{"/v1/chat/completions", "/v1/completions", "/v1/responses", "/v1/embeddings", "/v1/messages", dto.AdvancedCustomModelListPath} {
		addRoute(path, path)
	}
	if channelType == constant.ChannelTypeGPUStack {
		for _, path := range []string{"/v1/images/generations", "/v1/images/edits", "/v1/audio/speech", "/v1/audio/transcriptions", "/v1/rerank"} {
			addRoute(path, path)
		}
		addRoute("/rerank", "/v1/rerank")
	}
	if channelType == constant.ChannelTypeSGLang {
		for _, path := range []string{"/v1/rerank", "/rerank"} {
			config.Routes = append(config.Routes, dto.AdvancedCustomRoute{
				IncomingPath: path, UpstreamPath: "/v1/rerank", Converter: dto.AdvancedCustomConverterSGLangRerank,
			})
		}
	}
	return config
}
