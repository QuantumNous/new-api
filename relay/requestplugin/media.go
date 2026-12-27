package requestplugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/maphash"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/MoeForge/moego/webp"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/requestpatch"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"golang.org/x/image/draw"
	"golang.org/x/image/riff"
	"golang.org/x/image/vp8"
	"golang.org/x/image/vp8l"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/semaphore"
)

// Limits of media.reencode.
const (
	maxReencodeBytes  = 20 << 20
	maxReencodePixels = 40_000_000
)

type imageReencodePool struct {
	slots  *semaphore.Weighted
	encode func(context.Context, inlineMedia, requestpatch.Effect) ([]requestpatch.Operation, *relaycommon.RequestPluginMediaChange, error)
}

// Read the process limit after startup has loaded .env.
var processImageEncoders = sync.OnceValue(func() *imageReencodePool {
	limit := common.GetEnvOrDefault("IMAGE_REENCODE_CONCURRENCY", 0)
	if limit <= 0 {
		limit = runtime.GOMAXPROCS(0)
	}
	return &imageReencodePool{slots: semaphore.NewWeighted(int64(limit)), encode: reencodeMedia}
})

// inlineMedia is one inline media string of a JSON body: a base64 data URL,
// or the data of a Claude base64 source, a Gemini inline data part or a chat
// input_audio part, whose mime type or audio format is a sibling member.
type inlineMedia struct {
	// path is the JSON Pointer of the media string.
	path string
	// mimePath is the JSON Pointer of the sibling mime type member; empty
	// for a data URL and for input_audio.
	mimePath string
	mime     string
	// Keep the original data URL header, including any MIME parameters,
	// when normalizing the payload. A sibling data field stays bare.
	urlPrefix string
	data      string
	// filename is the sibling filename member of a chat or Responses file.
	filename string
	// raw borrows an unescaped base64 payload directly from the request body.
	raw []byte
	// audio marks input_audio data, whose format names its mime type.
	audio bool
}

func (m inlineMedia) payloadLen() int {
	if len(m.raw) > 0 {
		return len(m.raw)
	}
	return len(m.data)
}

func (m inlineMedia) payloadReader() io.Reader {
	if len(m.raw) > 0 {
		return bytes.NewReader(m.raw)
	}
	return strings.NewReader(m.data)
}

func (m inlineMedia) payloadHash() uint64 {
	if len(m.raw) > 0 {
		return maphash.Bytes(mediaSeed, m.raw)
	}
	return maphash.String(mediaSeed, m.data)
}

func (m inlineMedia) payloadString() string {
	if len(m.raw) > 0 {
		return string(m.raw)
	}
	return m.data
}

func (m inlineMedia) decodeBase64() ([]byte, error) {
	if len(m.raw) > 0 {
		decoded := make([]byte, base64.StdEncoding.DecodedLen(len(m.raw)))
		n, err := base64.StdEncoding.Decode(decoded, m.raw)
		if err != nil {
			return nil, err
		}
		return decoded[:n], nil
	}
	return base64.StdEncoding.DecodeString(m.data)
}

// size is the decoded byte length of the payload.
func (m inlineMedia) size() int {
	n := m.payloadLen()
	if n == 0 {
		return 0
	}
	var pad int
	if len(m.raw) > 0 {
		pad = bytes.Count(m.raw[max(0, len(m.raw)-2):], []byte("="))
	} else {
		pad = strings.Count(m.data[max(0, len(m.data)-2):], "=")
	}
	return n*3/4 - pad
}

// dimensions reads the pixel size of an image from its header; zero when the
// media is not an image the host decodes.
func (m inlineMedia) dimensions() (int, int) {
	if !strings.HasPrefix(m.mime, "image/") {
		return 0, 0
	}
	config, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, m.payloadReader()))
	if err != nil {
		return 0, 0
	}
	return config.Width, config.Height
}

const maxMediaScanDepth = 10000

// scanMedia finds the inline media of a JSON body in a single O(N) pass and
// returns the body with each media string replaced by "[media:N]", the view a
// stage hook reads. Total time is O(N + P), where P is the combined byte length
// of materialized JSON Pointers for emitted media. Unescaped payloads borrow
// slices directly from body without copying.
func scanMedia(body []byte) ([]byte, []inlineMedia) {
	if !bytes.Contains(body, []byte("base64")) && !bytes.Contains(body, []byte("nlineData")) && !bytes.Contains(body, []byte("nline_data")) && !bytes.Contains(body, []byte("input_audio")) && !bytes.Contains(body, []byte(`\u`)) {
		return body, nil
	}
	scanner := mediaScanner{body: body}
	scanner.skipWS()
	if !scanner.scanValue(mediaParentNone, 0) {
		return body, nil
	}
	scanner.skipWS()
	if scanner.pos != len(body) || len(scanner.media) == 0 {
		return body, nil
	}
	return scanner.buildView()
}

type mediaParentKind uint8

const (
	mediaParentNone mediaParentKind = iota
	mediaParentInlineData
	mediaParentInputAudio
)

func parentKindForBytes(name []byte) mediaParentKind {
	switch string(name) {
	case "inlineData", "inline_data":
		return mediaParentInlineData
	case "input_audio":
		return mediaParentInputAudio
	default:
		return mediaParentNone
	}
}

func parentKindForString(name string) mediaParentKind {
	switch name {
	case "inlineData", "inline_data":
		return mediaParentInlineData
	case "input_audio":
		return mediaParentInputAudio
	default:
		return mediaParentNone
	}
}

type scanPathSeg struct {
	keyRaw []byte
	keyEsc string
	index  int
	isKey  bool
}

type metaSlot struct {
	seen  bool
	isStr bool
	val   string
}

type objectMediaMeta struct {
	typ       metaSlot
	mediaType metaSlot
	mimeType  metaSlot
	mimeSnake metaSlot
	format    metaSlot
}

func (m *objectMediaMeta) slotFor(name string) *metaSlot {
	switch name {
	case "type":
		return &m.typ
	case "media_type":
		return &m.mediaType
	case "mimeType":
		return &m.mimeType
	case "mime_type":
		return &m.mimeSnake
	case "format":
		return &m.format
	default:
		return nil
	}
}

func (m *objectMediaMeta) slotForBytes(name []byte) *metaSlot {
	switch string(name) {
	case "type":
		return &m.typ
	case "media_type":
		return &m.mediaType
	case "mimeType":
		return &m.mimeType
	case "mime_type":
		return &m.mimeSnake
	case "format":
		return &m.format
	default:
		return nil
	}
}

func (m *objectMediaMeta) resolve(parent mediaParentKind) (mimeMember, mimeVal string) {
	if m.typ.isStr && m.typ.val == "base64" && m.mediaType.isStr {
		return "media_type", m.mediaType.val
	}
	if parent == mediaParentInlineData {
		if m.mimeSnake.isStr {
			return "mime_type", m.mimeSnake.val
		}
		if m.mimeType.isStr {
			return "mimeType", m.mimeType.val
		}
	}
	if parent == mediaParentInputAudio && m.format.isStr {
		return "format", m.format.val
	}
	return "", ""
}

type mediaSlot struct {
	start    int
	end      int
	mediaIdx int // -1 until activated; otherwise index into mediaScanner.media
	vEscaped bool
}

type mediaScanner struct {
	body     []byte
	pos      int
	pathBuf  [16]scanPathSeg
	pathLen  int
	pathMore []scanPathSeg
	slots    []mediaSlot
	media    []inlineMedia
}

func (s *mediaScanner) pushPath(seg scanPathSeg) {
	if s.pathLen < len(s.pathBuf) {
		s.pathBuf[s.pathLen] = seg
	} else {
		s.pathMore = append(s.pathMore, seg)
	}
	s.pathLen++
}

func (s *mediaScanner) popPath(prevLen int) {
	if s.pathLen > len(s.pathBuf) {
		s.pathMore = s.pathMore[:max(0, prevLen-len(s.pathBuf))]
	}
	s.pathLen = prevLen
}

func (s *mediaScanner) buildPointer() string {
	if s.pathLen == 0 {
		return ""
	}
	var b strings.Builder
	writeSeg := func(seg scanPathSeg) {
		b.WriteByte('/')
		if seg.isKey {
			if len(seg.keyRaw) > 0 {
				writeEscapedPointer(&b, seg.keyRaw)
			} else {
				b.WriteString(escapePointer(seg.keyEsc))
			}
		} else {
			b.WriteString(strconv.Itoa(seg.index))
		}
	}
	nBuf := min(s.pathLen, len(s.pathBuf))
	for i := range nBuf {
		writeSeg(s.pathBuf[i])
	}
	for _, seg := range s.pathMore {
		writeSeg(seg)
	}
	return b.String()
}

func writeEscapedPointer(b *strings.Builder, raw []byte) {
	if bytes.IndexAny(raw, "~/") < 0 {
		b.Write(raw)
		return
	}
	for _, c := range raw {
		switch c {
		case '~':
			b.WriteString("~0")
		case '/':
			b.WriteString("~1")
		default:
			b.WriteByte(c)
		}
	}
}

func (s *mediaScanner) skipWS() {
	for s.pos < len(s.body) {
		switch s.body[s.pos] {
		case ' ', '\t', '\r', '\n':
			s.pos++
		default:
			return
		}
	}
}

func hasControlByte(b []byte) bool {
	i := 0
	for ; i+8 <= len(b); i += 8 {
		w := binary.LittleEndian.Uint64(b[i:])
		if ((w - 0x2020202020202020) & ^w & 0x8080808080808080) != 0 {
			return true
		}
	}
	for ; i < len(b); i++ {
		if b[i] < 0x20 {
			return true
		}
	}
	return false
}

func (s *mediaScanner) scanString(start int) (end int, hasEscape bool, ok bool) {
	if start >= len(s.body) || s.body[start] != '"' {
		return 0, false, false
	}
	i := start + 1
	q := -1
	for i < len(s.body) {
		if q < i {
			rel := bytes.IndexByte(s.body[i:], '"')
			if rel < 0 {
				return 0, hasEscape, false
			}
			q = i + rel
		}
		b := bytes.IndexByte(s.body[i:q], '\\')
		if b < 0 {
			if hasControlByte(s.body[i:q]) {
				return 0, hasEscape, false
			}
			return q + 1, hasEscape, true
		}
		if hasControlByte(s.body[i : i+b]) {
			return 0, hasEscape, false
		}
		hasEscape = true
		i += b + 1
		if i >= len(s.body) {
			return 0, true, false
		}
		switch s.body[i] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i++
		case 'u':
			if i+4 >= len(s.body) {
				return 0, true, false
			}
			for j := 1; j <= 4; j++ {
				if !isJSONHex(s.body[i+j]) {
					return 0, true, false
				}
			}
			i += 5
		default:
			return 0, true, false
		}
	}
	return 0, hasEscape, false
}

func isJSONHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func (s *mediaScanner) decodeString(start, end int, escaped bool) (string, bool) {
	if !escaped {
		return string(s.body[start+1 : end-1]), true
	}
	var text string
	if err := common.Unmarshal(s.body[start:end], &text); err != nil {
		return "", false
	}
	return text, true
}

func (s *mediaScanner) scanValue(parent mediaParentKind, depth int) bool {
	if s.pos >= len(s.body) {
		return false
	}
	switch s.body[s.pos] {
	case '{':
		return s.scanObject(parent, depth)
	case '[':
		return s.scanArray(depth)
	case '"':
		vStart := s.pos
		vEnd, vEscaped, ok := s.scanString(vStart)
		if !ok {
			return false
		}
		s.pos = vEnd
		_, ok = s.recordStringValue(vStart, vEnd, vEscaped)
		return ok
	default:
		end, ok := s.scanPrimitive(s.pos)
		if !ok {
			return false
		}
		s.pos = end
		return true
	}
}

func (s *mediaScanner) scanObject(parent mediaParentKind, depth int) bool {
	if depth >= maxMediaScanDepth {
		return false
	}
	depth++
	s.pos++
	s.skipWS()
	if s.pos >= len(s.body) {
		return false
	}
	if s.body[s.pos] == '}' {
		s.pos++
		return true
	}
	var meta objectMediaMeta
	var pendingBuf [1]int
	pending := pendingBuf[:0]
	var directMediaBuf [2]int
	directMedia := directMediaBuf[:0]
	objDepth := s.pathLen
	filename := ""
	for {
		s.skipWS()
		kStart := s.pos
		kEnd, kEscaped, ok := s.scanString(kStart)
		if !ok {
			return false
		}
		s.pos = kEnd
		s.skipWS()
		if s.pos >= len(s.body) || s.body[s.pos] != ':' {
			return false
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.body) {
			return false
		}
		var (
			isData      bool
			isFilename  bool
			slot        *metaSlot
			childParent mediaParentKind
			seg         scanPathSeg
		)
		if !kEscaped {
			rawKey := s.body[kStart+1 : kEnd-1]
			isData = string(rawKey) == "data"
			isFilename = string(rawKey) == "filename"
			slot = meta.slotForBytes(rawKey)
			childParent = parentKindForBytes(rawKey)
			seg = scanPathSeg{keyRaw: rawKey, isKey: true}
		} else {
			escKey, ok := s.decodeString(kStart, kEnd, true)
			if !ok {
				return false
			}
			isData = escKey == "data"
			isFilename = escKey == "filename"
			slot = meta.slotFor(escKey)
			childParent = parentKindForString(escKey)
			seg = scanPathSeg{keyEsc: escKey, isKey: true}
		}
		s.pushPath(seg)

		if isData && s.body[s.pos] == '"' {
			vStart := s.pos
			vEnd, vEscaped, ok := s.scanString(vStart)
			if !ok {
				return false
			}
			s.pos = vEnd
			pending = append(pending, len(s.slots))
			s.slots = append(s.slots, mediaSlot{
				start:    vStart,
				end:      vEnd,
				mediaIdx: -1,
				vEscaped: vEscaped,
			})
		} else if s.body[s.pos] == '"' {
			vStart := s.pos
			vEnd, vEscaped, ok := s.scanString(vStart)
			if !ok {
				return false
			}
			s.pos = vEnd
			if slot != nil {
				if !slot.seen {
					val, ok := s.decodeString(vStart, vEnd, vEscaped)
					if !ok {
						return false
					}
					slot.seen, slot.isStr, slot.val = true, true, val
				}
			} else if isFilename {
				val, ok := s.decodeString(vStart, vEnd, vEscaped)
				if !ok {
					return false
				}
				filename = val
			}
			idx, ok := s.recordStringValue(vStart, vEnd, vEscaped)
			if !ok {
				return false
			}
			if idx >= 0 {
				directMedia = append(directMedia, idx)
			}
		} else {
			if slot != nil && !slot.seen {
				slot.seen = true
			}
			if !s.scanValue(childParent, depth) {
				return false
			}
		}
		s.popPath(objDepth)

		s.skipWS()
		if s.pos >= len(s.body) {
			return false
		}
		if s.body[s.pos] == '}' {
			s.pos++
			if len(pending) > 0 {
				if mimeMember, mimeVal := meta.resolve(parent); mimeMember != "" {
					parentPtr := s.buildPointer()
					dataPtr := parentPtr + "/data"
					mimePath := parentPtr + "/" + mimeMember
					mime := mimeVal
					audio := false
					if mimeMember == "format" {
						mimePath, mime, audio = "", "audio/"+strings.ToLower(mimeVal), true
					}
					for _, slotIdx := range pending {
						slot := s.slots[slotIdx]
						item := inlineMedia{
							path:     dataPtr,
							mimePath: mimePath,
							mime:     mime,
							filename: filename,
							audio:    audio,
						}
						if !slot.vEscaped {
							item.raw = s.body[slot.start+1 : slot.end-1]
						} else {
							decoded, ok := s.decodeString(slot.start, slot.end, true)
							if !ok {
								return false
							}
							item.data = decoded
						}
						s.slots[slotIdx].mediaIdx = len(s.media)
						s.media = append(s.media, item)
					}
				} else {
					var dataPtr string
					for _, slotIdx := range pending {
						slot := s.slots[slotIdx]
						item, matched, ok := s.parseDataURL(slot.start, slot.end, slot.vEscaped)
						if !ok {
							return false
						}
						if !matched {
							continue
						}
						if dataPtr == "" {
							dataPtr = s.buildPointer() + "/data"
						}
						item.path = dataPtr
						item.filename = filename
						s.slots[slotIdx].mediaIdx = len(s.media)
						s.media = append(s.media, item)
					}
				}
			}
			if filename != "" {
				for _, idx := range directMedia {
					s.media[idx].filename = filename
				}
			}
			return true
		}
		if s.body[s.pos] != ',' {
			return false
		}
		s.pos++
	}
}

func (s *mediaScanner) scanArray(depth int) bool {
	if depth >= maxMediaScanDepth {
		return false
	}
	depth++
	s.pos++
	s.skipWS()
	if s.pos >= len(s.body) {
		return false
	}
	if s.body[s.pos] == ']' {
		s.pos++
		return true
	}
	arrDepth := s.pathLen
	index := 0
	for {
		s.skipWS()
		s.pushPath(scanPathSeg{index: index})
		if !s.scanValue(mediaParentNone, depth) {
			return false
		}
		s.popPath(arrDepth)
		index++
		s.skipWS()
		if s.pos >= len(s.body) {
			return false
		}
		if s.body[s.pos] == ']' {
			s.pos++
			return true
		}
		if s.body[s.pos] != ',' {
			return false
		}
		s.pos++
	}
}

func (s *mediaScanner) parseDataURL(vStart, vEnd int, vEscaped bool) (inlineMedia, bool, bool) {
	inner := s.body[vStart+1 : vEnd-1]
	if !vEscaped {
		if bytes.HasPrefix(inner, []byte("data:")) {
			if comma := bytes.IndexByte(inner, ','); comma >= 0 && bytes.HasSuffix(inner[:comma], []byte(";base64")) {
				rest := bytes.TrimPrefix(inner[:comma], []byte("data:"))
				mime := rest
				if semi := bytes.IndexByte(rest, ';'); semi >= 0 {
					mime = rest[:semi]
				}
				return inlineMedia{
					mime:      string(mime),
					urlPrefix: string(inner[:comma+1]),
					raw:       inner[comma+1:],
				}, true, true
			}
		}
		return inlineMedia{}, false, true
	}
	if len(inner) >= len("data:;base64,") && (inner[0] == 'd' || inner[0] == '\\') {
		text, ok := s.decodeString(vStart, vEnd, true)
		if !ok {
			return inlineMedia{}, false, false
		}
		if header, data, found := strings.Cut(text, ","); found && strings.HasPrefix(header, "data:") && strings.HasSuffix(header, ";base64") {
			mime, _, _ := strings.Cut(strings.TrimPrefix(header, "data:"), ";")
			return inlineMedia{
				mime:      mime,
				urlPrefix: text[:len(header)+1],
				data:      data,
			}, true, true
		}
	}
	return inlineMedia{}, false, true
}

func (s *mediaScanner) recordStringValue(vStart, vEnd int, vEscaped bool) (int, bool) {
	item, matched, ok := s.parseDataURL(vStart, vEnd, vEscaped)
	if !ok || !matched {
		return -1, ok
	}
	item.path = s.buildPointer()
	idx := len(s.media)
	s.slots = append(s.slots, mediaSlot{
		start:    vStart,
		end:      vEnd,
		mediaIdx: idx,
		vEscaped: vEscaped,
	})
	s.media = append(s.media, item)
	return idx, true
}

func decimalLen(n int) int {
	l := 1
	for n >= 10 {
		n /= 10
		l++
	}
	return l
}

func (s *mediaScanner) buildView() ([]byte, []inlineMedia) {
	viewLen := len(s.body)
	seq := 0
	inOrder := true
	for _, slot := range s.slots {
		if slot.mediaIdx < 0 {
			continue
		}
		if slot.mediaIdx != seq {
			inOrder = false
		}
		viewLen += 10 + decimalLen(seq) - (slot.end - slot.start)
		seq++
	}
	view := make([]byte, 0, viewLen)
	var ordered []inlineMedia
	if !inOrder {
		ordered = make([]inlineMedia, 0, seq)
	}
	cursor := 0
	seq = 0
	for _, slot := range s.slots {
		if slot.mediaIdx < 0 {
			continue
		}
		view = append(view, s.body[cursor:slot.start]...)
		view = append(view, `"[media:`...)
		view = strconv.AppendInt(view, int64(seq), 10)
		view = append(view, `]"`...)
		cursor = slot.end
		if !inOrder {
			ordered = append(ordered, s.media[slot.mediaIdx])
		}
		seq++
	}
	view = append(view, s.body[cursor:]...)
	if inOrder {
		return view, s.media
	}
	return view, ordered
}

func (s *mediaScanner) scanPrimitive(pos int) (int, bool) {
	if pos >= len(s.body) {
		return 0, false
	}
	switch s.body[pos] {
	case 't':
		if bytes.HasPrefix(s.body[pos:], []byte("true")) {
			return pos + 4, true
		}
		return 0, false
	case 'f':
		if bytes.HasPrefix(s.body[pos:], []byte("false")) {
			return pos + 5, true
		}
		return 0, false
	case 'n':
		if bytes.HasPrefix(s.body[pos:], []byte("null")) {
			return pos + 4, true
		}
		return 0, false
	}
	// JSON number grammar.
	i := pos
	if s.body[i] == '-' {
		i++
		if i >= len(s.body) {
			return 0, false
		}
	}
	if s.body[i] == '0' {
		i++
	} else if '1' <= s.body[i] && s.body[i] <= '9' {
		for i < len(s.body) && '0' <= s.body[i] && s.body[i] <= '9' {
			i++
		}
	} else {
		return 0, false
	}
	if i < len(s.body) && s.body[i] == '.' {
		i++
		if i >= len(s.body) || s.body[i] < '0' || s.body[i] > '9' {
			return 0, false
		}
		for i < len(s.body) && '0' <= s.body[i] && s.body[i] <= '9' {
			i++
		}
	}
	if i < len(s.body) && (s.body[i] == 'e' || s.body[i] == 'E') {
		i++
		if i < len(s.body) && (s.body[i] == '+' || s.body[i] == '-') {
			i++
		}
		if i >= len(s.body) || s.body[i] < '0' || s.body[i] > '9' {
			return 0, false
		}
		for i < len(s.body) && '0' <= s.body[i] && s.body[i] <= '9' {
			i++
		}
	}
	return i, true
}

func escapePointer(token string) string {
	return strings.ReplaceAll(strings.ReplaceAll(token, "~", "~0"), "/", "~1")
}

type mediaReencodeResult struct {
	ops    []requestpatch.Operation
	change *relaycommon.RequestPluginMediaChange
	err    error
}

// reencode returns one result per effect, in the order the plugin supplied.
// Each request waits for only its next image so other requests can take a turn.
func (p *imageReencodePool) reencode(ctx context.Context, media []inlineMedia, effects []requestpatch.Effect) []mediaReencodeResult {
	results := make([]mediaReencodeResult, len(effects))
	admission, stop := context.WithCancel(ctx)
	defer stop()
	var workers sync.WaitGroup
	for i, effect := range effects {
		item := media[effect.Media]
		if item.size() > maxReencodeBytes {
			continue
		}
		if err := p.slots.Acquire(admission, 1); err != nil {
			results[i].err = err
			break
		}
		result := &results[i]
		encode := func() {
			defer func() {
				if recover() != nil {
					result.err = fmt.Errorf("media %s cannot be encoded", item.path)
				}
				if result.err != nil {
					// Stop admitting work. Earlier images finish so their errors
					// are still reported in effect order.
					stop()
				}
				p.slots.Release(1)
			}()
			result.ops, result.change, result.err = p.encode(ctx, item, effect)
		}
		if i == len(effects)-1 {
			encode()
		} else {
			workers.Go(encode)
		}
	}
	workers.Wait()
	return results
}

// reencodeMedia decodes an inline image and encodes it again as a
// media.reencode effect asks. It returns the json.patch operations that
// replace the media string and its mime type, and the change for the public
// record. Force relaxes only the smaller-output rule.
func reencodeMedia(ctx context.Context, item inlineMedia, effect requestpatch.Effect) ([]requestpatch.Operation, *relaycommon.RequestPluginMediaChange, error) {
	raw, err := item.decodeBase64()
	if err != nil {
		return nil, nil, fmt.Errorf("media %s is not valid base64", item.path)
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, fmt.Errorf("media %s is not a jpeg, png, gif or webp image", item.path)
	}
	if int64(config.Width)*int64(config.Height) > maxReencodePixels || format == "gif" && gifAnimated(raw) {
		return nil, nil, nil
	}
	// With a VP8X chunk the size read above is the canvas the chunk declares,
	// while the decoder decodes the frame at its own size: the two must agree
	// for the pixel bound to hold.
	if format == "webp" {
		if width, height, err := webpFrameSize(raw); err != nil || width != config.Width || height != config.Height {
			return nil, nil, fmt.Errorf("media %s cannot be decoded", item.path)
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, fmt.Errorf("media %s cannot be decoded", item.path)
	}
	bounds := img.Bounds()
	if longest := max(bounds.Dx(), bounds.Dy()); effect.MaxSide > 0 && longest > effect.MaxSide {
		width := max(1, bounds.Dx()*effect.MaxSide/longest)
		height := max(1, bounds.Dy()*effect.MaxSide/longest)
		scaled := image.NewNRGBA(image.Rect(0, 0, width, height))
		draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, bounds, draw.Src, nil)
		img = scaled
	}
	opaque, known := img.(interface{ Opaque() bool })
	transparent := !known || !opaque.Opaque()
	target := effect.Format
	if target == "auto" {
		target = "jpeg"
		if transparent {
			target = "png"
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	var encoded bytes.Buffer
	switch target {
	case "jpeg":
		if transparent {
			canvas := image.NewRGBA(img.Bounds())
			draw.Draw(canvas, canvas.Bounds(), image.White, image.Point{}, draw.Src)
			draw.Draw(canvas, canvas.Bounds(), img, img.Bounds().Min, draw.Over)
			img = canvas
		}
		quality := effect.Quality
		if quality == 0 {
			quality = jpeg.DefaultQuality
		}
		err = jpeg.Encode(&encoded, img, &jpeg.Options{Quality: quality})
	case "png":
		err = png.Encode(&encoded, img)
	case "webp":
		err = webp.Encode(&encoded, img)
	default:
		return nil, nil, fmt.Errorf("format %q is not supported", effect.Format)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("media %s cannot be encoded as %s", item.path, target)
	}
	if !effect.Force && encoded.Len() >= len(raw) {
		return nil, nil, nil
	}
	if encoded.Len() > maxReencodeBytes || int64(base64.StdEncoding.EncodedLen(encoded.Len())) > requestpatch.MaxBodyBytes() {
		return nil, nil, fmt.Errorf("encoded media %s exceeds the size limit: %w", item.path, common.ErrRequestBodyTooLarge)
	}

	mime := "image/" + target
	payload := base64.StdEncoding.EncodeToString(encoded.Bytes())
	if item.mimePath == "" {
		payload = "data:" + mime + ";base64," + payload
	}
	value, err := common.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	ops := []requestpatch.Operation{{Op: "replace", Path: item.path, Value: value}}
	if item.mimePath != "" {
		mimeValue, err := common.Marshal(mime)
		if err != nil {
			return nil, nil, err
		}
		ops = append(ops, requestpatch.Operation{Op: "replace", Path: item.mimePath, Value: mimeValue})
	}
	return ops, &relaycommon.RequestPluginMediaChange{
		From:     relaycommon.RequestPluginMediaForm{Mime: item.mime, Bytes: len(raw)},
		To:       relaycommon.RequestPluginMediaForm{Mime: mime, Bytes: encoded.Len()},
		Lossless: target != "jpeg",
	}, nil
}

// webpFrameSize reads the size of a WebP image's frame from the header of
// its first VP8 or VP8L chunk.
func webpFrameSize(data []byte) (int, int, error) {
	_, chunks, err := riff.NewReader(bytes.NewReader(data))
	if err != nil {
		return 0, 0, err
	}
	for {
		id, length, chunk, err := chunks.Next()
		if err != nil {
			return 0, 0, err
		}
		switch id {
		case riff.FourCC{'V', 'P', '8', ' '}:
			decoder := vp8.NewDecoder()
			decoder.Init(chunk, int(length))
			header, err := decoder.DecodeFrameHeader()
			return header.Width, header.Height, err
		case riff.FourCC{'V', 'P', '8', 'L'}:
			config, err := vp8l.DecodeConfig(chunk)
			return config.Width, config.Height, err
		}
	}
}

// gifAnimated reports a GIF with more than one image. It walks the block
// structure without decoding any pixels.
func gifAnimated(data []byte) bool {
	if len(data) < 13 {
		return false
	}
	position := 13
	if data[10]&0x80 != 0 {
		position += 3 << (data[10]&7 + 1)
	}
	frames := 0
	for position < len(data) {
		switch data[position] {
		case 0x21: // extension: introducer and label, then data sub-blocks
			position += 2
		case 0x2C: // image descriptor
			if frames++; frames > 1 {
				return true
			}
			if position+10 > len(data) {
				return false
			}
			flags := data[position+9]
			position += 10
			if flags&0x80 != 0 {
				position += 3 << (flags&7 + 1)
			}
			position++ // LZW minimum code size
		default: // trailer
			return false
		}
		for position < len(data) && data[position] != 0 {
			position += int(data[position]) + 1
		}
		position++
	}
	return false
}
