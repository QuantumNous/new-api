package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateModelImageSizes(t *testing.T) {
	valid := []string{
		"",
		"   ",
		`["1024x1024"]`,
		`["1024x1024", "1664x928", "928x1664"]`,
		`[" 1024X1024 "]`,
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
		`["1024x1024x1024"]`,
	}
	for _, raw := range invalid {
		assert.Error(t, ValidateModelImageSizes(raw), "expected invalid: %q", raw)
	}
}

func TestParseModelImageSizesNormalizesAndDropsJunk(t *testing.T) {
	assert.Nil(t, ParseModelImageSizes(""))
	assert.Nil(t, ParseModelImageSizes("not json"))
	assert.Nil(t, ParseModelImageSizes(`["1024"]`))

	sizes := ParseModelImageSizes(`[" 1024X1024 ", "1024x1024", "1664x928", "oops", ""]`)
	assert.Equal(t, []string{"1024x1024", "1664x928"}, sizes)
}
