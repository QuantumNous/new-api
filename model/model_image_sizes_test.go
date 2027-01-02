package model

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateModelImageSizes(t *testing.T) {
	valid := []string{
		"",
		"   ",
		`["1024x1024"]`,
		`["1024x1024", "1664x928", "928x1664"]`,
		`[" 1024X1024 "]`,
		imageSizesJSON(64),
	}
	for _, raw := range valid {
		assert.NoError(t, ValidateModelImageSizes(raw), "expected valid: %q", raw)
	}

	invalid := []string{
		`not json`,
		`{"1024x1024": true}`,
		`["1024"]`,
		`["1024*1024"]`,
		`["0x1024"]`,
		`[""]`,
		`["1024x1024", 2048]`,
		`[1024]`,
		`["1024x1024x1024"]`,
		`null`,
		imageSizesJSON(65),
	}
	for _, raw := range invalid {
		assert.Error(t, ValidateModelImageSizes(raw), "expected invalid: %q", raw)
	}
}

func TestParseModelImageSizesNormalizesAndDropsJunk(t *testing.T) {
	assert.Nil(t, ParseModelImageSizes(""))
	assert.Nil(t, ParseModelImageSizes("not json"))
	assert.Nil(t, ParseModelImageSizes(`["1024"]`))
	assert.Nil(t, ParseModelImageSizes(`[]`))
	assert.Nil(t, ParseModelImageSizes(`null`))
	assert.Nil(t, ParseModelImageSizes(`{"1024x1024": true}`))
	assert.Nil(t, ParseModelImageSizes(`[2048]`))

	sizes := ParseModelImageSizes(`[" 1024X1024 ", 2048, "1024x1024", "1664x928", "oops", "", null, true]`)
	assert.Equal(t, []string{"1024x1024", "1664x928"}, sizes)

	capped := ParseModelImageSizes(imageSizesJSON(70))
	require.Len(t, capped, maxModelImageSizes)
	assert.Equal(t, "1x1024", capped[0])
	assert.Equal(t, "64x1024", capped[63])
}

func TestModelUpdatePersistsImageSizes(t *testing.T) {
	resetPricingEndpointTestTables(t)
	require.NoError(t, DB.AutoMigrate(&Option{}))
	t.Cleanup(func() {
		require.NoError(t, DB.Where(&Option{Key: "metadata_sync_lock"}).Delete(&Option{}).Error)
	})

	record := &Model{ModelName: "update-image-sizes", ImageSizes: `["1024x1024"]`, Status: 1, NameRule: NameRuleExact}
	require.NoError(t, DB.Create(record).Error)

	var stored Model
	require.NoError(t, DB.Where("model_name = ?", "update-image-sizes").First(&stored).Error)
	stored.ImageSizes = `["1024x1024","1664x928"]`
	require.NoError(t, stored.Update())

	var reloaded Model
	require.NoError(t, DB.First(&reloaded, stored.Id).Error)
	assert.Equal(t, `["1024x1024","1664x928"]`, reloaded.ImageSizes)
}

func imageSizesJSON(count int) string {
	raw := "["
	for i := 1; i <= count; i++ {
		if i > 1 {
			raw += ","
		}
		raw += fmt.Sprintf(`"%dx1024"`, i)
	}
	return raw + "]"
}
