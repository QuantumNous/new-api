package pluginkit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateV1MetaEnforcesTaskPluginKeyLength(t *testing.T) {
	meta := Meta{APIVersion: 1, Key: strings.Repeat("a", 30), Name: "Test", Version: "1.0.0", Author: AuthorMeta{Name: "Test"}, Models: []string{"model"}, FetchMode: "per_task"}
	require.NoError(t, ValidateV1Meta(meta))

	meta.Key += "a"
	require.ErrorContains(t, ValidateV1Meta(meta), "must not exceed 30 characters")
}

func TestRegistryRequiresValidPluginAuthor(t *testing.T) {
	missing := strings.Replace(
		routingTestPluginSource("missing-author", 0, `["model"]`, "", ""),
		`author: {name: "Test"},`,
		"",
		1,
	)
	_, err := CompilePlugin(missing, Options{})
	require.ErrorContains(t, err, "author must be an object")

	meta := Meta{
		APIVersion: 1,
		Key:        "author-url",
		Name:       "Author URL",
		Version:    "1.0.0",
		Author:     AuthorMeta{Name: "Test", URL: "ftp://example.com/profile"},
		Models:     []string{"model"},
		FetchMode:  "per_task",
	}
	require.ErrorContains(t, ValidateV1Meta(meta), "absolute HTTP(S)")
	meta.Author.URL = "https://example.com/profile"
	require.NoError(t, ValidateV1Meta(meta))
}

func TestRegistryRequiresArtifactHooksAsPair(t *testing.T) {
	for _, hook := range []string{"listArtifacts", "buildContentRequest"} {
		t.Run(hook, func(t *testing.T) {
			source := routingTestPluginSource(
				"artifact-hook-pair",
				0,
				`["model"]`,
				"",
				"export function "+hook+"() { return []; }",
			)
			_, err := CompilePlugin(source, Options{})
			require.ErrorContains(t, err, "must export listArtifacts and buildContentRequest together")
		})
	}
}

func TestRegistryDecodesAndValidatesUsageSchema(t *testing.T) {
	withoutSchema, err := CompilePlugin(
		routingTestPluginSource("usage-schema-absent", 0, `["model"]`, "", ""),
		Options{},
	)
	require.NoError(t, err)
	assert.Nil(t, withoutSchema.Meta.UsageSchema)

	valid := routingTestPluginSource(
		"usage-schema",
		0,
		`["model"]`,
		`usageSchema: {
			duration: {type: "number", unit: "second", description: "Generated video duration."},
			count: {type: "number", unit: "count"},
			tokens: {type: "number", unit: "token", description: "Upstream billing tokens."},
			credits: {type: "number", unit: "credit", description: "Vendor resource-pack units."},
			mode: {enum: ["std", "pro"], description: "Provider quality tier."},
			generate_audio: {type: "boolean", description: "Whether audio is generated."},
		},
		usageExamples: [{label: "std · 1s", facts: {duration: 1, count: 1, tokens: 1, credits: 1, mode: "std", generate_audio: true}}],`,
		"",
	)
	plugin, err := CompilePlugin(valid, Options{})
	require.NoError(t, err)
	assert.Equal(t, "number", plugin.Meta.UsageSchema["duration"].Type)
	assert.Equal(t, "second", plugin.Meta.UsageSchema["duration"].Unit)
	assert.Equal(t, LocalizedText{"en": "Generated video duration."}, plugin.Meta.UsageSchema["duration"].Description)
	assert.Equal(t, "number", plugin.Meta.UsageSchema["count"].Type)
	assert.Equal(t, "count", plugin.Meta.UsageSchema["count"].Unit)
	assert.Equal(t, "number", plugin.Meta.UsageSchema["tokens"].Type)
	assert.Equal(t, "token", plugin.Meta.UsageSchema["tokens"].Unit)
	assert.Equal(t, LocalizedText{"en": "Upstream billing tokens."}, plugin.Meta.UsageSchema["tokens"].Description)
	assert.Equal(t, "number", plugin.Meta.UsageSchema["credits"].Type)
	assert.Equal(t, "credit", plugin.Meta.UsageSchema["credits"].Unit)
	assert.Equal(t, LocalizedText{"en": "Vendor resource-pack units."}, plugin.Meta.UsageSchema["credits"].Description)
	assert.Equal(t, []string{"std", "pro"}, plugin.Meta.UsageSchema["mode"].Enum)
	assert.Equal(t, LocalizedText{"en": "Provider quality tier."}, plugin.Meta.UsageSchema["mode"].Description)
	assert.Equal(t, "boolean", plugin.Meta.UsageSchema["generate_audio"].Type)
	assert.Equal(t, LocalizedText{"en": "Whether audio is generated."}, plugin.Meta.UsageSchema["generate_audio"].Description)
	require.Len(t, plugin.Meta.UsageExamples, 1)
	assert.Equal(t, "std · 1s", plugin.Meta.UsageExamples[0].Label)
	assert.Equal(t, int64(1), plugin.Meta.UsageExamples[0].Facts["tokens"])

	tests := []struct {
		name          string
		declaration   string
		expectedError string
	}{
		{
			name:          "unsupported numeric unit",
			declaration:   `{type: "number", unit: "minute"}`,
			expectedError: "unit must be second, count, token, or credit",
		},
		{
			name:          "track duration limit does not relax counts",
			declaration:   `{type: "number", unit: "count", maxSeconds: 43200}`,
			expectedError: "maxSeconds requires a number field with second unit",
		},
		{
			name:          "zero duration limit",
			declaration:   `{type: "number", unit: "second", maxSeconds: 0}`,
			expectedError: "maxSeconds must be positive",
		},
		{
			name:          "fractional duration limit",
			declaration:   `{type: "number", unit: "second", maxSeconds: 1.5}`,
			expectedError: "maxSeconds must be an integer",
		},
		{
			name:          "duration limit exceeds aggregate bound",
			declaration:   `{type: "number", unit: "second", maxSeconds: 5529601}`,
			expectedError: "maxSeconds must be between",
		},
		{
			name:          "boolean cannot mix unit",
			declaration:   `{type: "boolean", unit: "second"}`,
			expectedError: "cannot combine boolean with unit",
		},
		{
			name:          "enum cannot mix numeric shape",
			declaration:   `{type: "number", unit: "second", enum: ["std"]}`,
			expectedError: "cannot combine enum with type or unit",
		},
		{
			name:          "enum values must be unique",
			declaration:   `{enum: ["std", "std"]}`,
			expectedError: "enum values must be unique",
		},
		{
			name:          "enum must not be empty",
			declaration:   `{enum: []}`,
			expectedError: "enum must contain at least one value",
		},
		{
			name:          "empty enum cannot be hidden in numeric shape",
			declaration:   `{type: "number", unit: "second", enum: []}`,
			expectedError: "cannot combine enum with type or unit",
		},
		{
			name:          "unknown property",
			declaration:   `{type: "number", unit: "second", maximum: 5}`,
			expectedError: `unknown property "maximum"`,
		},
		{
			name:          "description must be a string or object",
			declaration:   `{type: "number", unit: "second", description: 5}`,
			expectedError: "description must be a string or object",
		},
		{
			name:          "description is bounded",
			declaration:   `{type: "number", unit: "second", description: "` + strings.Repeat("x", 257) + `"}`,
			expectedError: "description must not exceed 256 characters",
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			source := routingTestPluginSource(
				"invalid-usage-schema",
				0,
				`["model"]`,
				`usageSchema: {value: `+testCase.declaration+`},`,
				"",
			)
			_, err := CompilePlugin(source, Options{})
			require.ErrorContains(t, err, testCase.expectedError)
		})
	}

	for _, testCase := range []struct {
		name          string
		metaFields    string
		expectedError string
	}{
		{
			name:          "explicit null",
			metaFields:    `usageSchema: null,`,
			expectedError: "usageSchema must be an object",
		},
		{
			name:          "leading whitespace in key",
			metaFields:    `usageSchema: {" duration": {type: "number", unit: "second"}},`,
			expectedError: "keys must be non-empty canonical names",
		},
		{
			name:          "trailing whitespace in key",
			metaFields:    `usageSchema: {"duration ": {type: "number", unit: "second"}},`,
			expectedError: "keys must be non-empty canonical names",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			source := routingTestPluginSource(
				"invalid-usage-schema",
				0,
				`["model"]`,
				testCase.metaFields,
				"",
			)
			_, err := CompilePlugin(source, Options{})
			require.ErrorContains(t, err, testCase.expectedError)
		})
	}

	t.Run("second-only schema may omit usageExamples", func(t *testing.T) {
		plugin, err := CompilePlugin(
			routingTestPluginSource(
				"usage-examples-optional",
				0,
				`["model"]`,
				`usageSchema: {seconds: {type: "number", unit: "second"}},`,
				"",
			),
			Options{},
		)
		require.NoError(t, err)
		assert.Empty(t, plugin.Meta.UsageExamples)
	})

	t.Run("ValidateV1Meta preserves explicit empty enum presence", func(t *testing.T) {
		meta := Meta{
			APIVersion: 1,
			Key:        "invalid-usage-schema",
			Name:       "Invalid Usage Schema",
			Version:    "1.0.0",
			Author:     AuthorMeta{Name: "Test"},
			Models:     []string{"model"},
			FetchMode:  "per_task",
			UsageSchema: map[string]UsageFieldSchema{
				"duration": {Type: "number", Unit: "second", Enum: []string{}},
			},
		}
		require.ErrorContains(t, ValidateV1Meta(meta), "cannot combine enum with type or unit")
	})
}

func TestRegistryValidatesUsageExamples(t *testing.T) {
	tokenSchema := `usageSchema: {tokens: {type: "number", unit: "token"}, mode: {enum: ["std", "pro"]}},`
	validExample := `{label: "std · 1 token", facts: {tokens: 1, mode: "std"}}`

	for _, testCase := range []struct {
		name          string
		metaFields    string
		expectedError string
	}{
		{
			name:          "missing schema key",
			metaFields:    tokenSchema + `usageExamples: [{label: "std", facts: {tokens: 1}}],`,
			expectedError: `facts missing key "mode"`,
		},
		{
			name:          "undeclared facts key",
			metaFields:    tokenSchema + `usageExamples: [{label: "std", facts: {tokens: 1, mode: "std", extra: 1}}],`,
			expectedError: `undeclared key "extra"`,
		},
		{
			name:          "enum value must be declared",
			metaFields:    tokenSchema + `usageExamples: [{label: "ultra", facts: {tokens: 1, mode: "ultra"}}],`,
			expectedError: "enum is not an allowed value",
		},
		{
			name:          "token unit requires at least one example",
			metaFields:    `usageSchema: {tokens: {type: "number", unit: "token"}},`,
			expectedError: "usageExamples is required when usageSchema declares a token unit",
		},
		{
			name:          "cap is 16 examples",
			metaFields:    tokenSchema + `usageExamples: [` + strings.Repeat(validExample+",", 16) + validExample + `],`,
			expectedError: "must not exceed 16 entries",
		},
		{
			name:          "label must be non-empty",
			metaFields:    tokenSchema + `usageExamples: [{label: "   ", facts: {tokens: 1, mode: "std"}}],`,
			expectedError: "label is required",
		},
		{
			name:          "label is bounded",
			metaFields:    tokenSchema + `usageExamples: [{label: "` + strings.Repeat("x", 49) + `", facts: {tokens: 1, mode: "std"}}],`,
			expectedError: "label must not exceed 48 characters",
		},
		{
			name:          "usageExamples requires usageSchema",
			metaFields:    `usageExamples: [{label: "std", facts: {tokens: 1}}],`,
			expectedError: "usageExamples requires usageSchema",
		},
		{
			name:          "token value must stay within the int32 bound",
			metaFields:    tokenSchema + `usageExamples: [{label: "overflow", facts: {tokens: 2147483648, mode: "std"}}],`,
			expectedError: "exceeds the host limit",
		},
		{
			name:          "second value must stay within the duration bound",
			metaFields:    `usageSchema: {seconds: {type: "number", unit: "second"}}, usageExamples: [{label: "too long", facts: {seconds: 3601}}],`,
			expectedError: "exceeds the host limit",
		},
		{
			name:          "negative number is rejected",
			metaFields:    tokenSchema + `usageExamples: [{label: "neg", facts: {tokens: -1, mode: "std"}}],`,
			expectedError: "finite non-negative number",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			source := routingTestPluginSource(
				"invalid-usage-examples",
				0,
				`["model"]`,
				testCase.metaFields,
				"",
			)
			_, err := CompilePlugin(source, Options{})
			require.ErrorContains(t, err, testCase.expectedError)
		})
	}

	t.Run("long recording examples respect their field limit", func(t *testing.T) {
		schema := `usageSchema: {seconds: {type:"number", unit:"second", maxSeconds:43200}},`
		_, err := CompilePlugin(routingTestPluginSource("speech", 0, `["model"]`,
			schema+`usageExamples:[{label:"12h", facts:{seconds:43200}}],`, ""), Options{})
		require.NoError(t, err)
		_, err = CompilePlugin(routingTestPluginSource("speech", 0, `["model"]`,
			schema+`usageExamples:[{label:"too long", facts:{seconds:43201}}],`, ""), Options{})
		require.ErrorContains(t, err, "exceeds the host limit")
	})

	t.Run("accepts a complete token example vector", func(t *testing.T) {
		plugin, err := CompilePlugin(
			routingTestPluginSource(
				"valid-usage-examples",
				0,
				`["model"]`,
				tokenSchema+`usageExamples: [`+validExample+`],`,
				"",
			),
			Options{},
		)
		require.NoError(t, err)
		require.Len(t, plugin.Meta.UsageExamples, 1)
		assert.Equal(t, "std · 1 token", plugin.Meta.UsageExamples[0].Label)
		assert.Equal(t, "std", plugin.Meta.UsageExamples[0].Facts["mode"])
	})

	t.Run("ValidateV1Meta rejects a token schema without examples", func(t *testing.T) {
		meta := Meta{
			APIVersion: 1,
			Key:        "token-examples",
			Name:       "Token Examples",
			Version:    "1.0.0",
			Author:     AuthorMeta{Name: "Test"},
			Models:     []string{"model"},
			FetchMode:  "per_task",
			UsageSchema: map[string]UsageFieldSchema{
				"tokens": {Type: "number", Unit: "token"},
			},
		}
		require.ErrorContains(t, ValidateV1Meta(meta), "usageExamples is required when usageSchema declares a token unit")
		meta.UsageExamples = []UsageExample{{Label: "1 token", Facts: map[string]any{"tokens": 1}}}
		require.NoError(t, ValidateV1Meta(meta))
	})
}

func TestRegistryValidatesChannelTypes(t *testing.T) {
	base := Meta{
		APIVersion: 1,
		Key:        "compat",
		Name:       "Compat",
		Version:    "1.0.0",
		Author:     AuthorMeta{Name: "Test"},
		Models:     []string{"model"},
		FetchMode:  "per_task",
	}
	for _, testCase := range []struct {
		name         string
		channelTypes []int
		wantErr      string
	}{
		{name: "valid list", channelTypes: []int{55, 1}},
		{name: "empty list", channelTypes: nil},
		{name: "zero rejected", channelTypes: []int{0}, wantErr: "positive channel types"},
		{name: "negative rejected", channelTypes: []int{-1}, wantErr: "positive channel types"},
		{name: "task plugin type rejected", channelTypes: []int{ChannelTypeTaskPlugin}, wantErr: "task plugin channel type"},
		{name: "new api type rejected", channelTypes: []int{ChannelTypeNewAPI}, wantErr: "New API channel type"},
		{name: "duplicates rejected", channelTypes: []int{1, 1}, wantErr: "must be unique"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			meta := base
			meta.ChannelTypes = testCase.channelTypes
			err := ValidateV1Meta(meta)
			if testCase.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, testCase.wantErr)
		})
	}

	for _, testCase := range []struct {
		name          string
		metaFields    string
		expectedError string
	}{
		{
			name:          "removed channelType field",
			metaFields:    `channelType: 55,`,
			expectedError: "channelType is no longer supported; declare channelTypes instead",
		},
		{
			name:          "removed compatibleChannelTypes field",
			metaFields:    `compatibleChannelTypes: [1],`,
			expectedError: "compatibleChannelTypes is no longer supported; declare channelTypes instead",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			source := fmt.Sprintf(`
export const meta = {
	apiVersion: 1, key: "legacy-field", name: "Legacy", version: "1.0.0",
	author: {name: "Test"}, models: ["model"], fetchMode: "per_task", %s
};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`, testCase.metaFields)
			_, err := CompilePlugin(source, Options{})
			require.ErrorContains(t, err, testCase.expectedError)
		})
	}
}

func TestRegistryNormalizesBaseURL(t *testing.T) {
	absent, err := CompilePlugin(routingTestPluginSource("base-url-absent", 0, `["model"]`, "", ""), Options{})
	require.NoError(t, err)
	assert.Empty(t, absent.Meta.BaseURL)

	_, err = CompilePlugin(routingTestPluginSource("base-url-type", 0, `["model"]`, "baseUrl: 1,", ""), Options{})
	require.ErrorContains(t, err, "baseUrl must be a string")

	tests := []struct {
		name      string
		input     string
		want      string
		wantError string
	}{
		{name: "https accepted", input: "https://api.example.com", want: "https://api.example.com"},
		{name: "http accepted", input: "http://api.example.com", want: "http://api.example.com"},
		{name: "loopback with port accepted", input: "http://127.0.0.1:8000", want: "http://127.0.0.1:8000"},
		{name: "ipv6 literal with port and path accepted", input: "http://[::1]:8000/api/", want: "http://[::1]:8000/api"},
		{name: "trailing slashes stripped", input: "https://api.example.com/v1//", want: "https://api.example.com/v1"},
		{name: "scheme and host lowercased, path preserved", input: "HTTPS://API.Example.COM/V1", want: "https://api.example.com/V1"},
		{name: "userinfo rejected", input: "https://user:pass@api.example.com", wantError: "credentials"},
		{name: "query rejected", input: "https://api.example.com/?x=1", wantError: "query or fragment"},
		{name: "fragment rejected", input: "https://api.example.com/#x", wantError: "query or fragment"},
		{name: "non-http scheme rejected", input: "ftp://api.example.com", wantError: "http or https"},
		{name: "relative value rejected", input: "/v1", wantError: "absolute"},
		{name: "non-ascii host rejected", input: "https://例子.com", wantError: "ASCII"},
		{name: "embedded whitespace rejected", input: "https://api.example.com/a b", wantError: "whitespace"},
		{name: "192 characters rejected", input: "https://api.example.com/" + strings.Repeat("a", 168), wantError: "191"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			loaded, err := CompilePlugin(routingTestPluginSource("base-url", 0, `["model"]`, fmt.Sprintf("baseUrl: %q,", test.input), ""), Options{})
			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, loaded.Meta.BaseURL)
		})
	}
}

func TestRegistryNormalizesAllowedHosts(t *testing.T) {
	tests := []struct {
		name      string
		hosts     string
		want      []string
		wantError string
	}{
		{name: "hostname lowercased", hosts: `["Upload.Example.com"]`, want: []string{"upload.example.com"}},
		{name: "host with port accepted", hosts: `["upload.example.com:8443"]`, want: []string{"upload.example.com:8443"}},
		{name: "bracketed ipv6 with port accepted", hosts: `["[::1]:8080"]`, want: []string{"[::1]:8080"}},
		{name: "bracketed ipv6 accepted", hosts: `["[::1]"]`, want: []string{"[::1]"}},
		{name: "bare ipv6 normalized to brackets", hosts: `["::1"]`, want: []string{"[::1]"}},
		{name: "scheme rejected", hosts: `["https://upload.example.com"]`, wantError: "without schemes"},
		{name: "path rejected", hosts: `["upload.example.com/v1"]`, wantError: "without schemes"},
		{name: "credentials rejected", hosts: `["user@upload.example.com"]`, wantError: "without schemes"},
		{name: "port out of range rejected", hosts: `["upload.example.com:99999"]`, wantError: "between 1 and 65535"},
		{name: "non-numeric port rejected", hosts: `["upload.example.com:abc"]`, wantError: "between 1 and 65535"},
		{name: "malformed ipv6 rejected", hosts: `["fe80::1::2"]`, wantError: "bracketed"},
		{name: "duplicate after normalization rejected", hosts: `["a.example.com", "A.example.com"]`, wantError: "unique"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			loaded, err := CompilePlugin(routingTestPluginSource("hosts", 0, `["model"]`, "allowedHosts: "+test.hosts+",", ""), Options{})
			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, loaded.Meta.AllowedHosts)
		})
	}
}

func TestRegistryRejectsImageReferencesInMetaIcon(t *testing.T) {
	for _, icon := range []string{"data:image/png;base64,iVBORw0KGgo=", "https://example.com/icon.png"} {
		_, err := CompilePlugin(routingTestPluginSource("icon-ref", 0, `["model"]`, fmt.Sprintf("icon: %q,", icon), ""), Options{})
		require.ErrorContains(t, err, "icon.svg or icon.png file")
	}
}

func TestDecodeIconDataURI(t *testing.T) {
	svg := func(body string) string {
		return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(body))
	}
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, make([]byte, 16)...)
	tests := []struct {
		name      string
		icon      string
		wantType  string
		wantError string
	}{
		{name: "small svg accepted", icon: svg(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 16 16"><defs><circle id="a" cx="8" cy="8" r="6" fill="#0af"/></defs><use xlink:href="#a"/><style>@media (prefers-color-scheme: dark) { circle { fill: #fff } }</style></svg>`), wantType: "image/svg+xml"},
		{name: "small png accepted", icon: "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes), wantType: "image/png"},
		{name: "svg script element rejected", icon: svg(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), wantError: "script"},
		{name: "svg foreignObject rejected", icon: svg(`<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><div/></foreignObject></svg>`), wantError: "foreignObject"},
		{name: "svg event handler attribute rejected", icon: svg(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), wantError: "event handler"},
		{name: "svg external image href rejected", icon: svg(`<svg xmlns="http://www.w3.org/2000/svg"><image href="https://evil.example/a.png"/></svg>`), wantError: "external"},
		{name: "svg javascript href with entity split rejected", icon: svg(`<svg xmlns="http://www.w3.org/2000/svg"><a href="java&#10;script:alert(1)"><text>x</text></a></svg>`), wantError: "external"},
		{name: "svg style import rejected", icon: svg(`<svg xmlns="http://www.w3.org/2000/svg"><style>@import url(evil.css)</style></svg>`), wantError: "external"},
		{name: "svg doctype rejected", icon: svg(`<!DOCTYPE svg [<!ENTITY x "y">]><svg xmlns="http://www.w3.org/2000/svg"/>`), wantError: "DOCTYPE"},
		{name: "non-svg root rejected", icon: svg(`<html><svg/></html>`), wantError: "root element"},
		{name: "malformed svg rejected", icon: svg(`<svg xmlns="http://www.w3.org/2000/svg"><g></svg>`), wantError: "well-formed"},
		{name: "non-image media type rejected", icon: "data:text/html;base64," + base64.StdEncoding.EncodeToString([]byte("<b>x</b>")), wantError: "image/png"},
		{name: "charset parameter rejected", icon: "data:image/svg+xml;charset=utf-8;base64," + base64.StdEncoding.EncodeToString([]byte("<svg/>")), wantError: "image/png"},
		{name: "missing data prefix rejected", icon: "image/png;base64,iVBORw0KGgo=", wantError: "image/png"},
		{name: "malformed base64 rejected", icon: "data:image/png;base64,@@@", wantError: "base64"},
		{name: "png signature enforced", icon: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("not a png")), wantError: "not a PNG"},
		{name: "oversize payload rejected", icon: svg(`<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat("<g/>", 140000) + `</svg>`), wantError: "must not exceed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mediaType, data, err := DecodeIconDataURI(test.icon)
			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.wantType, mediaType)
			assert.NotEmpty(t, data)
		})
	}
}

func TestPluginDisplayMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		priority     int
		website      string
		invalid      bool
	}{
		{name: "omitted"},
		{name: "zero and empty", fields: `sortPriority: 0, website: "",`},
		{name: "positive", fields: `sortPriority: 20, website: " https://example.com/docs?q=1#intro ",`, priority: 20, website: "https://example.com/docs?q=1#intro"},
		{name: "minimum", fields: `sortPriority: -2147483648,`, priority: -2147483648},
		{name: "maximum", fields: `sortPriority: 2147483647,`, priority: 2147483647},
		{name: "underflow", fields: `sortPriority: -2147483649,`, invalid: true},
		{name: "overflow", fields: `sortPriority: 2147483648,`, invalid: true},
		{name: "fraction", fields: `sortPriority: 1.5,`, invalid: true},
		{name: "numeric string", fields: `sortPriority: "1",`, invalid: true},
		{name: "null priority", fields: `sortPriority: null,`, invalid: true},
		{name: "nonfinite", fields: `sortPriority: Infinity,`, invalid: true},
		{name: "website type", fields: `website: 1,`, invalid: true},
		{name: "http", fields: `website: "http://example.com",`, invalid: true},
		{name: "relative", fields: `website: "/docs",`, invalid: true},
		{name: "missing host", fields: `website: "https:///docs",`, invalid: true},
		{name: "credentials", fields: `website: "https://user:pass@example.com",`, invalid: true},
		{name: "empty credentials", fields: `website: "https://@example.com",`, invalid: true},
		{name: "javascript", fields: `website: "javascript:alert(1)",`, invalid: true},
		{name: "invalid host", fields: `website: "https://-example.com",`, invalid: true},
		{name: "invalid port", fields: `website: "https://example.com:99999",`, invalid: true},
		{name: "whitespace", fields: `website: "https://example.com/a b",`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loaded, err := CompilePlugin(routingTestPluginSource("display", 0, `["model"]`, tc.fields, ""), Options{})
			if tc.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.priority, loaded.Meta.SortPriority)
			assert.Equal(t, tc.website, loaded.Meta.Website)
			encoded, err := marshalJSON(loaded.Meta)
			require.NoError(t, err)
			var decoded Meta
			require.NoError(t, unmarshalJSON(encoded, &decoded))
			assert.Equal(t, tc.priority, decoded.SortPriority)
			assert.Equal(t, tc.website, decoded.Website)
		})
	}
}

func TestRegistryRejectsInvalidUsageProfiles(t *testing.T) {
	for _, tc := range []struct {
		name, profiles, errorText string
	}{
		{"null", `null`, "usageProfiles must be an array"},
		{"object", `{}`, "usageProfiles must be an array"},
		{"invalid entry", `[null]`, "must be an object"},
		{"unknown property", `[{models:["image"], schema:{}, extra:true}]`, "unknown field"},
		{"missing models", `[{schema:{}}]`, "at least one model"},
		{"empty models", `[{models:[], schema:{}}]`, "at least one model"},
		{"unknown model", `[{models:["other"], schema:{}}]`, "not declared"},
		{"noncanonical model", `[{models:[" image"], schema:{}}]`, "canonical names"},
		{"wrong declared spelling", `[{models:["IMAGE"], schema:{}}]`, "not declared"},
		{"duplicate models", `[{models:["image","IMAGE"], schema:{}}]`, "unique case-insensitively"},
		{"overlapping profiles", `[{models:["image"], schema:{}}, {models:["image"], schema:{}}]`, "multiple profiles"},
		{"missing schema", `[{models:["image"]}]`, "must be an object"},
		{"invalid field", `[{models:["image"], schema:{n:{type:"number", unit:"invalid"}}}]`, "unit must be"},
		{"noncanonical field", `[{models:["image"], schema:{" n":{type:"number", unit:"count"}}}]`, "canonical names"},
		{"tokens need examples", `[{models:["image"], schema:{tokens:{type:"number", unit:"token"}}}]`, "usageExamples is required"},
		{"examples use own schema", `[{models:["image"], schema:{n:{type:"number", unit:"count"}}, examples:[{label:"wrong", facts:{seconds:1}}]}]`, "usageProfiles[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := routingTestPluginSource("invalid-profile", 0, `["image", "video"]`,
				`usageSchema: {seconds: {type:"number", unit:"second"}}, usageExamples: [{label:"default", facts:{seconds:1}}], usageProfiles: `+tc.profiles+`,`, "")
			_, err := CompilePlugin(source, Options{})
			require.ErrorContains(t, err, tc.errorText)
		})
	}

	plugin, err := CompilePlugin(routingTestPluginSource("token-profile", 0, `["image"]`, `
usageProfiles: [{models:["image"], schema:{tokens:{type:"number", unit:"token"}}, examples:[{label:"one token", facts:{tokens:1}}]}],`, ""), Options{})
	require.NoError(t, err)
	schema, examples := plugin.Meta.UsageForModel("image")
	assert.Equal(t, "token", schema["tokens"].Unit)
	require.Len(t, examples, 1)
	assert.EqualValues(t, 1, examples[0].Facts["tokens"])
	plugin.Meta.UsageProfiles[0].Schema = nil
	require.ErrorContains(t, ValidateV1Meta(plugin.Meta), "schema must be an object")
}

func TestUpstreamsManifestContract(t *testing.T) {
	for _, tc := range []struct {
		name, metadata string
		valid, newAPI  bool
	}{
		{"omitted implies vendor", "", true, false},
		{"vendor only", `upstreams:["vendor"],`, true, false},
		{"vendor and new api", `upstreams:["vendor","new_api"],`, true, true},
		{"new api only still serves its vendor", `upstreams:["new_api"],`, true, true},
		{"unknown kind", `upstreams:["gateway"],`, false, false},
		{"duplicate", `upstreams:["new_api","new_api"],`, false, false},
		{"null", `upstreams:null,`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plugin, err := CompilePlugin(routingTestPluginSource("upstreams", 0, `["model"]`, tc.metadata, ""), Options{})
			if !tc.valid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NoError(t, ValidateV1Meta(plugin.Meta))
			assert.True(t, plugin.Meta.SupportsUpstream(UpstreamKindVendor))
			assert.Equal(t, tc.newAPI, plugin.Meta.SupportsUpstream(UpstreamKindNewAPI))
		})
	}
}

func TestSubmitResponseTypesContract(t *testing.T) {
	for _, tc := range []struct {
		name, metadata, hook string
		valid                bool
	}{
		{"legacy JSON", "", "", true},
		{"SSE declared", `submitResponseTypes:["json","sse"],`, `export function parseSubmitEvent(){return {state:null,done:true};}`, true},
		{"host JSON utility", `requiredCapabilities:["json-clone@1"],`, "", true},
		{"SSE delta", `submitResponseTypes:["sse"],requiredCapabilities:["submit-sse-delta@1"],`, `export function parseSubmitEventDelta(){return {changes:[],state:null,done:true};}`, true},
		{"SSE delta missing hook", `submitResponseTypes:["sse"],requiredCapabilities:["submit-sse-delta@1"],`, `export function parseSubmitEvent(){return {state:null,done:true};}`, false},
		{"SSE delta hook without declaration", `submitResponseTypes:["sse"],`, `export function parseSubmitEventDelta(){return {changes:[],state:null,done:true};}`, true},
		{"SSE snapshot and delta hooks", `submitResponseTypes:["sse"],`, `export function parseSubmitEvent(){return {state:null,done:true};}
export function parseSubmitEventDelta(){return {changes:[],state:null,done:true};}`, true},
		{"delta requires SSE", `requiredCapabilities:["submit-sse-delta@1"],`, "", false},
		{"unsupported capability version", `requiredCapabilities:["json-clone@2"],`, "", false},
		{"duplicate capability", `requiredCapabilities:["json-clone@1","json-clone@1"],`, "", false},
		{"null capabilities", `requiredCapabilities:null,`, "", false},
		{"missing hook", `submitResponseTypes:["sse"],`, "", false},
		{"unknown type", `submitResponseTypes:["xml"],`, "", false},
		{"duplicate", `submitResponseTypes:["json","json"],`, "", false},
		{"empty", `submitResponseTypes:[],`, "", false},
		{"null", `submitResponseTypes:null,`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := routingTestPluginSource("submit-types", 0, `["model"]`, tc.metadata, "") + tc.hook
			plugin, err := CompilePlugin(source, Options{})
			if tc.valid {
				require.NoError(t, err)
				require.NoError(t, ValidateV1Meta(plugin.Meta))
			} else {
				require.Error(t, err)
			}
		})
	}
}

func compileConfigPlugin(schema string) (*LoadedPlugin, error) {
	return CompilePlugin(`export const meta = {apiVersion: 1, key: "redact", name: "Redact", version: "1.0.0", author: {name: "Test"}, configSchema: `+schema+`};
export function ingress() { return {action: "continue"}; }`, Options{})
}

func TestConfigSchemaContract(t *testing.T) {
	// The normalized schema keeps the declared property order and writes
	// every LocalizedText as an object.
	plugin, err := compileConfigPlugin(`{type: "object", required: ["rules"], properties: {
  rules: {type: "array", title: "Rules", items: {type: "object", title: "Rule", properties: {
    pattern: {type: "string", title: {en: "Pattern", zh: "规则"}, format: "regex", minLength: 1},
    mode: {type: "string", title: "Mode", enum: ["keyword", "regex"], enumTitles: ["Keyword", {en: "Regex", "ZH-cn": "正则"}], default: "keyword"},
  }, required: ["pattern"]}},
  message: {type: "string", title: "Message", format: "textarea", examples: ["Blocked"]},
  extra: {type: "object", title: "Extra", format: "json"},
}}`)
	require.NoError(t, err)
	assert.Equal(t, `{"type":"object","properties":{`+
		`"rules":{"type":"array","title":{"en":"Rules"},"items":{"type":"object","title":{"en":"Rule"},"properties":{`+
		`"pattern":{"type":"string","title":{"en":"Pattern","zh":"规则"},"minLength":1,"format":"regex"},`+
		`"mode":{"type":"string","title":{"en":"Mode"},"default":"keyword","enum":["keyword","regex"],"enumTitles":[{"en":"Keyword"},{"en":"Regex","zh-CN":"正则"}]}},`+
		`"required":["pattern"]}},`+
		`"message":{"type":"string","title":{"en":"Message"},"examples":["Blocked"],"format":"textarea"},`+
		`"extra":{"type":"object","title":{"en":"Extra"},"format":"json"}},"required":["rules"]}`, string(plugin.Meta.ConfigSchemaJSON()))
	encoded, err := marshalJSON(plugin.Meta)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"configSchema":{"type":"object","properties":{"rules":`)

	// unit and visibleWhen are display hints: the normalized schema writes
	// every visibleWhen value as a list, and a hidden property is still
	// checked and gets its default.
	plugin, err = compileConfigPlugin(`{type: "object", properties: {
  mode: {type: "string", title: "Mode", enum: ["lossless", "lossy"], default: "lossless"},
  level: {type: "integer", title: "Level", enum: [1, 2, 3]},
  strict: {type: "boolean", title: "Strict"},
  maxSide: {type: "integer", title: "Maximum side", minimum: 16, default: 2048, unit: "pixel", visibleWhen: {mode: "lossy"}},
  minBytes: {type: "number", title: "Minimum size", unit: "byte", visibleWhen: {strict: true, mode: ["lossy", "lossless"], level: [1, 3]}},
  rules: {type: "array", title: "Rules", items: {type: "object", title: "Rule", properties: {
    kind: {type: "string", title: "Kind", enum: ["keyword", "regex"]},
    flags: {type: "string", title: "Flags", visibleWhen: {kind: "regex"}},
  }}},
}}`)
	require.NoError(t, err)
	assert.Equal(t, `{"type":"object","properties":{`+
		`"mode":{"type":"string","title":{"en":"Mode"},"default":"lossless","enum":["lossless","lossy"]},`+
		`"level":{"type":"integer","title":{"en":"Level"},"enum":[1,2,3]},`+
		`"strict":{"type":"boolean","title":{"en":"Strict"}},`+
		`"maxSide":{"type":"integer","title":{"en":"Maximum side"},"default":2048,"minimum":16,"unit":"pixel","visibleWhen":{"mode":["lossy"]}},`+
		`"minBytes":{"type":"number","title":{"en":"Minimum size"},"unit":"byte","visibleWhen":{"level":[1,3],"mode":["lossy","lossless"],"strict":[true]}},`+
		`"rules":{"type":"array","title":{"en":"Rules"},"items":{"type":"object","title":{"en":"Rule"},"properties":{`+
		`"kind":{"type":"string","title":{"en":"Kind"},"enum":["keyword","regex"]},`+
		`"flags":{"type":"string","title":{"en":"Flags"},"visibleWhen":{"kind":["regex"]}}}}}}}`, string(plugin.Meta.ConfigSchemaJSON()))
	validated, err := plugin.ValidateConfig(json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.Equal(t, `{"maxSide":2048,"mode":"lossless"}`, string(validated))
	_, err = plugin.ValidateConfig(json.RawMessage(`{"mode":"lossless","maxSide":8}`))
	require.ErrorContains(t, err, "config.maxSide must be at least 16")

	for name, tc := range map[string]struct{ schema, message string }{
		"unknown member":                     {`{type: "object", properties: {a: {type: "string", title: "A", placeholder: "x"}}}`, `properties.a has unknown member "placeholder"`},
		"unknown schema member":              {`{type: "object", properties: {}, title: "Config"}`, `configSchema has unknown member "title"`},
		"member of another type":             {`{type: "object", properties: {a: {type: "number", title: "A", pattern: "x"}}}`, "pattern does not apply to a field of type number"},
		"missing title":                      {`{type: "object", properties: {a: {type: "string"}}}`, "properties.a.title is required"},
		"title without en":                   {`{type: "object", properties: {a: {type: "string", title: {zh: "甲"}}}}`, `must include a non-empty "en" value`},
		"too deep":                           {`{type: "object", properties: {a: {type: "array", title: "A", items: {type: "object", title: "B", properties: {c: {type: "array", title: "C", items: {type: "array", title: "D", items: {type: "string", title: "E"}}}}}}}}`, "nests deeper than 4 levels"},
		"enumTitles length":                  {`{type: "object", properties: {a: {type: "string", title: "A", enum: ["x", "y"], enumTitles: ["X"]}}}`, "enumTitles must be an array as long as enum"},
		"enumTitles without enum":            {`{type: "object", properties: {a: {type: "string", title: "A", enumTitles: ["X"]}}}`, "enumTitles must be an array as long as enum"},
		"enum of another type":               {`{type: "object", properties: {a: {type: "integer", title: "A", enum: [1, 1.5]}}}`, "enum values must be of type integer"},
		"bad pattern":                        {`{type: "object", properties: {a: {type: "string", title: "A", pattern: "(?<=a)b"}}}`, "pattern is not a valid RE2 regular expression"},
		"bad format":                         {`{type: "object", properties: {a: {type: "string", title: "A", format: "json"}}}`, "format must be one of textarea, regex, url, password, keywords for a field of type string"},
		"url default":                        {`{type: "object", properties: {a: {type: "string", title: "A", format: "url", default: "api.example.com/v1"}}}`, "properties.a.default must be an absolute http or https URL without credentials or fragment"},
		"invalid default":                    {`{type: "object", properties: {a: {type: "integer", title: "A", minimum: 1, default: 0}}}`, "properties.a.default must be at least 1"},
		"required not declared":              {`{type: "object", properties: {a: {type: "string", title: "A"}}, required: ["b"]}`, "required must be an array of declared property names"},
		"schema not an object":               {`{type: "array", properties: {}}`, `configSchema must be {type: "object", properties: {...}}`},
		"unit on a string":                   {`{type: "object", properties: {a: {type: "string", title: "A", unit: "byte"}}}`, "properties.a.unit does not apply to a field of type string"},
		"unknown unit":                       {`{type: "object", properties: {a: {type: "integer", title: "A", unit: "meter"}}}`, "properties.a.unit must be one of byte, pixel, character, second"},
		"visibleWhen on the schema":          {`{type: "object", properties: {a: {type: "string", title: "A"}}, visibleWhen: {a: "x"}}`, `configSchema has unknown member "visibleWhen"`},
		"visibleWhen on items":               {`{type: "object", properties: {mode: {type: "string", title: "Mode"}, a: {type: "array", title: "A", items: {type: "string", title: "B", visibleWhen: {mode: "x"}}}}}`, "properties.a.items.visibleWhen applies only to a property"},
		"visibleWhen unknown sibling":        {`{type: "object", properties: {mode: {type: "string", title: "Mode"}, a: {type: "array", title: "A", items: {type: "object", title: "B", properties: {c: {type: "string", title: "C", visibleWhen: {mode: "x"}}}}}}}`, "properties.a.items.properties.c.visibleWhen.mode must name another property of the same object"},
		"visibleWhen on itself":              {`{type: "object", properties: {a: {type: "string", title: "A", visibleWhen: {a: "x"}}}}`, "properties.a.visibleWhen.a must name another property of the same object"},
		"visibleWhen sibling of type array":  {`{type: "object", properties: {tags: {type: "array", title: "Tags"}, a: {type: "string", title: "A", visibleWhen: {tags: "x"}}}}`, "properties.a.visibleWhen.tags must name a property of type string, number, integer or boolean"},
		"visibleWhen sibling of type object": {`{type: "object", properties: {extra: {type: "object", title: "Extra"}, a: {type: "string", title: "A", visibleWhen: {extra: {}}}}}`, "properties.a.visibleWhen.extra must name a property of type string, number, integer or boolean"},
		"visibleWhen value outside enum":     {`{type: "object", properties: {mode: {type: "string", title: "Mode", enum: ["a", "b"]}, x: {type: "string", title: "X", visibleWhen: {mode: ["a", "c"]}}}}`, "properties.x.visibleWhen.mode[1] must be one of the listed values"},
		"visibleWhen value type":             {`{type: "object", properties: {on: {type: "boolean", title: "On"}, x: {type: "string", title: "X", visibleWhen: {on: "yes"}}}}`, "properties.x.visibleWhen.on must be a boolean"},
		"visibleWhen empty":                  {`{type: "object", properties: {mode: {type: "string", title: "Mode"}, x: {type: "string", title: "X", visibleWhen: {}}}}`, "properties.x.visibleWhen must be a non-empty object"},
		"visibleWhen empty list":             {`{type: "object", properties: {mode: {type: "string", title: "Mode"}, x: {type: "string", title: "X", visibleWhen: {mode: []}}}}`, "properties.x.visibleWhen.mode must be a value or a non-empty array of values"},
		"visibleWhen repeated value":         {`{type: "object", properties: {level: {type: "integer", title: "Level"}, x: {type: "string", title: "X", visibleWhen: {level: [1, 2, 1]}}}}`, "properties.x.visibleWhen.level values must be unique"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := compileConfigPlugin(tc.schema)
			require.ErrorContains(t, err, tc.message)
		})
	}

	_, err = CompilePlugin(`export const meta = {apiVersion: 1, key: "relay", name: "Relay", version: "1.0.0", author: {name: "Test"},
  relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/v1/chat/completions"}], configSchema: {type: "object", properties: {}}};`, Options{})
	require.ErrorContains(t, err, "configSchema belongs to the request processing part")
}

// meta.optional is a boolean of a plugin with a request processing part.
func TestOptionalManifestField(t *testing.T) {
	const head = `export const meta = {apiVersion: 1, key: "opt", name: "Opt", version: "1.0.0", author: {name: "Test"}%s};`
	const relay = `, relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/v1/chat/completions"}]`
	for name, tc := range map[string]struct {
		manifest, exports, message string
		optional                   bool
	}{
		"declared":                   {manifest: `, optional: true`, exports: `export function ingress() {}`, optional: true},
		"not declared":               {exports: `export function outbound() {}`},
		"report alone":               {manifest: `, optional: true`, exports: `export function report() {}`, optional: true},
		"not a boolean":              {manifest: `, optional: "yes"`, exports: `export function ingress() {}`, message: "plugin meta optional must be a boolean"},
		"no request processing part": {manifest: relay + `, optional: false`, message: "plugin opt meta optional belongs to the request processing part"},
	} {
		t.Run(name, func(t *testing.T) {
			plugin, err := CompilePlugin(fmt.Sprintf(head, tc.manifest)+tc.exports, Options{})
			if tc.message != "" {
				require.ErrorContains(t, err, tc.message)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.optional, plugin.Meta.Optional)
		})
	}
}

func TestScopeManifestField(t *testing.T) {
	const head = `export const meta = {apiVersion: 1, key: "scoped", name: "Scoped", version: "1.0.0", author: {name: "Test"}%s};`
	const relay = `, relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/v1/chat/completions"}]`
	const ingress = `export function ingress() {}`
	for name, tc := range map[string]struct {
		manifest, exports, message string
		scope                      *TransformScope
	}{
		"models and channel types":   {manifest: `, scope: {models: ["gpt-4o", "claude"], channelTypes: [1, 14]}`, exports: ingress, scope: &TransformScope{Models: []string{"gpt-4o", "claude"}, ChannelTypes: []int{1, 14}}},
		"models alone":               {manifest: `, scope: {models: ["gpt-4o"]}`, exports: ingress, scope: &TransformScope{Models: []string{"gpt-4o"}}},
		"mixed model rules":          {manifest: `, scope: {models: ["claude", "re:^gpt-", "re:(?i)^vendor/[a-z]{2,4}$"]}`, exports: ingress, scope: &TransformScope{Models: []string{"claude", "re:^gpt-", "re:(?i)^vendor/[a-z]{2,4}$"}}},
		"empty expression":           {manifest: `, scope: {models: ["re:"]}`, exports: ingress, message: "scope.models has an invalid model regex"},
		"invalid expression":         {manifest: `, scope: {models: ["claude", "re:["], channelTypes: [1]}`, exports: ingress, message: "scope.models has an invalid model regex"},
		"channel types alone":        {manifest: `, scope: {channelTypes: [3]}`, exports: ingress, scope: &TransformScope{ChannelTypes: []int{3}}},
		"not declared":               {exports: ingress},
		"every request":              {manifest: `, scope: {}`, exports: ingress, message: "plugin meta scope must list at least one model or channel type"},
		"empty lists":                {manifest: `, scope: {models: [], channelTypes: []}`, exports: ingress, message: "must list at least one model or channel type"},
		"unknown field":              {manifest: `, scope: {groups: ["vip"]}`, exports: ingress, message: `plugin meta scope has unknown field "groups"`},
		"not an object":              {manifest: `, scope: ["gpt-4o"]`, exports: ingress, message: "plugin meta scope must be an object"},
		"blank model":                {manifest: `, scope: {models: [" gpt"]}`, exports: ingress, message: "scope.models must hold names of 1 to 128 characters"},
		"repeated model":             {manifest: `, scope: {models: ["gpt", "gpt"]}`, exports: ingress, message: `scope.models lists "gpt" twice`},
		"zero channel type":          {manifest: `, scope: {channelTypes: [0]}`, exports: ingress, message: "scope.channelTypes must hold positive channel types"},
		"text channel type":          {manifest: `, scope: {channelTypes: ["1"]}`, exports: ingress, message: "scope.channelTypes must be an array of integers"},
		"no request processing part": {manifest: relay + `, scope: {models: ["gpt"]}`, message: "plugin scoped meta scope belongs to the request processing part"},
	} {
		t.Run(name, func(t *testing.T) {
			plugin, err := CompilePlugin(fmt.Sprintf(head, tc.manifest)+tc.exports, Options{})
			if tc.message != "" {
				require.ErrorContains(t, err, tc.message)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.scope, plugin.Meta.Scope)
		})
	}
}

func TestValidateConfig(t *testing.T) {
	plugin, err := compileConfigPlugin(`{type: "object", properties: {
  rules: {type: "array", title: "Rules", maxItems: 2, items: {type: "object", title: "Rule", properties: {
    pattern: {type: "string", title: "Pattern", pattern: "^[a-z]+$"},
    caseSensitive: {type: "boolean", title: "Case sensitive", default: false},
  }, required: ["pattern"]}},
  quality: {type: "integer", title: "Quality", minimum: 1, maximum: 100, default: 85},
  format: {type: "string", title: "Format", enum: ["auto", "jpeg"], default: "auto"},
  tags: {type: "array", title: "Tags", uniqueItems: true, items: {type: "string", title: "Tag"}},
  override: {type: "object", title: "Override", format: "json"},
  endpoint: {type: "string", title: "Endpoint", format: "url"},
  apiKey: {type: "string", title: "API key", format: "password"},
}, required: ["rules"]}`)
	require.NoError(t, err)
	for name, tc := range map[string]struct{ config, want, message string }{
		"url and password":    {config: `{"rules":[],"endpoint":"http://127.0.0.1:8080/v1/moderations?x=1","apiKey":"sk-1"}`, want: `{"apiKey":"sk-1","endpoint":"http://127.0.0.1:8080/v1/moderations?x=1","format":"auto","quality":85,"rules":[]}`},
		"empty url":           {config: `{"rules":[],"endpoint":""}`, want: `{"endpoint":"","format":"auto","quality":85,"rules":[]}`},
		"url without scheme":  {config: `{"rules":[],"endpoint":"api.example.com/v1"}`, message: "config.endpoint must be an absolute http or https URL without credentials or fragment"},
		"url of another kind": {config: `{"rules":[],"endpoint":"ftp://api.example.com/v1"}`, message: "config.endpoint must be an absolute http or https URL"},
		"url credentials":     {config: `{"rules":[],"endpoint":"https://user:pass@api.example.com/v1"}`, message: "config.endpoint must be an absolute http or https URL"},
		"url fragment":        {config: `{"rules":[],"endpoint":"https://api.example.com/v1#top"}`, message: "config.endpoint must be an absolute http or https URL"},
		"defaults applied":    {config: `{"rules":[{"pattern":"abc"}]}`, want: `{"format":"auto","quality":85,"rules":[{"caseSensitive":false,"pattern":"abc"}]}`},
		"values kept":         {config: `{"rules":[],"quality":100,"format":"jpeg","tags":["a","b"],"override":{"operations":[1]}}`, want: `{"format":"jpeg","override":{"operations":[1]},"quality":100,"rules":[],"tags":["a","b"]}`},
		"required missing":    {config: `{}`, message: "config.rules is required"},
		"string type":         {config: `{"rules":[{"pattern":1}]}`, message: "config.rules[0].pattern must be a string"},
		"integer type":        {config: `{"rules":[],"quality":1.5}`, message: "config.quality must be an integer"},
		"maximum":             {config: `{"rules":[],"quality":101}`, message: "config.quality must not exceed 100"},
		"enum":                {config: `{"rules":[],"format":"png"}`, message: "config.format must be one of the listed values"},
		"pattern":             {config: `{"rules":[{"pattern":"ABC"}]}`, message: "config.rules[0].pattern does not match the required pattern"},
		"maxItems":            {config: `{"rules":[{"pattern":"a"},{"pattern":"b"},{"pattern":"c"}]}`, message: "config.rules must not have more than 2 items"},
		"uniqueItems":         {config: `{"rules":[],"tags":["a","a"]}`, message: "config.tags[1] repeats an earlier item"},
		"unknown property":    {config: `{"rules":[],"limit":1}`, message: `config has unknown property "limit"`},
		"nested unknown":      {config: `{"rules":[{"pattern":"a","flags":"i"}]}`, message: `config.rules[0] has unknown property "flags"`},
		"object type":         {config: `{"rules":[],"override":[]}`, message: "config.override must be an object"},
		"config not object":   {config: `[]`, message: "config must be a JSON object"},
		"config not JSON":     {config: `{`, message: "config must be a JSON object"},
		"null property value": {config: `{"rules":null}`, message: "config.rules must be an array"},
	} {
		t.Run(name, func(t *testing.T) {
			validated, err := plugin.ValidateConfig(json.RawMessage(tc.config))
			if tc.message != "" {
				require.ErrorContains(t, err, tc.message)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(validated))
		})
	}

	// The host and port of each url value, nested ones included, are hosts
	// utils.fetch may address; other strings are not.
	withURLs, err := compileConfigPlugin(`{type: "object", properties: {
  endpoint: {type: "string", title: "Endpoint", format: "url"},
  plain: {type: "string", title: "Plain"},
  sinks: {type: "array", title: "Sinks", items: {type: "object", title: "Sink", properties: {url: {type: "string", title: "URL", format: "url"}}}},
}}`)
	require.NoError(t, err)
	assert.Equal(t, []string{"api.example.com", "127.0.0.1:3100"}, withURLs.ConfigURLHosts(json.RawMessage(
		`{"endpoint":"https://api.example.com/v1","plain":"https://other.example/","sinks":[{"url":"http://127.0.0.1:3100/ingest"},{"url":""}]}`)))

	withoutSchema, err := CompilePlugin(`export const meta = {apiVersion: 1, key: "plain", name: "Plain", version: "1.0.0", author: {name: "Test"}};
export function egress() { return {action: "continue"}; }`, Options{})
	require.NoError(t, err)
	assert.Nil(t, withoutSchema.Meta.ConfigSchemaJSON())
	for _, config := range []string{`{}`, ` `, ``} {
		validated, err := withoutSchema.ValidateConfig(json.RawMessage(config))
		require.NoError(t, err, config)
		assert.Equal(t, `{}`, string(validated))
	}
	_, err = withoutSchema.ValidateConfig(json.RawMessage(`{"a":1}`))
	require.ErrorContains(t, err, "plugin plain takes no config; config must be {}")
}

// An exported validateConfig runs after the schema check, on the config with
// its defaults, and its throw is the error the administrator sees.
func TestValidateConfigExport(t *testing.T) {
	const head = `export const meta = {apiVersion: 1, key: "checked", name: "Checked", version: "1.0.0", author: {name: "Test"}, %s};
export function ingress() { return {action: "continue"}; }
`
	const schema = `configSchema: {type: "object", properties: {pattern: {type: "string", title: "Pattern", default: "a+"}, limit: {type: "integer", title: "Limit", maximum: 10}}}`
	plugin, err := CompilePlugin(fmt.Sprintf(head, schema)+`export function validateConfig(config) {
  if (config.pattern === undefined) throw new Error("defaults were not applied");
  if (config.pattern === "(") throw new Error("Rule has an invalid regular expression");
  if (config.limit === 6) while (true) {}
  if (config.limit === 7) throw new Error("x".repeat(300));
  if (config.limit === 8) utils.fetch({url: "https://example.com"});
  if (config.limit === 9) utils.paramOverride({}, {});
}`, Options{Timeout: 200 * time.Millisecond})
	require.NoError(t, err)
	for name, tc := range map[string]struct{ config, want, message string }{
		"passes with defaults": {config: `{}`, want: `{"pattern":"a+"}`},
		"passes":               {config: `{"pattern":"b+","limit":1}`, want: `{"limit":1,"pattern":"b+"}`},
		"schema check first":   {config: `{"limit":11}`, message: "config.limit must not exceed 10"},
		"throw is the error":   {config: `{"pattern":"("}`, message: "Rule has an invalid regular expression"},
		"utils.fetch throws":   {config: `{"limit":8}`, message: "utils.fetch is not available in validateConfig"},
		"paramOverride throws": {config: `{"limit":9}`, message: "utils.paramOverride is not available in validateConfig"},
		"timeout":              {config: `{"limit":6}`, message: "plugin checked validateConfig timed out"},
	} {
		t.Run(name, func(t *testing.T) {
			validated, err := plugin.ValidateConfig(json.RawMessage(tc.config))
			if tc.message != "" {
				require.ErrorContains(t, err, tc.message)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(validated))
		})
	}
	_, err = plugin.ValidateConfig(json.RawMessage(`{"limit":7}`))
	require.Error(t, err)
	assert.Equal(t, 256, utf8.RuneCountInString(err.Error()), "a long thrown message is cut to 256 characters")

	withoutSchema, err := CompilePlugin(fmt.Sprintf(head, `description: "No config"`)+`export function validateConfig(config) {
  if (Object.keys(config).length !== 0) throw new Error("expected {}");
  throw new Error("refused");
}`, Options{})
	require.NoError(t, err)
	_, err = withoutSchema.ValidateConfig(nil)
	require.EqualError(t, err, "refused")

	for name, tc := range map[string]struct{ source, message string }{
		"not a function": {fmt.Sprintf(head, schema) + `export const validateConfig = 1;`, `plugin checked export "validateConfig" is not a function`},
		"no request processing part": {`export const meta = {apiVersion: 1, key: "checked", name: "Checked", version: "1.0.0", author: {name: "Test"},
  relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/v1/chat/completions"}]};
export function validateConfig() {}`, "export validateConfig belongs to the request processing part"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := CompilePlugin(tc.source, Options{})
			require.ErrorContains(t, err, tc.message)
		})
	}
}

func TestMetaFieldsMatchSchemaProperties(t *testing.T) {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	require.NoError(t, unmarshalJSON(SchemaV1, &schema))
	assert.ElementsMatch(t, slices.Collect(maps.Keys(schema.Properties)), metaFields)
}

func TestHookWhen(t *testing.T) {
	const validSrc = `export const meta = {
  apiVersion: 1, key: "gated", name: "Gated", version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {
    replies: {type: "boolean", title: "Replies", default: false},
    mode: {type: "string", title: "Mode", enum: ["off", "fast", "strict"], default: "off"},
    level: {type: "integer", title: "Level", minimum: 1, maximum: 5},
    ratio: {type: "number", title: "Ratio", default: 1.5}
  }},
  hookWhen: {
    reply: {replies: true, mode: ["fast", "strict"], level: 1, ratio: 1.5},
    report: {replies: true}
  }
};
export function ingress() { return {action: "continue"}; }
export function reply() { return {action: "pass"}; }
export function report() {}`

	plugin, err := CompilePlugin(validSrc, Options{})
	require.NoError(t, err)
	require.Contains(t, plugin.Meta.HookWhen, "reply")
	assert.JSONEq(t, `{"level":[1],"mode":["fast","strict"],"ratio":[1.5],"replies":[true]}`, mustJSON(t, plugin.Meta.HookWhen["reply"]))
	assert.JSONEq(t, `{"replies":[true]}`, mustJSON(t, plugin.Meta.HookWhen["report"]))

	// Clone must not share maps, outer slices, or json.RawMessage backing bytes.
	cloned := plugin.Meta.Clone()
	cloned.HookWhen["reply"]["replies"][0][0] = 'X'
	assert.Equal(t, `true`, string(plugin.Meta.HookWhen["reply"]["replies"][0]))
	cloned.HookWhen["reply"]["replies"][0] = json.RawMessage(`false`)
	cloned.hookWhen["reply"][0].values[0] = float64(99)
	assert.Equal(t, `true`, string(plugin.Meta.HookWhen["reply"]["replies"][0]))
	assert.NotEqual(t, float64(99), plugin.Meta.hookWhen["reply"][0].values[0])

	// Active/inactive evaluation matrix.
	assert.False(t, plugin.HookActive("egress", json.RawMessage(`{"replies":true}`)))
	assert.True(t, plugin.HookActive("ingress", json.RawMessage(`{}`)))
	assert.False(t, plugin.HookActive("report", nil))
	assert.False(t, plugin.HookActive("report", json.RawMessage(`   `)))
	assert.False(t, plugin.HookActive("report", json.RawMessage(`{"replies":false}`)))
	assert.True(t, plugin.HookActive("report", json.RawMessage(`{"replies":true}`)))

	// Multi-field AND + multi-value OR + default fallback + missing required-like scalar.
	assert.False(t, plugin.HookActive("reply", json.RawMessage(`{"replies":true,"mode":"fast"}`)), "missing level without default")
	assert.False(t, plugin.HookActive("reply", json.RawMessage(`{"replies":true,"mode":"off","level":1}`)))
	assert.True(t, plugin.HookActive("reply", json.RawMessage(`{"replies":true,"mode":"fast","level":1}`)))
	assert.True(t, plugin.HookActive("reply", json.RawMessage(`{"replies":true,"mode":"strict","level":1.0,"ratio":1.5}`)))
	assert.False(t, plugin.HookActive("reply", json.RawMessage(`{"replies":true,"mode":"strict","level":2}`)))
	assert.False(t, plugin.HookActive("reply", json.RawMessage(`{"replies":true,"mode":"strict","level":1,"ratio":2.0}`)))

	// Fail-safe on malformed, null, or mismatched scalar types.
	assert.True(t, plugin.HookActive("report", json.RawMessage(`{bad json`)))
	assert.True(t, plugin.HookActive("report", json.RawMessage(`[]`)))
	assert.True(t, plugin.HookActive("report", json.RawMessage(`{"replies":null}`)))
	assert.True(t, plugin.HookActive("report", json.RawMessage(`{"replies":"yes"}`)))
	assert.True(t, plugin.HookActive("reply", json.RawMessage(`{"replies":true,"mode":"fast","level":1.5}`)))

	// Duplicate keys follow moego/json last-value-wins semantics; keys are case-sensitive.
	assert.False(t, plugin.HookActive("report", json.RawMessage(`{"replies":true,"replies":false}`)))
	assert.True(t, plugin.HookActive("report", json.RawMessage(`{"replies":false,"replies":true}`)))
	assert.False(t, plugin.HookActive("report", json.RawMessage(`{"Replies":true}`)))

	// Order independence for multiple conditions and fail-safe on invalid scalars regardless of order.
	assert.True(t, plugin.HookActive("reply", json.RawMessage(`{"level":1,"ratio":1.5,"mode":"fast","replies":true}`)))
	assert.True(t, plugin.HookActive("reply", json.RawMessage(`{"replies":true,"mode":"fast","ratio":1.5,"level":1}`)))
	assert.False(t, plugin.HookActive("reply", json.RawMessage(`{"mode":"off","level":1,"replies":true}`)))
	assert.True(t, plugin.HookActive("reply", json.RawMessage(`{"replies":false,"mode":null,"level":1}`)))
	assert.True(t, plugin.HookActive("reply", json.RawMessage(`{"replies":false,"mode":"bad-type-later","ratio":"oops"}`)))
	assert.True(t, plugin.HookActive("reply", json.RawMessage(`{"mode":"off","replies":true,"level":1.5}`)))
	assert.False(t, plugin.HookActive("reply", json.RawMessage(`{"mode":"fast","replies":false}`)))
	assert.True(t, plugin.HookActive("reply", json.RawMessage(`{"replies":false,"mode":"fast","level":"bad"}`)))

	twoBools, err := CompilePlugin(`export const meta = {
  apiVersion: 1, key: "two-bools", name: "TwoBools", version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {
    a: {type: "boolean", title: "A", default: false},
    z: {type: "boolean", title: "Z", default: false}
  }},
  hookWhen: {reply: {a: true, z: true}}
};
export function reply() { return {action: "pass"}; }`, Options{})
	require.NoError(t, err)
	assert.True(t, twoBools.HookActive("reply", json.RawMessage(`{"a":false,"z":null}`)))
	assert.True(t, twoBools.HookActive("reply", json.RawMessage(`{"a":false,"z":"invalid"}`)))
	assert.True(t, twoBools.HookActive("reply", json.RawMessage(`{"a":null,"z":false}`)))
	assert.False(t, twoBools.HookActive("reply", json.RawMessage(`{"a":false,"z":true}`)))

	// Numeric and integer boundaries: -0 equals 0; integers beyond +/-2^53 or non-integers fail safe.
	numBounds, err := CompilePlugin(`export const meta = {
  apiVersion: 1, key: "num-bounds", name: "NumBounds", version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {
    zero: {type: "integer", title: "Zero", default: 0},
    num: {type: "number", title: "Num", default: 0},
    big: {type: "integer", title: "Big", default: 0}
  }},
  hookWhen: {reply: {zero: 0, num: 0, big: 9007199254740992}}
};
export function reply() { return {action: "pass"}; }`, Options{})
	require.NoError(t, err)
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":-0,"num":-0.0,"big":9007199254740992}`)))
	assert.False(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":9007199254740990}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":9007199254740993}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":-9007199254740993}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":9.007199254740993e15}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":9007199254740993.0}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":9007199254740992.0}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":9.007199254740992e15}`)))
	assert.False(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":-9007199254740992}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":9007199254740994}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":-9007199254740994}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0,"num":0,"big":1e20}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0e99999,"num":-0.0,"big":9007199254740992}`)))
	assert.False(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":1.5e1,"num":0,"big":9007199254740992}`)))
	assert.False(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":100e-2,"num":0,"big":9007199254740992}`)))
	assert.False(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0.005e3,"num":0,"big":9007199254740992}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0.005e2,"num":0,"big":9007199254740992}`)))
	assert.True(t, numBounds.HookActive("reply", json.RawMessage(`{"zero":0.5,"num":0,"big":9007199254740992}`)))
	intField := &configField{Type: "integer"}
	require.ErrorContains(t, intField.checkValue("9007199254740993", "level"), "must be an integer")
	require.ErrorContains(t, intField.checkValue("-9007199254740993", "level"), "must be an integer")
	require.NoError(t, intField.checkValue("9007199254740992", "level"))

	// Defaulted keywords fields (including leading-colon names) agree between ctx.config summary and utils.keywords without overwriting sibling keys.
	kwDefault, err := CompilePlugin(`export const meta = {
  apiVersion: 1, key: "kw-default", name: "KwDefault", version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {
    ":words": {type: "string", title: "Words", format: "keywords", default: "apple\nbanana"},
    words: {type: "string", title: "Mode", default: "keep"}
  }}
};
export function reply(ctx, res) {
  if (ctx.config[":words"] && ctx.config[":words"].count === 2 && ctx.config[":words"].longest === 6 && ctx.config.words === "keep" && utils.keywords(":words", res.outputs[0].text).includes("apple")) {
    return {action: "stop", code: "kw", message: "kw"};
  }
  return {action: "pass"};
}`, Options{})
	require.NoError(t, err)
	kwRes, err := kwDefault.CallReply(context.Background(), TransformContext{
		Format: "openai", Path: "/v1/chat/completions", Model: "gpt",
		Instance: TransformInstance{ID: "kw1", Name: "KW1"}, Config: json.RawMessage(`{}`),
	}, false, []ReplyOutput{{Index: 0, Text: "eat apple", Final: true}})
	require.NoError(t, err)
	assert.Equal(t, "stop", kwRes.Action)

	// Special property names (leading colon, numeric, dotted, wildcard, quote, backslash) receive defaults under their exact keys.
	specialKeys, err := CompilePlugin(`export const meta = {
  apiVersion: 1, key: "special-keys", name: "SpecialKeys", version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {
    ":mode": {type: "string", title: "ColonMode", default: "compact"},
    "0": {type: "string", title: "Zero", default: "zero"},
    "a.b": {type: "string", title: "Dot", default: "dot"},
    "a*b": {type: "string", title: "Star", default: "star"},
    "a\"b": {type: "string", title: "Quote", default: "quote"},
    "a\\b": {type: "string", title: "Backslash", default: "slash"}
  }},
  hookWhen: {reply: {":mode": "compact", "0": "zero", "a.b": "dot", "a*b": "star", "a\"b": "quote", "a\\b": "slash"}}
};
export function reply(ctx) {
  if (ctx.config[":mode"] === "compact" && ctx.config["0"] === "zero" && ctx.config["a.b"] === "dot" && ctx.config["a*b"] === "star" && ctx.config["a\"b"] === "quote" && ctx.config["a\\b"] === "slash" && ctx.config.mode === undefined) {
    return {action: "stop", code: "ok", message: "ok"};
  }
  return {action: "pass"};
}`, Options{})
	require.NoError(t, err)
	assert.True(t, specialKeys.HookActive("reply", json.RawMessage(`{}`)))
	skRes, err := specialKeys.CallReply(context.Background(), TransformContext{
		Format: "openai", Path: "/v1/chat/completions", Model: "gpt",
		Instance: TransformInstance{ID: "sk1", Name: "SK1"}, Config: json.RawMessage(`{}`),
	}, false, []ReplyOutput{{Index: 0, Text: "ok", Final: true}})
	require.NoError(t, err)
	assert.Equal(t, "stop", skRes.Action)

	// Defaulted URL fields apply consistently across HookActive and ConfigURLHosts.
	urlDefault, err := CompilePlugin(`export const meta = {
  apiVersion: 1, key: "url-default", name: "UrlDefault", version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {
    endpoint: {type: "string", title: "Endpoint", format: "url", default: "https://example.com/check"}
  }},
  hookWhen: {ingress: {endpoint: "https://example.com/check"}}
};
export function ingress() { return {action: "continue"}; }`, Options{})
	require.NoError(t, err)
	assert.True(t, urlDefault.HookActive("ingress", json.RawMessage(`{}`)))
	assert.Equal(t, []string{"example.com"}, urlDefault.ConfigURLHosts(json.RawMessage(`{}`)))
	assert.Equal(t, []string{"example.com"}, urlDefault.ConfigURLHosts(nil))
	assert.False(t, urlDefault.HookActive("ingress", json.RawMessage(`{"endpoint":"https://other.example/x"}`)))
	assert.Equal(t, []string{"other.example"}, urlDefault.ConfigURLHosts(json.RawMessage(`{"endpoint":"https://other.example/x"}`)))

	// Nested object and array-item defaults apply recursively in ConfigURLHosts and runtime hooks.
	nestedDefaults, err := CompilePlugin(`export const meta = {
  apiVersion: 1, key: "nested-defaults", name: "NestedDefaults", version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {
    service: {type: "object", title: "Service", default: {}, properties: {
      endpoint: {type: "string", title: "Endpoint", format: "url", default: "https://nested.example/check"}
    }},
    rules: {type: "array", title: "Rules", items: {type: "object", title: "Rule", properties: {
      mode: {type: "string", title: "Mode", default: "strict"}
    }}}
  }}
};
export function reply(ctx) {
  const hasEndpoint = ctx.config.service && ctx.config.service.endpoint === "https://nested.example/check";
  const hasRule = !ctx.config.rules || (ctx.config.rules.length === 1 && ctx.config.rules[0].mode === "strict");
  if (hasEndpoint && hasRule) return {action: "stop", code: "ok", message: "ok"};
  return {action: "pass"};
}`, Options{})
	require.NoError(t, err)
	assert.Equal(t, []string{"nested.example"}, nestedDefaults.ConfigURLHosts(json.RawMessage(`{}`)))
	assert.Equal(t, []string{"nested.example"}, nestedDefaults.ConfigURLHosts(json.RawMessage(`{"service":{}}`)))
	nestedEmptyRes, err := nestedDefaults.CallReply(context.Background(), TransformContext{
		Format: "openai", Path: "/v1/chat/completions", Model: "gpt",
		Instance: TransformInstance{ID: "nd1", Name: "ND1"}, Config: json.RawMessage(`{}`),
	}, false, []ReplyOutput{{Index: 0, Text: "ok", Final: true}})
	require.NoError(t, err)
	assert.Equal(t, "stop", nestedEmptyRes.Action)
	nestedPartialRes, err := nestedDefaults.CallReply(context.Background(), TransformContext{
		Format: "openai", Path: "/v1/chat/completions", Model: "gpt",
		Instance: TransformInstance{ID: "nd2", Name: "ND2"}, Config: json.RawMessage(`{"service":{},"rules":[{}]}`),
	}, false, []ReplyOutput{{Index: 0, Text: "ok", Final: true}})
	require.NoError(t, err)
	assert.Equal(t, "stop", nestedPartialRes.Action)

	// Schema evolution: absent defaulted property matches in both HookActive and JS ctx.config.
	evolved, err := CompilePlugin(`export const meta = {
  apiVersion: 1, key: "evolved", name: "Evolved", version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {
    style: {type: "string", title: "Style", default: "compact"}
  }},
  hookWhen: {reply: {style: "compact"}}
};
export function reply(ctx) {
  if (ctx.config.style === "compact") return {action: "stop", code: "compact", message: "compact"};
  return {action: "pass"};
}`, Options{})
	require.NoError(t, err)
	legacyCfg := json.RawMessage(`{}`)
	assert.True(t, evolved.HookActive("reply", legacyCfg))
	res, err := evolved.CallReply(context.Background(), TransformContext{
		Format: "openai", Path: "/v1/chat/completions", Model: "gpt",
		Instance: TransformInstance{ID: "i1", Name: "I1"}, Config: legacyCfg,
	}, false, []ReplyOutput{{Index: 0, Text: "ok", Final: true}})
	require.NoError(t, err)
	assert.Equal(t, "stop", res.Action)
	assert.Equal(t, `{}`, string(legacyCfg))
	wrongCaseCfg := json.RawMessage(`{"Style":"full"}`)
	assert.True(t, evolved.HookActive("reply", wrongCaseCfg))
	res, err = evolved.CallReply(context.Background(), TransformContext{
		Format: "openai", Path: "/v1/chat/completions", Model: "gpt",
		Instance: TransformInstance{ID: "i1", Name: "I1"}, Config: wrongCaseCfg,
	}, false, []ReplyOutput{{Index: 0, Text: "ok", Final: true}})
	require.NoError(t, err)
	assert.Equal(t, "stop", res.Action)
	assert.False(t, evolved.HookActive("reply", json.RawMessage(`{"style":"full"}`)))

	// Published SchemaV1 restricts hookWhen hook names and requires configSchema.
	var schema struct {
		Properties struct {
			HookWhen struct {
				PropertyNames struct {
					Enum []string `json:"enum"`
				} `json:"propertyNames"`
			} `json:"hookWhen"`
		} `json:"properties"`
		DependentRequired map[string][]string `json:"dependentRequired"`
	}
	require.NoError(t, unmarshalJSON(SchemaV1, &schema))
	assert.Equal(t, []string{"ingress", "request", "outbound", "egress", "reply", "report"}, schema.Properties.HookWhen.PropertyNames.Enum)
	assert.Equal(t, []string{"configSchema"}, schema.DependentRequired["hookWhen"])

	// Compile-time rejection matrix.
	baseSchema := `configSchema: {type: "object", properties: {
    replies: {type: "boolean", title: "Replies", default: false},
    mode: {type: "string", title: "Mode", enum: ["a", "b"]},
    tags: {type: "array", title: "Tags"},
    extra: {type: "object", title: "Extra"},
    words: {type: "string", title: "Words", format: "keywords"}
  }}`
	for name, tc := range map[string]struct {
		src, want string
	}{
		"non-object": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: "bad"}; export function reply() { return {action: "pass"}; }`,
			"hookWhen must be a non-empty object",
		},
		"null": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: null}; export function reply() { return {action: "pass"}; }`,
			"hookWhen must be a non-empty object",
		},
		"empty object": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {}}; export function reply() { return {action: "pass"}; }`,
			"hookWhen must be a non-empty object",
		},
		"unexported hook": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {egress: {replies: true}}}; export function reply() { return {action: "pass"}; }`,
			"names unexported hook",
		},
		"no transform part": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/v1/chat/completions"}], hookWhen: {reply: {replies: true}}};`,
			"hookWhen belongs to the request processing part",
		},
		"missing configSchema": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, hookWhen: {reply: {replies: true}}}; export function reply() { return {action: "pass"}; }`,
			"hookWhen requires meta configSchema",
		},
		"empty condition": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {reply: {}}}; export function reply() { return {action: "pass"}; }`,
			"must be a non-empty object",
		},
		"unknown property": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {reply: {missing: true}}}; export function reply() { return {action: "pass"}; }`,
			"must name a top-level property of configSchema",
		},
		"array property": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {reply: {tags: "x"}}}; export function reply() { return {action: "pass"}; }`,
			"must name a property of type string, number, integer or boolean",
		},
		"object property": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {reply: {extra: {}}}}; export function reply() { return {action: "pass"}; }`,
			"must name a property of type string, number, integer or boolean",
		},
		"keywords property": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {reply: {words: "foo"}}}; export function reply() { return {action: "pass"}; }`,
			"must not reference a keywords property",
		},
		"wrong value type": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {reply: {replies: "true"}}}; export function reply() { return {action: "pass"}; }`,
			"must be a boolean",
		},
		"outside enum": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {reply: {mode: "c"}}}; export function reply() { return {action: "pass"}; }`,
			"must be one of the listed values",
		},
		"empty list": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {reply: {mode: []}}}; export function reply() { return {action: "pass"}; }`,
			"must be a value or a non-empty array of values",
		},
		"duplicate values": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, ` + baseSchema + `, hookWhen: {reply: {mode: ["a", "a"]}}}; export function reply() { return {action: "pass"}; }`,
			"values must be unique",
		},
		"integer beyond 2^53": {
			`export const meta = {apiVersion: 1, key: "k", name: "K", version: "1.0.0", author: {name: "T"}, configSchema: {type: "object", properties: {level: {type: "integer", title: "Level"}}}, hookWhen: {reply: {level: 9007199254740994}}}; export function reply() { return {action: "pass"}; }`,
			"must be an integer",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := CompilePlugin(tc.src, Options{})
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := marshalJSON(v)
	require.NoError(t, err)
	return string(b)
}
