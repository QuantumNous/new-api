package gemini

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"unicode"
	"unicode/utf16"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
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
				if _, err := c.Writer.Write(chunk); err != nil {
					writeErr = err
					logger.LogError(c, common.LogText("failed to copy response body: %s", err.Error()))
				} else {
					c.Writer.Flush()
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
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
	isParts      bool
	isPart       bool
	inInlineData bool
	isSnakeData  bool
	isImageMime  bool
	candidate    int
	part         int
}

var base64DataByteTable = func() [256]bool {
	var t [256]bool
	for c := byte('A'); c <= 'Z'; c++ {
		t[c] = true
	}
	for c := byte('a'); c <= 'z'; c++ {
		t[c] = true
	}
	for c := byte('0'); c <= '9'; c++ {
		t[c] = true
	}
	t['+'] = true
	t['/'] = true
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
	if base64DataByteTable[ch] {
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
	for _, ch := range plain {
		if ch < 0x20 {
			return fmt.Errorf("invalid control character 0x%02x in inlineData.data", ch)
		}
		if !valid {
			continue
		}
		if base64DataByteTable[ch] {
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
	readingMime   bool
	skippingData  bool
	skipImageOnly bool
	keyOverflow   bool
	keyBuf        []byte
	skipNonEmpty  bool
	unicodeLeft   int
	unicodeVal    rune
	highSurrogate rune
	b64           streamingBase64Counter
}

func (s *geminiStreamCompactor) observeDecodedRune(r rune) {
	if !unicode.IsSpace(r) {
		s.skipNonEmpty = true
	}
	if !s.skipImageOnly {
		if r >= 0 && r < 128 {
			s.b64.addByte(byte(r))
		} else {
			s.b64.valid = false
		}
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
			rem := p[i:]
			quoteIdx := bytes.IndexByte(rem, '"')
			slashIdx := bytes.IndexByte(rem, '\\')
			end := len(rem)
			if quoteIdx >= 0 && quoteIdx < end {
				end = quoteIdx
			}
			if slashIdx >= 0 && slashIdx < end {
				end = slashIdx
			}
			if end > 0 {
				plain := rem[:end]
				s.flushPendingSurrogate()
				if s.skipImageOnly {
					if !s.skipNonEmpty {
						for j, ch := range plain {
							if ch < 0x20 {
								if s.invalidJSON == nil {
									s.invalidJSON = fmt.Errorf("invalid control character 0x%02x in inlineData.data", ch)
								}
								plain = nil
								break
							}
							if ch != ' ' {
								s.skipNonEmpty = true
								plain = plain[j+1:]
								break
							}
						}
					}
					if s.invalidJSON == nil {
						for len(plain) >= 8 {
							w := binary.LittleEndian.Uint64(plain)
							if (w-0x2020202020202020)&^w&0x8080808080808080 != 0 {
								break
							}
							plain = plain[8:]
						}
						for _, ch := range plain {
							if ch < 0x20 {
								s.invalidJSON = fmt.Errorf("invalid control character 0x%02x in inlineData.data", ch)
								break
							}
						}
					}
				} else {
					if !s.skipNonEmpty {
						for _, ch := range plain {
							if ch != ' ' {
								s.skipNonEmpty = true
								break
							}
						}
					}
					if err := s.b64.addPlain(plain); err != nil && s.invalidJSON == nil {
						s.invalidJSON = err
					}
				}
				i += end
				start = i
			}
			if i >= len(p) {
				break
			}
			ch := p[i]
			if ch == '\\' {
				s.escaped = true
				i++
				start = i
				continue
			}
			s.flushPendingSurrogate()
			if s.skipNonEmpty {
				s.compact.WriteByte('x')
			}
			s.compact.WriteByte('"')
			s.recordInlineMeta()
			s.inString = false
			s.skippingData = false
			s.skipImageOnly = false
			i++
			start = i
			continue
		}

		ch := p[i]
		if s.inString {
			if s.escaped {
				s.escaped = false
				if s.readingKey || s.readingMime {
					s.keyOverflow = true
				}
				i++
				continue
			}
			if ch == '\\' {
				s.escaped = true
				i++
				continue
			}
			if ch == '"' {
				if n := len(s.stack); n > 0 {
					if s.readingKey {
						if s.keyOverflow {
							s.stack[n-1].key = ""
						} else {
							s.stack[n-1].key = string(s.keyBuf)
						}
					} else if s.readingMime && !s.keyOverflow {
						s.stack[n-1].isImageMime = bytes.HasPrefix(s.keyBuf, []byte("image/"))
					}
				}
				s.readingKey = false
				s.readingMime = false
				s.inString = false
				i++
				continue
			}
			if (s.readingKey || s.readingMime) && !s.keyOverflow {
				if len(s.keyBuf) < 64 {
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
					s.keyBuf = s.keyBuf[:0]
				} else if top.inInlineData && (top.key == "mimeType" || top.key == "mime_type") {
					s.readingMime = true
					s.keyOverflow = false
					s.keyBuf = s.keyBuf[:0]
				} else if top.inInlineData && top.key == "data" {
					s.compact.Write(p[start : i+1])
					s.skippingData = true
					s.skipImageOnly = top.isImageMime
					s.skipNonEmpty = false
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
				frame.candidate = parent.candidate
				frame.part = parent.part
				if parent.isCandidates {
					frame.candidate = parent.index
					frame.part = -1
				} else if parent.isParts {
					frame.part = parent.index
					frame.isPart = true
				} else if parent.isPart && (parent.key == "inlineData" || parent.key == "inline_data") {
					frame.inInlineData = true
					frame.isSnakeData = parent.key == "inline_data"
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
				frame.candidate = parent.candidate
				frame.part = parent.part
				if parent.isObject && parent.key == "candidates" && n == 1 {
					frame.isCandidates = true
				} else if parent.isObject && parent.key == "parts" && n >= 2 && s.stack[n-2].key == "content" {
					frame.isParts = true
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
