package model

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPricingExposesModelImageSizes(t *testing.T) {
	resetPricingEndpointTestTables(t)

	insertPricingEndpointChannel(t, 401, constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{})
	insertPricingEndpointAbility(t, 401, "qwen-image")
	insertPricingEndpointAbility(t, 401, "plain-image-model")
	require.NoError(t, DB.Create(&Model{
		ModelName:  "qwen-image",
		ImageSizes: `["1024x1024", "1664x928", "1024x1024", "bogus"]`,
		Status:     1,
		NameRule:   NameRuleExact,
	}).Error)

	InitChannelCache()
	byModel := make(map[string]Pricing)
	for _, pricing := range GetPricing() {
		byModel[pricing.ModelName] = pricing
	}

	require.Contains(t, byModel, "qwen-image")
	assert.Equal(t, []string{"1024x1024", "1664x928"}, byModel["qwen-image"].ImageSizes)
	// A model without configured sizes stays empty so clients fall back.
	require.Contains(t, byModel, "plain-image-model")
	assert.Empty(t, byModel["plain-image-model"].ImageSizes)
}
