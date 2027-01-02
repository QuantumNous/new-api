package controller

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeUpstreamImageSizes(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{name: "missing", raw: "", want: ""},
		{name: "json null", raw: `null`, want: ""},
		{name: "string null", raw: `"null"`, want: ""},
		{name: "empty string", raw: `"   "`, want: ""},
		{name: "object", raw: `{"1024x1024":true}`, want: ""},
		{name: "number", raw: `123`, want: ""},
		{name: "empty array", raw: `[]`, want: ""},
		{name: "stringified array", raw: `"[\"1024x1024\",\"1664x928\"]"`, want: `["1024x1024","1664x928"]`},
		{name: "null string with whitespace", raw: `" null "`, want: ""},
		{name: "canonicalizes and dedupes", raw: `[" 1664X928 ", "1024x1024", "1024x1024"]`, want: `["1664x928","1024x1024"]`},
		{name: "invalid size", raw: `["1024"]`, want: ""},
		{name: "mixed non-string entry", raw: `["1024x1024", 2048]`, want: ""},
		{name: "stringified invalid json", raw: `"[not json]"`, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, normalizeUpstreamImageSizes(json.RawMessage(tc.raw)))
		})
	}
}
