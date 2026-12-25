package common

import (
	"strings"

	"github.com/QuantumNous/new-api/relaykit/match"
)

var (
	// OpenAIResponseOnlyModels is a list of models that are only available for OpenAI responses.
	OpenAIResponseOnlyModels = []string{
		"o3-pro",
		"o3-deep-research",
		"o4-mini-deep-research",
	}
	ImageGenerationModels = []string{
		"dall-e-3",
		"dall-e-2",
		"prefix:dall-e", // Deprecated upstream models; retained for compatible routes.
		"gpt-image-",
		"qwen-image",
		"z-image",
		"wan2.7-image-pro",
		"wan2.7-image",
		"wan2.6-image",
		"wan2.6-t2i",
		"wan2.5-t2i-preview",
		"wan2.2-t2i-flash",
		"wan2.2-t2i-plus",
		"wanx2.1-t2i-turbo",
		"wanx2.1-t2i-plus",
		"wanx2.0-t2i-turbo",
		"prefix:imagen-",
		"flux-",
		"flux.1-",
	}
	AudioTranscriptionModels = []string{
		"whisper",
		"asr",
		"transcri",
	}
)

func IsOpenAIResponseOnlyModel(modelName string) bool {
	return match.Contains.Any(modelName, OpenAIResponseOnlyModels)
}

func IsImageGenerationModel(modelName string) bool {
	modelName = strings.ToLower(modelName)
	for _, m := range ImageGenerationModels {
		if prefix, ok := strings.CutPrefix(m, "prefix:"); ok {
			if match.Prefix.Match(modelName, prefix) {
				return true
			}
			continue
		}
		if match.Contains.Match(modelName, m) {
			return true
		}
	}
	return false
}

func IsAudioTranscriptionModel(modelName string) bool {
	modelName = strings.ToLower(modelName)
	for _, m := range AudioTranscriptionModels {
		if strings.Contains(modelName, m) {
			return true
		}
	}
	return false
}
