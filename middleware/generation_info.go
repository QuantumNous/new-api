package middleware

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// responseIdScanLimit bounds how many response bytes are searched for the id.
const responseIdScanLimit = 64 << 10

// costBodyLimit bounds a non-stream body held back to add its cost; a larger body goes out unchanged.
const costBodyLimit = 16 << 20

// IncludeCostHeader asks for the cost of the request inside the response: usage.cost (response.usage.cost
// for the Responses API) in USD, in the JSON body or in the final usage event of a stream.
const IncludeCostHeader = "X-Include-Cost"

// responseIdPaths are where each format puts the id of the generated response, in priority order:
// chat completions, Claude messages and Responses bodies ("id"), Gemini ("responseId"), the Claude
// message_start event ("message.id") and Responses stream events ("response.id").
var responseIdPaths = []string{"id", "responseId", "message.id", "response.id"}

// GenerationInfo keeps the id the client receives in the response body under common.ResponseIdKey, so the
// consume log records it and GET /v1/generation can find the request by it. With "X-Include-Cost: true"
// it also holds back the part of the response that carries usage until the request is settled, and adds
// the charged cost there.
func GenerationInfo() gin.HandlerFunc {
	return func(c *gin.Context) {
		w := &generationWriter{ResponseWriter: c.Writer, c: c}
		switch strings.ToLower(c.GetHeader(IncludeCostHeader)) {
		case "1", "true", "yes":
			w.withCost = true
		}
		c.Writer = w
		c.Next()
		if w.withCost {
			w.finishWithCost()
		}
	}
}

type generationWriter struct {
	gin.ResponseWriter
	c        *gin.Context
	withCost bool
	started  bool
	sse      bool
	idDone   bool
	scanned  int
	idBody   []byte // JSON body so far, for the id
	tail     []byte // unterminated SSE line (id scan) or event (cost mode)
	held     []byte // response bytes held back for the cost
	holding  bool
	choices  map[int64]bool // OpenAI stream: choice index -> finished
}

func (w *generationWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *generationWriter) Write(data []byte) (int, error) {
	if !w.started {
		w.start(data)
	}
	if !w.idDone {
		w.scanId(data)
	}
	if !w.withCost {
		return w.ResponseWriter.Write(data)
	}
	if !w.sse {
		if len(w.held)+len(data) > costBodyLimit {
			// too big to hold: send what we have and stop adding the cost
			w.withCost = false
			if err := w.releaseHeld(); err != nil {
				return 0, err
			}
			return w.ResponseWriter.Write(data)
		}
		w.held = append(w.held, data...)
		return len(data), nil
	}
	return len(data), w.writeEvents(data)
}

func (w *generationWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

// Flush is held off while the cost part of the response waits, so the headers stay open for it.
func (w *generationWriter) Flush() {
	if w.withCost && (!w.sse || w.holding) {
		return
	}
	w.ResponseWriter.Flush()
}

func (w *generationWriter) start(data []byte) {
	w.started = true
	if w.ResponseWriter.Status() >= http.StatusBadRequest {
		w.idDone, w.withCost = true, false
		return
	}
	contentType := strings.ToLower(w.Header().Get("Content-Type"))
	first := bytes.TrimLeft(data, " \t\r\n")
	switch {
	case strings.HasPrefix(contentType, "text/event-stream"):
		w.sse = true
	case contentType != "" && !strings.Contains(contentType, "json") && !strings.HasPrefix(contentType, "text/"):
		// audio and other binary bodies carry neither an id nor usage
		w.idDone, w.withCost = true, false
	default:
		w.sse = len(first) == 0 || first[0] != '{'
	}
}

// writeEvents passes complete SSE events through until the one that carries the final usage; from there
// on everything is held until the request is settled.
func (w *generationWriter) writeEvents(data []byte) error {
	if w.holding {
		w.held = append(w.held, data...)
		return nil
	}
	buf := append(w.tail, data...)
	w.tail = nil
	for len(buf) > 0 {
		end := bytes.Index(buf, []byte("\n\n"))
		sep := 2
		if crlf := bytes.Index(buf, []byte("\r\n\r\n")); crlf >= 0 && (end < 0 || crlf < end) {
			end, sep = crlf, 4
		}
		if end < 0 {
			w.tail = append([]byte(nil), buf...)
			return nil
		}
		event := buf[:end+sep]
		if w.startsFinalUsage(eventData(event)) {
			w.holding = true
			w.held = append(w.held, buf...)
			return nil
		}
		if _, err := w.ResponseWriter.Write(event); err != nil {
			return err
		}
		buf = buf[end+sep:]
	}
	return nil
}

// finishWithCost adds the settled cost to the held usage and sends what was held back.
func (w *generationWriter) finishWithCost() {
	held := append(w.held, w.tail...)
	w.held, w.tail = held, nil
	if common.GetContextKeyBool(w.c, constant.ContextKeyCostDeferred) {
		// task plugins settle the charge after completion: the submission quota is not the cost
	} else if params, ok := common.GetContextKeyType[*model.RecordConsumeLogParams](w.c, constant.ContextKeyConsumeLog); ok && params != nil && len(held) > 0 {
		cost := float64(params.Quota) / common.QuotaPerUnit
		if w.sse {
			w.held = withEventCost(held, cost)
		} else if path := bodyUsagePath(held); path != "" && !w.ResponseWriter.Written() {
			if body, err := sjson.SetBytes(held, path+".cost", cost); err == nil {
				w.held = body
				w.Header().Del("Content-Length")
			}
		}
	}
	if err := w.releaseHeld(); err == nil {
		w.ResponseWriter.Flush()
	}
}

func (w *generationWriter) releaseHeld() error {
	held := w.held
	w.held = nil
	if len(held) == 0 {
		return nil
	}
	_, err := w.ResponseWriter.Write(held)
	return err
}

// withEventCost adds the cost to the last event of held that carries the final usage.
func withEventCost(held []byte, cost float64) []byte {
	events := bytes.SplitAfter(held, []byte("\n\n"))
	for i := len(events) - 1; i >= 0; i-- {
		payload := eventData(events[i])
		path := usagePath(payload)
		if path == "" {
			continue
		}
		updated, err := sjson.SetBytes(payload, path+".cost", cost)
		if err != nil {
			return held
		}
		events[i] = bytes.Replace(events[i], payload, updated, 1)
		return bytes.Join(events, nil)
	}
	return held
}

// eventData returns the JSON of the first data line of an SSE event.
func eventData(event []byte) []byte {
	for line := range bytes.SplitSeq(event, []byte("\n")) {
		if payload, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:")); ok {
			return bytes.TrimSpace(payload)
		}
	}
	return nil
}

// usagePath returns where a stream event carries usage that the cost belongs to: Claude message_delta,
// Responses response.completed / response.incomplete, an OpenAI chunk with a usage object; "" otherwise.
func usagePath(payload []byte) string {
	if len(payload) == 0 || payload[0] != '{' {
		return ""
	}
	r := gjson.GetManyBytes(payload, "type", "usage", "response.usage")
	switch {
	case r[0].String() == "message_delta" && r[1].IsObject():
		return "usage"
	case strings.HasPrefix(r[0].String(), "response.") && r[2].IsObject():
		return "response.usage"
	case r[0].String() == "" && r[1].IsObject():
		return "usage"
	}
	return ""
}

// startsFinalUsage tells whether the event carries the final usage of the stream, so it and everything after
// it wait for the cost. An OpenAI chunk counts only once every choice seen so far has a finish_reason (or the
// chunk has no choices): providers that repeat usage on every chunk, and n>1 streams whose choices finish at
// different times, keep streaming text until the end.
func (w *generationWriter) startsFinalUsage(payload []byte) bool {
	path := usagePath(payload)
	if path == "" {
		w.trackChoices(payload)
		return false
	}
	if path == "response.usage" || gjson.GetBytes(payload, "type").String() == "message_delta" {
		return true
	}
	w.trackChoices(payload)
	choices := gjson.GetBytes(payload, "choices").Array()
	if len(choices) == 0 {
		return true
	}
	for _, done := range w.choices {
		if !done {
			return false
		}
	}
	return true
}

func (w *generationWriter) trackChoices(payload []byte) {
	if len(payload) == 0 || payload[0] != '{' {
		return
	}
	for _, choice := range gjson.GetBytes(payload, "choices").Array() {
		if w.choices == nil {
			w.choices = map[int64]bool{}
		}
		index := choice.Get("index").Int()
		w.choices[index] = w.choices[index] || choice.Get("finish_reason").String() != ""
	}
}

// bodyUsagePath returns the usage object of a JSON body: "usage" in chat completions, Claude messages and
// Responses, "usageMetadata" in native Gemini.
func bodyUsagePath(body []byte) string {
	for _, path := range []string{"usage", "usageMetadata"} {
		if gjson.GetBytes(body, path).IsObject() {
			return path
		}
	}
	return ""
}

func (w *generationWriter) scanId(data []byte) {
	room := responseIdScanLimit - w.scanned
	if len(data) > room {
		data = data[:room]
	}
	w.scanned += len(data)
	var id string
	if w.sse {
		id = w.scanIdEventLines(data)
	} else {
		id = w.scanIdJSONBody(data)
	}
	if id != "" {
		w.c.Set(common.ResponseIdKey, id)
	}
	if id != "" || w.scanned >= responseIdScanLimit {
		w.idDone, w.idBody = true, nil
	}
}

// scanIdJSONBody looks at the body received so far. A top-level id counts as soon as it has fully
// arrived; nested ids only once the whole document is there, so a later top-level id still wins.
func (w *generationWriter) scanIdJSONBody(data []byte) string {
	doc := data
	if len(w.idBody) > 0 {
		w.idBody = append(w.idBody, data...)
		doc = w.idBody
	}
	complete := gjson.ValidBytes(doc)
	for _, path := range responseIdPaths {
		if !complete && strings.Contains(path, ".") {
			break
		}
		if id := responseIdValue(gjson.GetBytes(doc, path)); id != "" {
			return id
		}
	}
	if len(w.idBody) == 0 {
		w.idBody = append(w.idBody, data...)
	}
	return ""
}

// scanIdEventLines parses the SSE data lines completed by data; the unterminated line waits for the next write.
func (w *generationWriter) scanIdEventLines(data []byte) string {
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		w.idBody = append(w.idBody, data...)
		return ""
	}
	lines := data[:end]
	if len(w.idBody) > 0 {
		lines = append(w.idBody, lines...)
	}
	w.idBody = append([]byte(nil), data[end+1:]...)
	for line := range bytes.SplitSeq(lines, []byte("\n")) {
		payload, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
		if !ok {
			continue
		}
		for _, r := range gjson.GetManyBytes(bytes.TrimSpace(payload), responseIdPaths...) {
			if id := responseIdValue(r); id != "" {
				return id
			}
		}
	}
	return ""
}

// responseIdValue accepts a complete JSON string (its closing quote has arrived) of sane length.
func responseIdValue(r gjson.Result) string {
	if r.Type != gjson.String || len(r.Raw) < 2 || r.Raw[len(r.Raw)-1] != '"' {
		return ""
	}
	id := r.String()
	if id == "" || len(id) > 128 || strings.ContainsAny(id, "\r\n\t") {
		return ""
	}
	return id
}
