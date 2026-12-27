package gemini

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/MoeForge/moego/base64"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

const geminiStreamCopyBufSize = 32 * 1024

func GeminiTextGenerationHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	if shouldBufferGeminiNativeResponse(c, resp) {
		return handleBufferedGeminiTextGeneration(c, info, resp)
	}

	return handleStreamingGeminiTextGeneration(c, info, resp)
}

func shouldBufferGeminiNativeResponse(c *gin.Context, resp *http.Response) bool {
	if common.DebugEnabled || c == nil || c.Writer == nil || resp == nil || resp.Body == nil {
		return true
	}
	if requestplugin.HasReplyCheck(c) {
		return true
	}
	if resp.Header != nil && resp.Header.Get("Content-Encoding") != "" {
		return true
	}
	return resp.StatusCode != 0 && (resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices)
}

func handleBufferedGeminiTextGeneration(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	logger.LogDebug(c, "Gemini native response body: %s", responseBody)

	var geminiResponse dto.GeminiChatResponse
	usage, apiErr := decodeGeminiResponse(c, info, responseBody, &geminiResponse)
	if apiErr != nil {
		return nil, apiErr
	}
	service.IOCopyBytesGracefully(c, resp, responseBody)

	return usage, nil
}

func handleStreamingGeminiTextGeneration(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	var compactor geminiStreamCompactor
	buf := make([]byte, geminiStreamCopyBufSize)
	headersWritten := false
	var writeErr error
	var writeBudget helper.StreamWriteBudget
	rc := http.NewResponseController(c.Writer)
	deadlineSupported := true
	deadlineApplied := false
	flushErrorSupported := true
	defer func() {
		if deadlineApplied && writeErr == nil {
			_ = rc.SetWriteDeadline(time.Time{})
		}
	}()

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			compactor.write(chunk)
			if !headersWritten {
				for k, v := range resp.Header {
					if !service.ShouldCopyUpstreamHeader(c, k, v) {
						continue
					}
					for _, val := range v {
						c.Writer.Header().Add(k, val)
					}
				}
				statusCode := resp.StatusCode
				if statusCode == 0 {
					statusCode = http.StatusOK
				}
				c.Writer.WriteHeader(statusCode)
				headersWritten = true
			}
			if writeErr == nil {
				if deadlineSupported {
					if err := rc.SetWriteDeadline(writeBudget.Deadline(time.Now(), len(chunk))); err == nil {
						deadlineApplied = true
					} else if errors.Is(err, http.ErrNotSupported) {
						deadlineSupported = false
					}
				}
				if _, err := c.Writer.Write(chunk); err != nil {
					writeErr = err
					logger.LogError(c, common.LogText("failed to copy response body: %s", err.Error()))
				} else if flushErrorSupported {
					if err := rc.Flush(); err != nil {
						if errors.Is(err, http.ErrNotSupported) {
							flushErrorSupported = false
							c.Writer.Flush()
						} else {
							writeErr = err
							logger.LogError(c, common.LogText("failed to flush response body: %s", err.Error()))
						}
					}
				} else {
					c.Writer.Flush()
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			if headersWritten && writeErr == nil && compactor.invalidJSON == nil && len(compactor.stack) == 0 && !compactor.inString {
				trimmed := bytes.Trim(compactor.compact.Bytes(), " \t\r\n")
				if len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' {
					var geminiResponse dto.GeminiChatResponse
					if err := common.DecodeJsonBody(bytes.NewReader(trimmed), &geminiResponse); err == nil {
						var grounding geminiGroundingCounter
						observeGeminiResponse(c, info, &geminiResponse, trimmed, &grounding)
						usage := buildUsageFromGeminiResponseWithStreamMeta(c, info, &geminiResponse, compactor.inlineMeta)
						logger.LogWarn(c, common.LogText("upstream read error after delivering complete Gemini response: %s", readErr.Error()))
						return &usage, nil
					}
				}
			}
			return nil, types.NewOpenAIError(readErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	}

	if compactor.invalidJSON != nil {
		return nil, types.NewOpenAIError(compactor.invalidJSON, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	var geminiResponse dto.GeminiChatResponse
	return decodeGeminiResponseWithStreamMeta(c, info, compactor.compact.Bytes(), &geminiResponse, compactor.inlineMeta)
}

type geminiPartKey struct {
	candidate int
	part      int
	snake     bool
}

type geminiInlineDataMeta struct {
	compacted     bool
	nonEmpty      bool
	pcmValid      bool
	pcmDecodedLen int64
}

type geminiJSONFrame struct {
	isObject     bool
	expectKey    bool
	key          string
	index        int
	isCandidates bool
	isCandidate  bool
	isContent    bool
	isParts      bool
	isPart       bool
	inInlineData bool
	isSnakeData  bool
	candidate    int
	part         int
}

var base64DataByteTable = func() [256]byte {
	var t [256]byte
	for c := byte('A'); c <= 'Z'; c++ {
		t[c] = 1
	}
	for c := byte('a'); c <= 'z'; c++ {
		t[c] = 1
	}
	for c := byte('0'); c <= '9'; c++ {
		t[c] = 1
	}
	t['+'] = 1
	t['/'] = 1
	return t
}()

type streamingBase64Counter struct {
	valid   bool
	dataLen int64
	padLen  int64
}

func (b *streamingBase64Counter) reset() {
	b.valid = true
	b.dataLen = 0
	b.padLen = 0
}

func (b *streamingBase64Counter) addByte(ch byte) {
	if !b.valid {
		return
	}
	if base64DataByteTable[ch] != 0 {
		if b.padLen > 0 {
			b.valid = false
			return
		}
		b.dataLen++
		return
	}
	if ch == '\r' || ch == '\n' {
		return
	}
	if ch == '=' {
		if b.padLen >= 2 {
			b.valid = false
			return
		}
		b.padLen++
		return
	}
	b.valid = false
}

func (b *streamingBase64Counter) addPlain(plain []byte) error {
	valid := b.valid
	dataLen := b.dataLen
	padLen := b.padLen
	if valid && padLen == 0 && len(plain) >= 64 {
		prefixLen := len(plain) &^ 3
		if prefixLen >= 4 && plain[prefixLen-1] == '=' {
			prefixLen -= 4
		}
		if prefixLen >= 64 {
			decodedLen, err := base64.RawStdEncoding.ValidateString(unsafe.String(unsafe.SliceData(plain), prefixLen))
			if err == nil && decodedLen == (prefixLen/4)*3 {
				dataLen += int64(prefixLen)
				plain = plain[prefixLen:]
			}
		}
	}
	for i, ch := range plain {
		if ch < 0x20 {
			return fmt.Errorf("invalid control character 0x%02x in inlineData.data", ch)
		}
		if !valid {
			rest := plain[i+1:]
			for len(rest) >= 8 {
				w := binary.LittleEndian.Uint64(rest)
				if (w-0x2020202020202020)&^w&0x8080808080808080 != 0 {
					break
				}
				rest = rest[8:]
			}
			for _, rch := range rest {
				if rch < 0x20 {
					return fmt.Errorf("invalid control character 0x%02x in inlineData.data", rch)
				}
			}
			break
		}
		if base64DataByteTable[ch] != 0 {
			if padLen > 0 {
				valid = false
				continue
			}
			dataLen++
			continue
		}
		if ch == '=' && padLen < 2 {
			padLen++
			continue
		}
		valid = false
	}
	b.valid = valid
	b.dataLen = dataLen
	b.padLen = padLen
	return nil
}

func (b *streamingBase64Counter) finish() (int64, bool) {
	if !b.valid {
		return 0, false
	}
	total := b.dataLen + b.padLen
	if total%4 != 0 || b.padLen > 2 {
		return 0, false
	}
	if total == 0 {
		return 0, true
	}
	decoded := (total/4)*3 - b.padLen
	if decoded < 0 {
		return 0, false
	}
	return decoded, true
}

func parseHexNibble(ch byte) (rune, bool) {
	switch {
	case ch >= '0' && ch <= '9':
		return rune(ch - '0'), true
	case ch >= 'a' && ch <= 'f':
		return rune(ch-'a') + 10, true
	case ch >= 'A' && ch <= 'F':
		return rune(ch-'A') + 10, true
	default:
		return 0, false
	}
}

// geminiStreamCompactor builds a valid copy of a Gemini JSON response while
// replacing candidates[].content.parts[].inlineData.data (and inline_data.data)
// string payloads with a 1-byte non-empty marker (or empty string) so
// multi-megabyte base64 blobs are never retained in memory.
type geminiStreamCompactor struct {
	compact       bytes.Buffer
	inlineMeta    map[geminiPartKey]geminiInlineDataMeta
	stack         []geminiJSONFrame
	invalidJSON   error
	inString      bool
	escaped       bool
	readingKey    bool
	skippingData  bool
	keyOverflow   bool
	keyHasEscape  bool
	keyBuf        []byte
	skipNonEmpty  bool
	utf8Buf       [4]byte
	utf8Len       int
	unicodeLeft   int
	unicodeVal    rune
	highSurrogate rune
	b64           streamingBase64Counter
}

func (s *geminiStreamCompactor) observeDecodedRune(r rune) {
	s.flushPendingUTF8()
	if !unicode.IsSpace(r) {
		s.skipNonEmpty = true
	}
	if r >= 0 && r < 128 {
		s.b64.addByte(byte(r))
	} else {
		s.b64.valid = false
	}
}

func (s *geminiStreamCompactor) flushPendingUTF8() {
	if s.utf8Len > 0 {
		s.utf8Len = 0
		s.skipNonEmpty = true
	}
}

func (s *geminiStreamCompactor) scanPlainWhitespace(plain []byte) {
	j := 0
	if s.utf8Len > 0 {
		for j < len(plain) && s.utf8Len < len(s.utf8Buf) {
			ch := plain[j]
			if ch < 0x80 {
				s.utf8Len = 0
				s.skipNonEmpty = true
				return
			}
			s.utf8Buf[s.utf8Len] = ch
			s.utf8Len++
			j++
			if utf8.FullRune(s.utf8Buf[:s.utf8Len]) {
				r, size := utf8.DecodeRune(s.utf8Buf[:s.utf8Len])
				s.utf8Len = 0
				if (r == utf8.RuneError && size == 1) || !unicode.IsSpace(r) {
					s.skipNonEmpty = true
					return
				}
				break
			}
		}
		if s.utf8Len > 0 {
			return
		}
	}
	for j < len(plain) {
		ch := plain[j]
		if ch < 0x80 {
			if ch == ' ' {
				j++
				continue
			}
			if ch < 0x20 {
				return
			}
			s.skipNonEmpty = true
			return
		}
		if !utf8.FullRune(plain[j:]) {
			s.utf8Len = copy(s.utf8Buf[:], plain[j:])
			return
		}
		r, size := utf8.DecodeRune(plain[j:])
		if (r == utf8.RuneError && size == 1) || !unicode.IsSpace(r) {
			s.skipNonEmpty = true
			return
		}
		j += size
	}
}

func (s *geminiStreamCompactor) flushPendingSurrogate() {
	if s.highSurrogate != 0 {
		s.highSurrogate = 0
		s.skipNonEmpty = true
		s.b64.valid = false
	}
}

func (s *geminiStreamCompactor) write(p []byte) {
	quotePos, slashPos := -1, -1
	start := 0
	for i := 0; i < len(p); {
		if s.inString && s.skippingData {
			if s.unicodeLeft > 0 {
				v, ok := parseHexNibble(p[i])
				if !ok {
					if s.invalidJSON == nil {
						s.invalidJSON = fmt.Errorf("invalid unicode escape character %q in inlineData.data", p[i])
					}
					s.b64.valid = false
					s.skipNonEmpty = true
					s.unicodeLeft = 0
					i++
					start = i
					continue
				}
				s.unicodeVal = (s.unicodeVal << 4) | v
				s.unicodeLeft--
				if s.unicodeLeft == 0 {
					r := s.unicodeVal
					s.unicodeVal = 0
					if utf16.IsSurrogate(r) {
						if r >= 0xD800 && r <= 0xDBFF {
							s.flushPendingSurrogate()
							s.highSurrogate = r
						} else if s.highSurrogate != 0 {
							decoded := utf16.DecodeRune(s.highSurrogate, r)
							s.highSurrogate = 0
							s.observeDecodedRune(decoded)
						} else {
							s.skipNonEmpty = true
							s.b64.valid = false
						}
					} else {
						s.flushPendingSurrogate()
						s.observeDecodedRune(r)
					}
				}
				i++
				start = i
				continue
			}
			if s.escaped {
				ch := p[i]
				s.escaped = false
				if ch == 'u' {
					s.unicodeLeft = 4
					s.unicodeVal = 0
					i++
					start = i
					continue
				}
				s.flushPendingSurrogate()
				switch ch {
				case '"':
					s.observeDecodedRune('"')
				case '\\':
					s.observeDecodedRune('\\')
				case '/':
					s.observeDecodedRune('/')
				case 'b':
					s.observeDecodedRune('\b')
				case 'f':
					s.observeDecodedRune('\f')
				case 'n':
					s.observeDecodedRune('\n')
				case 'r':
					s.observeDecodedRune('\r')
				case 't':
					s.observeDecodedRune('\t')
				default:
					if s.invalidJSON == nil {
						s.invalidJSON = fmt.Errorf("invalid escape sequence \\%c in inlineData.data", ch)
					}
					s.skipNonEmpty = true
					s.b64.valid = false
				}
				i++
				start = i
				continue
			}
			if quotePos < i {
				if idx := bytes.IndexByte(p[i:], '"'); idx >= 0 {
					quotePos = i + idx
				} else {
					quotePos = len(p)
				}
			}
			if slashPos < i {
				if idx := bytes.IndexByte(p[i:], '\\'); idx >= 0 {
					slashPos = i + idx
				} else {
					slashPos = len(p)
				}
			}
			rem := p[i:]
			end := min(quotePos, slashPos) - i
			if end > 0 {
				plain := rem[:end]
				s.flushPendingSurrogate()
				if !s.skipNonEmpty {
					s.scanPlainWhitespace(plain)
				}
				if err := s.b64.addPlain(plain); err != nil && s.invalidJSON == nil {
					s.invalidJSON = err
				}
				i += end
				start = i
			}
			if i >= len(p) {
				break
			}
			ch := p[i]
			if ch == '\\' {
				s.flushPendingUTF8()
				s.escaped = true
				i++
				start = i
				continue
			}
			s.flushPendingUTF8()
			s.flushPendingSurrogate()
			if s.skipNonEmpty {
				s.compact.WriteByte('x')
			}
			s.compact.WriteByte('"')
			s.recordInlineMeta()
			s.inString = false
			s.skippingData = false
			i++
			start = i
			continue
		}

		ch := p[i]
		if s.inString {
			if s.escaped {
				s.escaped = false
				if s.readingKey && !s.keyOverflow {
					if len(s.keyBuf) < 128 {
						s.keyBuf = append(s.keyBuf, ch)
					} else {
						s.keyOverflow = true
					}
				}
				i++
				continue
			}
			if ch == '\\' {
				s.escaped = true
				if s.readingKey && !s.keyOverflow {
					s.keyHasEscape = true
					if len(s.keyBuf) < 128 {
						s.keyBuf = append(s.keyBuf, ch)
					} else {
						s.keyOverflow = true
					}
				}
				i++
				continue
			}
			if ch == '"' {
				if n := len(s.stack); n > 0 && s.readingKey {
					if s.keyOverflow {
						s.stack[n-1].key = ""
					} else if s.keyHasEscape {
						quoted := make([]byte, 0, len(s.keyBuf)+2)
						quoted = append(quoted, '"')
						quoted = append(quoted, s.keyBuf...)
						quoted = append(quoted, '"')
						var decoded string
						if err := common.Unmarshal(quoted, &decoded); err == nil {
							s.stack[n-1].key = decoded
						} else {
							s.stack[n-1].key = ""
						}
					} else {
						s.stack[n-1].key = string(s.keyBuf)
					}
				}
				s.readingKey = false
				s.keyHasEscape = false
				s.inString = false
				i++
				continue
			}
			if s.readingKey && !s.keyOverflow {
				if len(s.keyBuf) < 128 {
					s.keyBuf = append(s.keyBuf, ch)
				} else {
					s.keyOverflow = true
				}
			}
			i++
			continue
		}

		switch ch {
		case '"':
			s.inString = true
			if n := len(s.stack); n > 0 && s.stack[n-1].isObject {
				top := &s.stack[n-1]
				if top.expectKey {
					s.readingKey = true
					s.keyOverflow = false
					s.keyHasEscape = false
					s.keyBuf = s.keyBuf[:0]
				} else if top.inInlineData && top.key == "data" {
					s.compact.Write(p[start : i+1])
					s.skippingData = true
					s.skipNonEmpty = false
					s.utf8Len = 0
					s.unicodeLeft = 0
					s.unicodeVal = 0
					s.highSurrogate = 0
					s.b64.reset()
					start = i + 1
				}
			}
		case '{':
			frame := geminiJSONFrame{isObject: true, expectKey: true, candidate: -1, part: -1}
			if n := len(s.stack); n > 0 {
				parent := &s.stack[n-1]
				if parent.isCandidates {
					frame.isCandidate = true
					frame.candidate = parent.index
				} else if parent.isCandidate && parent.key == "content" {
					frame.isContent = true
					frame.candidate = parent.candidate
				} else if parent.isParts {
					frame.isPart = true
					frame.candidate = parent.candidate
					frame.part = parent.index
				} else if parent.isPart && (parent.key == "inlineData" || parent.key == "inline_data") {
					frame.inInlineData = true
					frame.isSnakeData = parent.key == "inline_data"
					frame.candidate = parent.candidate
					frame.part = parent.part
					if s.inlineMeta == nil {
						s.inlineMeta = make(map[geminiPartKey]geminiInlineDataMeta)
					}
					s.inlineMeta[geminiPartKey{candidate: frame.candidate, part: frame.part, snake: frame.isSnakeData}] = geminiInlineDataMeta{}
				}
			}
			s.stack = append(s.stack, frame)
		case '}':
			if len(s.stack) > 0 {
				s.stack = s.stack[:len(s.stack)-1]
			}
		case '[':
			frame := geminiJSONFrame{isObject: false, candidate: -1, part: -1}
			if n := len(s.stack); n > 0 {
				parent := &s.stack[n-1]
				if parent.isObject && n == 1 && parent.key == "candidates" {
					frame.isCandidates = true
				} else if parent.isContent && parent.key == "parts" {
					frame.isParts = true
					frame.candidate = parent.candidate
				}
			}
			s.stack = append(s.stack, frame)
		case ']':
			if len(s.stack) > 0 {
				s.stack = s.stack[:len(s.stack)-1]
			}
		case ':':
			if n := len(s.stack); n > 0 && s.stack[n-1].isObject {
				s.stack[n-1].expectKey = false
			}
		case ',':
			if n := len(s.stack); n > 0 {
				if s.stack[n-1].isObject {
					s.stack[n-1].expectKey = true
					s.stack[n-1].key = ""
				} else {
					s.stack[n-1].index++
				}
			}
		}
		i++
	}
	if start < len(p) && !s.skippingData {
		s.compact.Write(p[start:])
	}
}

func (s *geminiStreamCompactor) recordInlineMeta() {
	if len(s.stack) == 0 {
		return
	}
	top := s.stack[len(s.stack)-1]
	if top.candidate < 0 || top.part < 0 {
		return
	}
	decodedLen, valid := s.b64.finish()
	if s.inlineMeta == nil {
		s.inlineMeta = make(map[geminiPartKey]geminiInlineDataMeta)
	}
	s.inlineMeta[geminiPartKey{candidate: top.candidate, part: top.part, snake: top.isSnakeData}] = geminiInlineDataMeta{
		compacted:     true,
		nonEmpty:      s.skipNonEmpty,
		pcmValid:      valid,
		pcmDecodedLen: decodedLen,
	}
}

func NativeGeminiEmbeddingHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	logger.LogDebug(c, "Gemini native embedding response body: %s", responseBody)

	var metadata *dto.GeminiEmbeddingUsageMetadata
	if info.IsGeminiBatchEmbedding {
		var geminiResponse dto.GeminiBatchEmbeddingResponse
		err = common.Unmarshal(responseBody, &geminiResponse)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		metadata = geminiResponse.UsageMetadata
	} else {
		var geminiResponse dto.GeminiEmbeddingResponse
		err = common.Unmarshal(responseBody, &geminiResponse)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		metadata = geminiResponse.UsageMetadata
	}

	var usage *dto.Usage
	if upstream := metadata.GeminiUsageMetadata(); upstream != nil {
		upstreamUsage := buildUsageFromGeminiMetadata(upstream, info.GetEstimatePromptTokens())
		usage = &upstreamUsage
	} else {
		usage = service.ResponseText2Usage(c, "", info.UpstreamModelName, info.GetEstimatePromptTokens())
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)

	return usage, nil
}

func GeminiTextGenerationStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	helper.SetEventStreamHeaders(c)

	return geminiStreamHandler(c, info, resp, func(data string, geminiResponse *dto.GeminiChatResponse) bool {
		err := helper.StringData(c, data)
		if err != nil {
			logger.LogError(c, common.LogText("failed to write stream data: %s", err.Error()))
			return false
		}
		info.SendResponseCount++
		return true
	})
}
