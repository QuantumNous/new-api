package advancedcustom

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const (
	funASRRate          = 24000 // Realtime PCM16, mono, little endian.
	funASRFrame         = funASRRate * 2 * 60 / 1000
	funASRMaxAudio      = 10 * 60 * funASRRate * 2
	funASRTranscription = "conversation.item.input_audio_transcription."
)

// One Realtime upload can contain many VAD segments. The offline result
// replaces the online draft for its segment. Only is_end finishes the upload.
type funASRStream struct {
	pending   []byte
	sent      int
	committed bool
	signal    bool
	segments  int
	draft     bool
}

func writeFunASR(ws *websocket.Conn, kind int, data []byte) error {
	if err := ws.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	return ws.WriteMessage(kind, data)
}

func sendFunASR(ws *websocket.Conn, event map[string]any) error {
	data, err := common.Marshal(event)
	if err != nil {
		return err
	}
	return writeFunASR(ws, websocket.TextMessage, data)
}

var (
	errFunASRWrite   = errors.New("could not send audio to FunASR")
	errFunASRBilling = errors.New("could not reserve audio usage")
	errFunASRQuota   = errors.New("cannot reserve quota for more audio")
)

func funASRReservationError(err error) error {
	var apiErr *types.NewAPIError
	if errors.Is(err, service.ErrInsufficientTokenQuota) || (errors.As(err, &apiErr) && apiErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota) {
		return fmt.Errorf("%w: %w", errFunASRQuota, err)
	}
	return fmt.Errorf("%w: %w", errFunASRBilling, err)
}

// Keep operational details in the gateway log and out of client events.
func logFunASRFailure(c *gin.Context, stage string, err error) {
	message := common.MaskSensitiveInfo(err.Error(), common.UpstreamAddresses(c)...)
	logger.LogWarn(c, common.LogText("FunASR %s: %q", stage, common.LocalLogPreview(message)))
}

func (s *funASRStream) audio(info *relaycommon.RelayInfo, raw []byte) error {
	var event struct {
		Type  string `json:"type"`
		Audio string `json:"audio"`
	}
	if s.committed || common.Unmarshal(raw, &event) != nil {
		return errors.New("invalid audio event")
	}
	switch event.Type {
	case dto.RealtimeEventInputAudioBufferAppend:
		pcm, err := base64.StdEncoding.Strict().DecodeString(event.Audio)
		if err != nil || len(pcm) == 0 || len(pcm)%2 != 0 || s.sent+len(s.pending)+len(pcm) > funASRMaxAudio {
			return errors.New("expected up to ten minutes of mono 24 kHz PCM16 audio")
		}
		s.signal = s.signal || len(bytes.Trim(pcm, "\x00")) != 0
		// Client events need not line up with the 60 ms frames used for VAD.
		data := append(s.pending, pcm...)
		// Reserve the cumulative amount before forwarding. A tiered rate
		// can drop at a threshold, so cover each possible prefix if a write
		// fails. Other rates need only one reservation per append.
		tiered := info.TieredBillingSnapshot != nil
		if n := len(data) / funASRFrame * funASRFrame; n > 0 && !tiered {
			if err := service.ReserveRealtimeAudioInput(info, funASRTokens(s.sent+n)); err != nil {
				return funASRReservationError(err)
			}
		}
		for len(data) >= funASRFrame {
			if tiered {
				if err := service.ReserveRealtimeAudioInput(info, funASRTokens(s.sent+funASRFrame)); err != nil {
					return funASRReservationError(err)
				}
			}
			if err := writeFunASR(info.TargetWs, websocket.BinaryMessage, data[:funASRFrame]); err != nil {
				return fmt.Errorf("%w: %w", errFunASRWrite, err)
			}
			s.sent += funASRFrame
			data = data[funASRFrame:]
		}
		s.pending = bytes.Clone(data)
		return nil
	case "input_audio_buffer.commit":
		if s.sent+len(s.pending) == 0 {
			return errors.New("empty audio buffer")
		}
		if len(s.pending) > 0 {
			if err := service.ReserveRealtimeAudioInput(info, funASRTokens(s.sent+len(s.pending))); err != nil {
				return funASRReservationError(err)
			}
			if err := writeFunASR(info.TargetWs, websocket.BinaryMessage, s.pending); err != nil {
				return fmt.Errorf("%w: %w", errFunASRWrite, err)
			}
			s.sent += len(s.pending)
			s.pending = nil
		}
		s.committed = true
		if err := sendFunASR(info.TargetWs, map[string]any{"is_speaking": false, "is_end": true}); err != nil {
			return fmt.Errorf("%w: %w", errFunASRWrite, err)
		}
		return nil
	default:
		return errors.New("expected input_audio_buffer.append or input_audio_buffer.commit")
	}
}

func (s *funASRStream) result(client *websocket.Conn, raw []byte) (bool, error) {
	var event struct {
		Mode      string          `json:"mode"`
		Text      *string         `json:"text"`
		Final     bool            `json:"is_final"`
		End       bool            `json:"is_end"`
		Error     string          `json:"error"`
		Timestamp json.RawMessage `json:"timestamp"`
		Sentences json.RawMessage `json:"sentence_info"`
		Speaker   *string         `json:"spk_name"`
		Score     *float64        `json:"spk_score"`
	}
	if common.Unmarshal(raw, &event) != nil {
		return false, errors.New("malformed FunASR event")
	}
	if event.Error != "" {
		return false, fmt.Errorf("recognition failed: %s", event.Error)
	}
	if event.End {
		if !s.committed || !event.Final || s.draft {
			return false, errors.New("incomplete transcript")
		}
		return true, sendFunASR(client, map[string]any{"type": "funasr.transcription.done", "segments": s.segments})
	}
	if event.Text == nil {
		return false, errors.New("missing transcript")
	}
	// The offline fallback can produce text even on all-zero PCM.
	if !s.signal {
		return false, nil
	}
	item := map[string]any{"item_id": fmt.Sprintf("segment_%d", s.segments+1), "content_index": 0}
	switch {
	case event.Mode == "2pass-online":
		s.draft = s.draft || *event.Text != ""
		item["type"] = funASRTranscription + "delta"
		item["delta"] = *event.Text
	case event.Mode == "2pass-offline" && event.Final:
		s.draft = false
		s.segments++
		item["type"] = funASRTranscription + "completed"
		item["transcript"] = *event.Text
		meta := map[string]any{}
		if event.Timestamp != nil {
			meta["timestamp"] = event.Timestamp
		}
		if event.Sentences != nil {
			meta["sentence_info"] = event.Sentences
		}
		if event.Speaker != nil {
			meta["spk_name"] = *event.Speaker
		}
		if event.Score != nil {
			meta["spk_score"] = *event.Score
		}
		item["funasr"] = meta
	default:
		return false, errors.New("unexpected recognition result")
	}
	return false, sendFunASR(client, item)
}

// Apply the gateway's input audio rate (100 tokens per 0.06 minutes)
// once across the stream. Rounding each append makes usage depend on framing.
func funASRTokens(sent int) int {
	const bytesPerToken = funASRRate * 2 * 36 / 1000
	if sent == 0 {
		return 0
	}
	return max(1, sent/bytesPerToken)
}

// Return only the frames that made it upstream. Final settlement reconciles
// these totals with the reservation, including after a failed write.
func (s *funASRStream) usage() *dto.RealtimeUsage {
	tokens := funASRTokens(s.sent)
	u := &dto.RealtimeUsage{InputTokens: tokens, TotalTokens: tokens}
	u.InputTokenDetails.AudioTokens = tokens
	return u
}

// The two readers share no mutable session state. The event loop is the
// sole writer to each socket and settles even a partially sent recording.
func relayFunASR(c *gin.Context, info *relaycommon.RelayInfo) (*dto.RealtimeUsage, *types.NewAPIError) {
	client, target := info.ClientWs, info.TargetWs
	if client == nil || target == nil {
		return nil, types.NewError(errors.New("invalid FunASR connection"), types.ErrorCodeBadResponse, types.ErrOptionWithSkipRetry())
	}
	info.IsStream = true
	err := sendFunASR(target, map[string]any{
		"mode": "2pass", "wav_name": "realtime", "wav_format": "pcm", "audio_fs": funASRRate, "is_speaking": true,
		"chunk_size": []int{5, 10, 5}, "chunk_interval": 10, "encoder_chunk_look_back": 4, "decoder_chunk_look_back": 0,
	})
	if err != nil {
		logFunASRFailure(c, "handshake", err)
		return nil, types.NewError(errors.New("FunASR handshake failed"), types.ErrorCodeBadResponse)
	}
	var s funASRStream
	if sendFunASR(client, map[string]any{"type": dto.RealtimeEventTypeSessionCreated,
		"session": map[string]any{"model": info.OriginModelName, "input_audio_format": "pcm16", "turn_detection": nil}}) != nil {
		return s.usage(), nil
	}
	type message struct {
		from *websocket.Conn
		data []byte
		err  error
	}
	events := make(chan message)
	stop := make(chan struct{})
	defer close(stop)
	defer target.Close()
	defer client.Close()
	for _, ws := range []*websocket.Conn{client, target} {
		ws.SetReadLimit(1 << 20)
		go func() {
			for {
				kind, raw, err := ws.ReadMessage()
				if kind != websocket.TextMessage && err == nil {
					// Let the protocol decoder reject binary frames as malformed events.
					raw = nil
				}
				select {
				case <-stop:
					return
				case events <- message{ws, raw, err}:
				}
				if err != nil {
					return
				}
			}
		}()
	}
	fail := func(code, msg string) {
		_ = client.SetWriteDeadline(time.Now().Add(10 * time.Second))
		helper.WssError(c, client, types.OpenAIError{Type: "transcription_error", Code: code, Message: msg})
	}
	idle := time.NewTimer(time.Minute)
	defer idle.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return s.usage(), nil
		case <-idle.C:
			logger.LogWarn(c, "FunASR transcription timed out")
			fail("timeout", "FunASR transcription timed out")
			return s.usage(), nil
		case m := <-events:
			if m.err != nil {
				if m.from == target {
					logFunASRFailure(c, "upstream read", m.err)
					fail("upstream_error", "FunASR disconnected before the final result")
				}
				return s.usage(), nil
			}
			idle.Reset(time.Minute)
			if m.from == client {
				if err := s.audio(info, m.data); err != nil {
					if errors.Is(err, errFunASRQuota) {
						fail("insufficient_quota", errFunASRQuota.Error())
					} else if errors.Is(err, errFunASRBilling) {
						logFunASRFailure(c, "reservation", err)
						fail("server_error", errFunASRBilling.Error())
					} else if errors.Is(err, errFunASRWrite) {
						logFunASRFailure(c, "upstream write", err)
						fail("upstream_error", errFunASRWrite.Error())
					} else {
						fail("invalid_audio", err.Error())
					}
					return s.usage(), nil
				}
				continue
			}
			info.SetFirstResponseTime()
			done, err := s.result(client, m.data)
			if err != nil {
				logFunASRFailure(c, "result", err)
				fail("upstream_error", "FunASR returned an incomplete transcript")
				return s.usage(), nil
			}
			if done {
				_ = client.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
				return s.usage(), nil
			}
		}
	}
}
