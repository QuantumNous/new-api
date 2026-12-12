package gemini

import "strings"

const (
	markdownImageDataMarker = "](data:"
	maxMarkdownDataHeader   = 128
)

// MarkdownBase64ImageSpan describes a validated inline Markdown base64 image
// (`![alt](data:image/...;base64,...)`) inside a text block.
type MarkdownBase64ImageSpan struct {
	Start    int
	End      int
	MimeType string
	Data     string
}

// FindMarkdownBase64Images scans text in linear time for valid inline Markdown
// base64 images:
//  1. Anchors on "](data:" and scans backward on the same line for an unescaped
//     "![" without nested '[' or ']', preventing cross-line or cross-image matches.
//  2. Skips candidates whose image delimiters sit inside closed fenced code
//     blocks (``` / ~~~) or same-line closed inline code spans (`...`), while
//     allowing inline code inside the alt description itself.
//  3. Requires a "<mime>[;param...];base64," header with a Gemini-supported
//     image/* MIME type (normalizing image/jpg to image/jpeg).
//  4. Validates non-empty standard Base64 payload closed immediately by ')'
//     with zero heap allocations.
//
// Candidates that fail any check remain ordinary Markdown text rather than
// aborting request conversion or emitting invalid inlineData.
func FindMarkdownBase64Images(text string) []MarkdownBase64ImageSpan {
	firstMarker := strings.Index(text, markdownImageDataMarker)
	if firstMarker == -1 {
		return nil
	}

	codeRanges := markdownCodeRanges(text)
	codeIdx := 0
	isPosInCodeRange := func(pos int) bool {
		for codeIdx < len(codeRanges) && codeRanges[codeIdx][1] <= pos {
			codeIdx++
		}
		return codeIdx < len(codeRanges) && codeRanges[codeIdx][0] <= pos
	}

	var spans []MarkdownBase64ImageSpan
	emitOffset := 0
	scanOffset := firstMarker

	for scanOffset < len(text) {
		rel := strings.Index(text[scanOffset:], markdownImageDataMarker)
		if rel == -1 {
			break
		}
		bracketIdx := scanOffset + rel
		headerStart := bracketIdx + len(markdownImageDataMarker)
		if isBackslashEscaped(text, 0, bracketIdx) {
			scanOffset = headerStart
			continue
		}

		startIdx := -1
		for i := bracketIdx - 1; i > emitOffset; i-- {
			ch := text[i]
			if ch == '\n' || ch == '\r' || ch == ']' {
				break
			}
			if ch == '[' {
				if text[i-1] == '!' && !isBackslashEscaped(text, 0, i-1) {
					startIdx = i - 1
				}
				break
			}
		}
		if startIdx == -1 {
			scanOffset = headerStart
			continue
		}

		headerWindow := text[headerStart:]
		if len(headerWindow) > maxMarkdownDataHeader {
			headerWindow = headerWindow[:maxMarkdownDataHeader]
		}
		commaRel := strings.IndexByte(headerWindow, ',')
		if commaRel <= 0 {
			scanOffset = headerStart
			continue
		}
		mimeType, headerOK := parseMarkdownImageDataHeader(headerWindow[:commaRel])
		if !headerOK {
			scanOffset = headerStart
			continue
		}

		b64Start := headerStart + commaRel + 1
		j := b64Start
		for j < len(text) && isStdBase64Byte(text[j]) {
			j++
		}
		if j == b64Start || j >= len(text) || text[j] != ')' {
			scanOffset = j
			continue
		}
		b64Data := text[b64Start:j]
		if !isValidStdBase64Payload(b64Data) {
			scanOffset = j + 1
			continue
		}

		endIdx := j + 1
		if isPosInCodeRange(startIdx) || isPosInCodeRange(bracketIdx) {
			scanOffset = endIdx
			continue
		}

		spans = append(spans, MarkdownBase64ImageSpan{
			Start:    startIdx,
			End:      endIdx,
			MimeType: mimeType,
			Data:     b64Data,
		})
		emitOffset = endIdx
		scanOffset = endIdx
	}

	return spans
}

func isBackslashEscaped(s string, floor, pos int) bool {
	backslashes := 0
	for k := pos - 1; k >= floor && s[k] == '\\'; k-- {
		backslashes++
	}
	return backslashes%2 == 1
}

func parseMarkdownImageDataHeader(header string) (string, bool) {
	const b64Tag = ";base64"
	if len(header) <= len(b64Tag) {
		return "", false
	}
	for i := 0; i < len(header); i++ {
		c := header[i]
		if c <= ' ' || c >= 0x7f || c == '(' || c == ')' {
			return "", false
		}
	}
	if !strings.EqualFold(header[len(header)-len(b64Tag):], b64Tag) {
		return "", false
	}
	mediaPart := header[:len(header)-len(b64Tag)]
	if semi := strings.IndexByte(mediaPart, ';'); semi >= 0 {
		mediaPart = mediaPart[:semi]
	}
	normMime := strings.ToLower(mediaPart)
	if !strings.HasPrefix(normMime, "image/") || !IsSupportedMimeType(normMime) {
		return "", false
	}
	if normMime == "image/jpg" {
		normMime = "image/jpeg"
	}
	return normMime, true
}

func isStdBase64Byte(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '+' || c == '/' || c == '='
}

func isValidStdBase64Payload(s string) bool {
	n := len(s)
	if n == 0 {
		return false
	}
	eqIdx := strings.IndexByte(s, '=')
	if eqIdx == -1 {
		return n%4 != 1
	}
	if n%4 != 0 {
		return false
	}
	if eqIdx == n-1 {
		return true
	}
	return eqIdx == n-2 && s[n-1] == '='
}

func markdownCodeRanges(text string) [][2]int {
	if strings.IndexByte(text, '`') == -1 && strings.IndexByte(text, '~') == -1 {
		return nil
	}

	var fenced [][2]int
	inFence := false
	var openChar byte
	openLen := 0
	openStart := 0

	lineStart := 0
	for lineStart < len(text) {
		lineEnd := len(text)
		contentEnd := len(text)
		if nl := strings.IndexByte(text[lineStart:], '\n'); nl >= 0 {
			contentEnd = lineStart + nl
			lineEnd = contentEnd + 1
		}
		if contentEnd > lineStart && text[contentEnd-1] == '\r' {
			contentEnd--
		}
		line := text[lineStart:contentEnd]
		trimmed := strings.TrimLeft(line, " \t")
		if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			ch := trimmed[0]
			run := 0
			for run < len(trimmed) && trimmed[run] == ch {
				run++
			}
			rest := trimmed[run:]
			if !inFence {
				if run >= 3 && (ch != '`' || strings.IndexByte(rest, '`') == -1) {
					inFence = true
					openChar = ch
					openLen = run
					openStart = lineStart
				}
			} else if ch == openChar && run >= openLen && strings.TrimLeft(rest, " \t") == "" {
				fenced = append(fenced, [2]int{openStart, lineEnd})
				inFence = false
			}
		}
		lineStart = lineEnd
	}

	var ranges [][2]int
	segStart := 0
	for _, fr := range fenced {
		if fr[0] > segStart {
			ranges = appendInlineCodeRanges(ranges, text, segStart, fr[0])
		}
		ranges = append(ranges, fr)
		segStart = fr[1]
	}
	if segStart < len(text) {
		ranges = appendInlineCodeRanges(ranges, text, segStart, len(text))
	}
	return ranges
}

func appendInlineCodeRanges(ranges [][2]int, text string, segStart, segEnd int) [][2]int {
	if strings.IndexByte(text[segStart:segEnd], '`') == -1 {
		return ranges
	}
	lineStart := segStart
	for lineStart < segEnd {
		lineEnd := segEnd
		contentEnd := segEnd
		if nl := strings.IndexByte(text[lineStart:segEnd], '\n'); nl >= 0 {
			contentEnd = lineStart + nl
			lineEnd = contentEnd + 1
		}
		if contentEnd > lineStart && text[contentEnd-1] == '\r' {
			contentEnd--
		}
		ranges = appendLineInlineCodeRanges(ranges, text, lineStart, contentEnd)
		lineStart = lineEnd
	}
	return ranges
}

type backtickRun struct {
	pos     int
	len     int
	escaped bool
}

// appendLineInlineCodeRanges indexes all maximal contiguous backtick runs on a
// single line once and locates equal-length closers via per-length cursors so
// lines with many distinct unmatched backtick lengths still run in O(line len).
func appendLineInlineCodeRanges(ranges [][2]int, text string, lStart, lEnd int) [][2]int {
	firstTick := strings.IndexByte(text[lStart:lEnd], '`')
	if firstTick == -1 {
		return ranges
	}

	var runs []backtickRun
	closersByLen := make(map[int][]int)

	p := lStart + firstTick
	for p < lEnd {
		if text[p] != '`' {
			rel := strings.IndexByte(text[p:lEnd], '`')
			if rel == -1 {
				break
			}
			p += rel
		}
		runLen := 0
		for p+runLen < lEnd && text[p+runLen] == '`' {
			runLen++
		}
		idx := len(runs)
		runs = append(runs, backtickRun{
			pos:     p,
			len:     runLen,
			escaped: isBackslashEscaped(text, lStart, p),
		})
		closersByLen[runLen] = append(closersByLen[runLen], idx)
		p += runLen
	}

	for i := 0; i < len(runs); {
		r := runs[i]
		openPos := r.pos
		openLen := r.len
		if r.escaped {
			if r.len == 1 {
				i++
				continue
			}
			openPos = r.pos + 1
			openLen = r.len - 1
		}

		candidates := closersByLen[openLen]
		for len(candidates) > 0 && candidates[0] <= i {
			candidates = candidates[1:]
		}
		closersByLen[openLen] = candidates
		if len(candidates) == 0 {
			i++
			continue
		}

		closerIdx := candidates[0]
		closer := runs[closerIdx]
		ranges = append(ranges, [2]int{openPos, closer.pos + closer.len})
		i = closerIdx + 1
	}

	return ranges
}
