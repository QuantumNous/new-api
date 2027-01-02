package openai

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageRequestForOpenAIStripsProviderFieldsForStandardChannel(t *testing.T) {
	seed := int64(0)
	promptExtend := false
	watermark := false
	request := dto.ImageRequest{
		Model:          "gpt-image-1",
		Prompt:         "a red fox",
		Size:           "1024x1024",
		Seed:           &seed,
		NegativePrompt: "blurry",
		PromptExtend:   &promptExtend,
		Watermark:      &watermark,
	}

	stripped := imageRequestForOpenAI(
		&relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType: constant.ChannelTypeOpenAI,
			},
		},
		request,
	)
	require.Nil(t, stripped.Seed)
	assert.Empty(t, stripped.NegativePrompt)
	require.Nil(t, stripped.PromptExtend)
	require.Nil(t, stripped.Watermark)
	assert.Equal(t, "gpt-image-1", stripped.Model)
	assert.Equal(t, "a red fox", stripped.Prompt)
	assert.Equal(t, "1024x1024", stripped.Size)

	// A non-OpenAI channel keeps the provider fields for its own adaptor.
	preserved := imageRequestForOpenAI(nil, request)
	require.NotNil(t, preserved.Seed)
	assert.Equal(t, int64(0), *preserved.Seed)
	assert.Equal(t, "blurry", preserved.NegativePrompt)
	require.NotNil(t, preserved.PromptExtend)
	assert.False(t, *preserved.PromptExtend)
	require.NotNil(t, preserved.Watermark)
	assert.False(t, *preserved.Watermark)
}

func TestConvertImageRequestStripsProviderFieldsForOpenAIGeneration(t *testing.T) {
	seed := int64(7)
	promptExtend := true
	request := dto.ImageRequest{
		Model:          "gpt-image-1",
		Prompt:         "a red fox",
		Seed:           &seed,
		NegativePrompt: "blurry",
		PromptExtend:   &promptExtend,
	}

	converted, err := (&Adaptor{}).ConvertImageRequest(
		nil,
		&relaycommon.RelayInfo{
			RelayMode: relayconstant.RelayModeImagesGenerations,
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType: constant.ChannelTypeOpenAI,
			},
		},
		request,
	)
	require.NoError(t, err)
	result, ok := converted.(dto.ImageRequest)
	require.True(t, ok)
	require.Nil(t, result.Seed)
	assert.Empty(t, result.NegativePrompt)
	require.Nil(t, result.PromptExtend)
}
