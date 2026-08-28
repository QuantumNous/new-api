package helper

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

// StreamEndedWithoutTerminal reports whether a relay stream finished without
// delivering the terminal event its protocol requires.
//
// StreamScannerHandler records how the transport ended in StreamStatus, but the
// handlers answered every end with the normal completion envelope: a stream cut
// by an upstream reset, a timeout or a scanner error still reached the client as
// content followed by a success-shaped end with no finish_reason /
// response.completed (QuantumNous/new-api#7059), which strict clients cannot
// tell from a stream that simply ended early.
//
// An abnormal transport end is a failure unless the response had already
// completed. A clean end (eof) is a failure only for protocols that always end
// with an explicit terminal event: an upstream that closes the connection after
// its last chunk without that event is as truncated as one that resets, and it
// is the case a "did the read fail" check misses.
func StreamEndedWithoutTerminal(info *relaycommon.RelayInfo) bool {
	if info == nil || info.StreamStatus == nil {
		return false
	}
	outcome := info.StreamStatus.OutcomeSnapshot()
	switch outcome.Response {
	case relaycommon.ResponseOutcomeCompleted, relaycommon.ResponseOutcomeIncomplete,
		relaycommon.ResponseOutcomeCancelled:
		// The client already has the terminal event of its protocol.
		return false
	}
	switch outcome.EndReason {
	case relaycommon.StreamEndReasonScannerErr, relaycommon.StreamEndReasonTimeout,
		relaycommon.StreamEndReasonPanic, relaycommon.StreamEndReasonPingFail:
		return true
	case relaycommon.StreamEndReasonEOF:
		return outcome.ExpectsTerminal && outcome.Response == relaycommon.ResponseOutcomeUnknown
	}
	return false
}

// EmitRelayFailureTerminal ends a response that stopped without its terminal
// event with an error event in the client's own protocol, so a strict client
// reads a failure instead of a stream that merely stopped. The caller must skip
// the completion envelope it would otherwise send, and keep whatever usage it
// already derived from the delivered output.
//
// The end reason and the upstream error stay in the server log. The client gets
// a fixed message: upstream error text can carry internal hosts, and no client
// can act on the difference between a reset and a timeout anyway.
//
// It reports whether an error event was written.
func EmitRelayFailureTerminal(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if !StreamEndedWithoutTerminal(info) {
		return false
	}
	logger.LogError(c, common.LogText("stream ended without a terminal event: %s, received=%d",
		info.StreamStatus.Summary(), info.ReceivedResponseCount))
	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	streamErrorData(c, info.RelayFormat, relayStreamIncompleteError(c, info.RelayFormat), info.ReceivedResponseCount)
	return true
}

// relayStreamIncompleteError builds the client-facing error of a truncated
// stream in the shape of the protocol the client asked for.
func relayStreamIncompleteError(c *gin.Context, format types.RelayFormat) *types.NewAPIError {
	message := i18n.T(c, i18n.MsgRelayStreamIncomplete)
	if format == types.RelayFormatClaude {
		return types.WithClaudeError(types.ClaudeError{Type: "api_error", Message: message}, http.StatusBadGateway)
	}
	return types.WithOpenAIError(types.OpenAIError{
		Message: message,
		Type:    string(types.ErrorTypeUpstreamError),
		Code:    string(types.ErrorCodeBadResponse),
	}, http.StatusBadGateway)
}
