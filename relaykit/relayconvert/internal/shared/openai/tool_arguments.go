package openai

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

// MaxToolCallBufferBytes bounds the validation copy of streamed arguments.
const MaxToolCallBufferBytes = 8 << 20

// IsToolArgumentObject checks a complete function input. The source protocol
// decides whether an absent input represents a no-argument call.
func IsToolArgumentObject(arguments string) bool {
	raw := kitutil.StringToByteSlice(strings.Trim(arguments, " \t\r\n"))
	return len(raw) >= 2 && raw[0] == '{' && raw[len(raw)-1] == '}' && kitutil.Valid(raw)
}

// ToolOutputText preserves a string result verbatim and encodes application
// JSON as text when the destination expects a string or protocol blocks.
func ToolOutputText(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		raw, err := kitutil.Marshal(v)
		if err != nil {
			return fmt.Sprintf("%v", v)
		}
		return string(raw)
	}
}
