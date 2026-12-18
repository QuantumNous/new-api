package common

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/gin-gonic/gin"
)

// Message is text shown in the web console. Key is the English source text and
// also its key in web/src/i18n/locales; Params fill its {{name}} placeholders.
// The web console translates Key with Params, so the backend only renders the
// English text, for API callers and log fallbacks. Params carry display-ready
// values: format quota with logger.FormatQuota before passing it.
type Message struct {
	Key    string         `json:"key"`
	Params map[string]any `json:"params,omitempty"`
}

func NewMessage(key string, params ...map[string]any) *Message {
	message := &Message{Key: key}
	if len(params) > 0 {
		message.Params = params[0]
	}
	return message
}

// PublicError is the error suitable for a response or a stored failure
// shown to users. Call it at the presentation boundary so retry, auditing
// and server logging still receive the original error.
func PublicError(err error) error {
	if message, ok := errors.AsType[*Message](err); ok {
		// The public message can wrap a private database cause, and its
		// interpolation parameters are sent separately in the JSON response.
		if PublicErrorText(message.Key) != message.Key {
			return NewMessage(kitutil.NetworkErrorMessage)
		}
		for _, value := range message.Params {
			if cause, ok := value.(error); ok && kitutil.IsNetworkError(cause) {
				return NewMessage(kitutil.NetworkErrorMessage)
			}
			detail := fmt.Sprint(value)
			if PublicErrorText(detail) != detail {
				return NewMessage(kitutil.NetworkErrorMessage)
			}
		}
		if kitutil.IsNetworkError(err) {
			return message
		}
		return err
	}
	if kitutil.IsNetworkError(err) {
		return NewMessage(kitutil.NetworkErrorMessage)
	}
	return err
}

// PublicErrorText handles a failure that a provider or an older record
// supplies as text.
func PublicErrorText(message string) string { return kitutil.PublicErrorText(message) }

// Error renders the English text, so a Message can be returned as an error and
// reach the web console through ApiError.
func (m *Message) Error() string {
	if len(m.Params) == 0 {
		return m.Key
	}
	// One pass over the key, so a value that contains "{{name}}" stays as is.
	pairs := make([]string, 0, len(m.Params)*2)
	for name, value := range m.Params {
		pairs = append(pairs, "{{"+name+"}}", fmt.Sprint(value))
	}
	return strings.NewReplacer(pairs...).Replace(m.Key)
}

// Fields returns the response fields the web console translates. Callers put
// the English text in the field their response shape already uses.
func (m *Message) Fields() gin.H {
	fields := gin.H{"message_key": m.Key}
	if len(m.Params) > 0 {
		fields["message_params"] = m.Params
	}
	return fields
}
