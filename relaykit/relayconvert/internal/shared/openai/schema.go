package openai

import (
	"encoding/json"
	"maps"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

// JSONSchemaFields normalizes a decoded format object in place. Some clients
// wrap the fields in another json_schema. Explicit outer fields take precedence.
// The schema itself stays raw so its property order survives both conversions.
func JSONSchemaFields(fields map[string]json.RawMessage) map[string]json.RawMessage {
	if raw, ok := fields["json_schema"]; ok {
		var nested map[string]json.RawMessage
		if kitutil.Unmarshal(raw, &nested) == nil && nested != nil {
			delete(fields, "json_schema")
			maps.Copy(nested, fields)
			fields = nested
		}
	}
	delete(fields, "type")
	return fields
}
