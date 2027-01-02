package model

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// Image size entries describe concrete pixel dimensions in "<width>x<height>"
// form. They live on the models table as a JSON array of strings, mirroring
// the Endpoints column, and are surfaced through /api/pricing so clients can
// build their size pickers from per-model capability instead of a global list.
const maxModelImageSizes = 64

var imageSizePattern = regexp.MustCompile(`^[1-9]\d{0,4}x[1-9]\d{0,4}$`)

// ValidateModelImageSizes accepts an empty value or a JSON array of
// "<width>x<height>" strings; anything else is rejected so the pricing feed
// never carries unusable sizes.
func ValidateModelImageSizes(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var value any
	if err := common.UnmarshalJsonStr(raw, &value); err != nil {
		return fmt.Errorf("invalid image sizes: %w", err)
	}
	items, ok := value.([]any)
	if !ok {
		return errors.New("image sizes must be a JSON array of \"<width>x<height>\" strings")
	}
	if len(items) > maxModelImageSizes {
		return fmt.Errorf("image sizes must not exceed %d entries", maxModelImageSizes)
	}
	for _, item := range items {
		text, ok := item.(string)
		if !ok || strings.TrimSpace(text) == "" {
			return errors.New("image sizes must be non-empty strings")
		}
		if !imageSizePattern.MatchString(strings.ToLower(strings.TrimSpace(text))) {
			return fmt.Errorf("invalid image size %q: expected <width>x<height>", text)
		}
	}
	return nil
}

// ParseModelImageSizes normalizes the stored JSON into pricing entries,
// dropping malformed or duplicate values. Non-string entries are skipped so a
// single bad value cannot hide every valid size for the model.
func ParseModelImageSizes(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var value any
	if err := common.UnmarshalJsonStr(raw, &value); err != nil {
		return nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	sizes := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			continue
		}
		size := strings.ToLower(strings.TrimSpace(text))
		if len(sizes) >= maxModelImageSizes || !imageSizePattern.MatchString(size) || seen[size] {
			continue
		}
		seen[size] = true
		sizes = append(sizes, size)
	}
	if len(sizes) == 0 {
		return nil
	}
	return sizes
}
