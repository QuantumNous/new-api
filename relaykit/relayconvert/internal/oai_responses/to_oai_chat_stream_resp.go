package oairesponses

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/relaykit/dto"
	sharedopenai "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/openai"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

type ResponsesToChatStreamState struct {
	ID           string
	Model        string
	Created      int64
	IncludeUsage bool

	Usage *dto.Usage

	sentStart                  bool
	finalized                  bool
	hasSentText                bool
	sentAnnotationCount        int
	sawToolCall                bool
	hasSentReasoning           bool
	needsReasoningSummaryBreak bool
	nextToolIndex              int
	toolByKey                  map[string]*responsesStreamTool
	outputIndexToKey           map[int]string
	itemIDToKey                map[string]string
	callIDToKey                map[string]string
	pendingArgsByOutputIndex   map[int]string
	pendingArgsByItemID        map[string]string
	usageText                  strings.Builder
}

type responsesStreamTool struct {
	Key        string
	CallID     string
	ItemID     string
	Name       string
	Arguments  string
	Index      int
	Custom     bool
	Sent       bool
	NameSent   bool
	ArgsSentAt int
}

func NewResponsesToChatStreamState(model string, includeUsage bool) *ResponsesToChatStreamState {
	return &ResponsesToChatStreamState{
		Model:                    model,
		Created:                  time.Now().Unix(),
		IncludeUsage:             includeUsage,
		Usage:                    &dto.Usage{},
		toolByKey:                make(map[string]*responsesStreamTool),
		outputIndexToKey:         make(map[int]string),
		itemIDToKey:              make(map[string]string),
		callIDToKey:              make(map[string]string),
		pendingArgsByOutputIndex: make(map[int]string),
		pendingArgsByItemID:      make(map[string]string),
	}
}

func (s *ResponsesToChatStreamState) StreamUsage() *dto.Usage {
	if s == nil {
		return nil
	}
	return s.Usage
}

func (s *ResponsesToChatStreamState) SetStreamUsage(usage *dto.Usage) {
	if s != nil && usage != nil {
		s.Usage = usage
	}
}

func (s *ResponsesToChatStreamState) UsageText() string {
	if s == nil {
		return ""
	}
	return s.usageText.String()
}

func ResponsesStreamEventToChatChunks(event *dto.ResponsesStreamResponse, state *ResponsesToChatStreamState) ([]dto.ChatCompletionsStreamResponse, error) {
	if event == nil || state == nil || state.finalized {
		return nil, nil
	}

	if event.IsFailure() {
		state.applyResponseMetadata(event.Response)
		state.finalized = true
		return nil, fmt.Errorf("responses stream error: %s", event.ErrorMessage())
	}
	switch event.Type {
	case responsesEventCreated:
		state.applyResponseMetadata(event.Response)
		return state.ensureStart(), nil
	case responsesEventReasoningSummaryDelta, responsesEventReasoningTextDelta:
		return state.reasoningDelta(event.Delta), nil
	case responsesEventReasoningSummaryDone, responsesEventReasoningTextDone:
		if state.hasSentReasoning {
			state.needsReasoningSummaryBreak = true
		}
		return nil, nil
	case responsesEventOutputTextDelta:
		return state.textDelta(event.Delta), nil
	case responsesEventOutputTextAnnotationAdded:
		return state.annotationRawDelta(event.Annotation)
	case responsesEventOutputItemAdded, responsesEventOutputItemDone:
		if event.Item == nil || !isResponsesToolOutputType(event.Item.Type) {
			return nil, nil
		}
		return state.toolItem(event), nil
	case responsesEventFunctionArgsDelta, responsesEventCustomToolInputDelta:
		return state.toolArgumentsDelta(event), nil
	case responsesEventFunctionArgsDone, responsesEventCustomToolInputDone:
		return state.flushPendingTool(event), nil
	case responsesEventCompleted, responsesEventDone, responsesEventIncomplete:
		response := event.Response
		if event.Type == responsesEventIncomplete {
			response = ensureIncompleteResponse(response)
		}
		state.applyResponseMetadata(response)
		chunks, err := state.terminalOutputChunks(response)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, state.finalize(response)...)
		return chunks, nil
	default:
		return nil, nil
	}
}

func FinalizeResponsesToChatStream(state *ResponsesToChatStreamState) []dto.ChatCompletionsStreamResponse {
	if state == nil {
		return nil
	}
	return state.finalize(nil)
}

func (s *ResponsesToChatStreamState) applyResponseMetadata(response *dto.OpenAIResponsesResponse) {
	if response == nil {
		return
	}
	if response.ID != "" && s.ID == "" {
		s.ID = response.ID
	}
	if response.Model != "" {
		s.Model = response.Model
	}
	if response.CreatedAt != 0 {
		s.Created = int64(response.CreatedAt)
	}
	if response.Usage != nil {
		s.Usage = dto.MergeUsageNonZero(s.Usage, UsageFromResponsesUsage(response.Usage))
	}
}

func (s *ResponsesToChatStreamState) ensureStart() []dto.ChatCompletionsStreamResponse {
	if s.sentStart {
		return nil
	}
	s.sentStart = true
	return []dto.ChatCompletionsStreamResponse{s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		Role:    "assistant",
		Content: kitutil.GetPointer(""),
	}, nil)}
}

func (s *ResponsesToChatStreamState) textDelta(delta string) []dto.ChatCompletionsStreamResponse {
	if delta == "" {
		return nil
	}
	s.usageText.WriteString(delta)
	s.hasSentText = true
	chunks := s.ensureStart()
	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		Content: &delta,
	}, nil))
	return chunks
}

func (s *ResponsesToChatStreamState) terminalOutputChunks(response *dto.OpenAIResponsesResponse) ([]dto.ChatCompletionsStreamResponse, error) {
	if s == nil || response == nil || len(response.Output) == 0 {
		return nil, nil
	}

	var chunks []dto.ChatCompletionsStreamResponse
	hadSentText := s.hasSentText
	hadSentReasoning := s.hasSentReasoning
	annotationOffset := 0
	for i := range response.Output {
		out := &response.Output[i]
		switch {
		case out.Type == responsesOutputTypeMessage && !hadSentText:
			var text strings.Builder
			for _, c := range out.Content {
				if c.Type == "output_text" && c.Text != "" {
					text.WriteString(c.Text)
				}
			}
			chunks = append(chunks, s.textDelta(text.String())...)
			annotationChunks, err := s.remainingAnnotationChunks(out, annotationOffset)
			if err != nil {
				return nil, err
			}
			chunks = append(chunks, annotationChunks...)
			annotationOffset += responsesOutputAnnotationCount(out)
		case out.Type == responsesOutputTypeMessage:
			annotationChunks, err := s.remainingAnnotationChunks(out, annotationOffset)
			if err != nil {
				return nil, err
			}
			chunks = append(chunks, annotationChunks...)
			annotationOffset += responsesOutputAnnotationCount(out)
		case out.Type == responsesOutputTypeReasoning && !hadSentReasoning:
			chunks = append(chunks, s.reasoningDelta(reasoningOutputText(out))...)
		case isResponsesToolOutputType(out.Type):
			chunks = append(chunks, s.toolItem(&dto.ResponsesStreamResponse{Item: out})...)
		}
	}
	return chunks, nil
}

func (s *ResponsesToChatStreamState) annotationRawDelta(raw []byte) ([]dto.ChatCompletionsStreamResponse, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var annotation map[string]any
	if err := kitutil.Unmarshal(raw, &annotation); err != nil {
		return nil, fmt.Errorf("invalid Responses stream annotation: %w", err)
	}
	return s.annotationDelta(annotation)
}

func (s *ResponsesToChatStreamState) annotationDelta(annotation any) ([]dto.ChatCompletionsStreamResponse, error) {
	converted, err := responseAnnotationToChat(annotation)
	if err != nil {
		return nil, err
	}
	raw, err := kitutil.Marshal([]any{converted})
	if err != nil {
		return nil, fmt.Errorf("marshal Chat annotation: %w", err)
	}
	s.sentAnnotationCount++
	chunks := s.ensureStart()
	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		Annotations: raw,
	}, nil))
	return chunks, nil
}

func (s *ResponsesToChatStreamState) remainingAnnotationChunks(output *dto.ResponsesOutput, offset int) ([]dto.ChatCompletionsStreamResponse, error) {
	if output == nil {
		return nil, nil
	}
	annotations := make([]any, 0)
	for _, content := range output.Content {
		annotations = append(annotations, content.Annotations...)
	}
	start := max(s.sentAnnotationCount-offset, 0)
	if start >= len(annotations) {
		return nil, nil
	}
	var chunks []dto.ChatCompletionsStreamResponse
	for _, annotation := range annotations[start:] {
		converted, err := s.annotationDelta(annotation)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, converted...)
	}
	return chunks, nil
}

func responsesOutputAnnotationCount(output *dto.ResponsesOutput) int {
	count := 0
	for _, content := range output.Content {
		count += len(content.Annotations)
	}
	return count
}

func (s *ResponsesToChatStreamState) reasoningDelta(delta string) []dto.ChatCompletionsStreamResponse {
	if delta == "" {
		return nil
	}
	if s.needsReasoningSummaryBreak {
		if strings.HasPrefix(delta, "\n\n") {
			s.needsReasoningSummaryBreak = false
		} else if strings.HasPrefix(delta, "\n") {
			delta = "\n" + delta
			s.needsReasoningSummaryBreak = false
		} else {
			delta = "\n\n" + delta
			s.needsReasoningSummaryBreak = false
		}
	}
	s.usageText.WriteString(delta)
	chunks := s.ensureStart()
	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		ReasoningContent: &delta,
	}, nil))
	s.hasSentReasoning = true
	return chunks
}

func (s *ResponsesToChatStreamState) toolItem(event *dto.ResponsesStreamResponse) []dto.ChatCompletionsStreamResponse {
	tool := s.ensureToolForEvent(event)
	if tool == nil {
		return nil
	}
	var args string
	if event.Item.Type == responsesOutputTypeCustomToolCall {
		args = event.Item.InputString()
	} else {
		args = event.Item.ArgumentsString()
	}
	if args != "" {
		tool.Arguments = args
	}
	return s.toolDelta(tool, "")
}

func (s *ResponsesToChatStreamState) toolArgumentsDelta(event *dto.ResponsesStreamResponse) []dto.ChatCompletionsStreamResponse {
	if event.Delta == "" {
		return nil
	}
	tool := s.findToolForEvent(event)
	if tool == nil {
		if event.OutputIndex != nil {
			s.pendingArgsByOutputIndex[*event.OutputIndex] += event.Delta
		} else if itemID := strings.TrimSpace(event.ItemID); itemID != "" {
			s.pendingArgsByItemID[itemID] += event.Delta
		}
		return nil
	}
	tool.Arguments += event.Delta
	return s.toolDelta(tool, event.Delta)
}

func (s *ResponsesToChatStreamState) flushPendingTool(event *dto.ResponsesStreamResponse) []dto.ChatCompletionsStreamResponse {
	tool := s.findToolForEvent(event)
	if tool == nil {
		tool = s.ensureFallbackToolForEvent(event)
	}
	if tool == nil {
		return nil
	}
	switch event.Type {
	case responsesEventCustomToolInputDone:
		tool.Custom = true
		if event.Input != nil && len(*event.Input) > len(tool.Arguments) {
			tool.Arguments = *event.Input
		}
	case responsesEventFunctionArgsDone:
		if event.Arguments != nil && len(*event.Arguments) > len(tool.Arguments) {
			tool.Arguments = *event.Arguments
		}
	}
	return s.toolDelta(tool, "")
}

func (s *ResponsesToChatStreamState) ensureToolForEvent(event *dto.ResponsesStreamResponse) *responsesStreamTool {
	if event == nil || event.Item == nil {
		return nil
	}
	key := s.keyForEvent(event)
	if key == "" {
		key = fallbackToolKey(event.Item.ID, event.Item.CallId, event.OutputIndex)
	}
	if key == "" {
		return nil
	}

	tool := s.toolByKey[key]
	if tool == nil {
		if itemID := responseStreamEventItemID(event); itemID != "" {
			if existingKey := s.itemIDToKey[itemID]; existingKey != "" {
				tool = s.toolByKey[existingKey]
			}
		}
		if tool == nil {
			if callID := strings.TrimSpace(event.Item.CallId); callID != "" {
				if existingKey := s.callIDToKey[callID]; existingKey != "" {
					tool = s.toolByKey[existingKey]
				}
			}
		}
		if tool != nil {
			s.toolByKey[key] = tool
		}
	}
	if tool == nil {
		tool = &responsesStreamTool{Key: key, Index: s.nextToolIndex}
		s.nextToolIndex++
		s.toolByKey[key] = tool
	}

	if event.OutputIndex != nil {
		s.outputIndexToKey[*event.OutputIndex] = key
		if pending := s.pendingArgsByOutputIndex[*event.OutputIndex]; pending != "" {
			tool.Arguments += pending
			delete(s.pendingArgsByOutputIndex, *event.OutputIndex)
		}
	}
	if itemID := responseStreamEventItemID(event); itemID != "" {
		tool.ItemID = itemID
		s.itemIDToKey[itemID] = key
		if pending := s.pendingArgsByItemID[itemID]; pending != "" {
			tool.Arguments += pending
			delete(s.pendingArgsByItemID, itemID)
		}
	}
	if callID := strings.TrimSpace(event.Item.CallId); callID != "" {
		tool.CallID = callID
		s.callIDToKey[callID] = key
	} else if tool.CallID == "" {
		tool.CallID = strings.TrimSpace(event.Item.ID)
	}
	if name := strings.TrimSpace(event.Item.Name); name != "" {
		tool.Name = name
	}
	if event.Item.Type == responsesOutputTypeCustomToolCall {
		tool.Custom = true
	}
	return tool
}

func (s *ResponsesToChatStreamState) findToolForEvent(event *dto.ResponsesStreamResponse) *responsesStreamTool {
	if event == nil {
		return nil
	}
	if event.OutputIndex != nil {
		if key := s.outputIndexToKey[*event.OutputIndex]; key != "" {
			return s.toolByKey[key]
		}
	}
	if itemID := strings.TrimSpace(event.ItemID); itemID != "" {
		if key := s.itemIDToKey[itemID]; key != "" {
			return s.toolByKey[key]
		}
	}
	if event.Item != nil {
		if key := s.keyForEvent(event); key != "" {
			return s.toolByKey[key]
		}
	}
	return nil
}

func (s *ResponsesToChatStreamState) ensureFallbackToolForEvent(event *dto.ResponsesStreamResponse) *responsesStreamTool {
	if event == nil {
		return nil
	}
	key := ""
	if event.OutputIndex != nil {
		key = fmt.Sprintf("output:%d", *event.OutputIndex)
	}
	if key == "" && strings.TrimSpace(event.ItemID) != "" {
		key = "item:" + strings.TrimSpace(event.ItemID)
	}
	if key == "" {
		return nil
	}
	tool := s.toolByKey[key]
	if tool == nil {
		tool = &responsesStreamTool{
			Key:    key,
			Index:  s.nextToolIndex,
			CallID: fallbackCallID(event),
		}
		s.nextToolIndex++
		s.toolByKey[key] = tool
	}
	if event.OutputIndex != nil {
		s.outputIndexToKey[*event.OutputIndex] = key
		if pending := s.pendingArgsByOutputIndex[*event.OutputIndex]; pending != "" {
			tool.Arguments += pending
			delete(s.pendingArgsByOutputIndex, *event.OutputIndex)
		}
	}
	if itemID := responseStreamEventItemID(event); itemID != "" {
		tool.ItemID = itemID
		s.itemIDToKey[itemID] = key
		if pending := s.pendingArgsByItemID[itemID]; pending != "" {
			tool.Arguments += pending
			delete(s.pendingArgsByItemID, itemID)
		}
	}
	if event.Type == responsesEventCustomToolInputDelta || event.Type == responsesEventCustomToolInputDone {
		tool.Custom = true
	}
	return tool
}

func (s *ResponsesToChatStreamState) toolDelta(tool *responsesStreamTool, explicitDelta string) []dto.ChatCompletionsStreamResponse {
	if tool == nil {
		return nil
	}

	argsDelta := explicitDelta
	if argsDelta == "" && len(tool.Arguments) > tool.ArgsSentAt {
		argsDelta = tool.Arguments[tool.ArgsSentAt:]
	}
	if tool.Sent && argsDelta == "" && (tool.Name == "" || tool.NameSent) {
		return nil
	}

	chunks := s.ensureStart()
	callID := strings.TrimSpace(tool.CallID)
	if callID == "" {
		callID = tool.Key
	}
	var responseTool dto.ToolCallResponse
	if tool.Custom {
		responseTool = dto.ToolCallResponse{
			ID:   callID,
			Type: dto.CustomType,
			Custom: &dto.CustomToolCallResponse{
				Input: argsDelta,
			},
		}
		responseTool.SetIndex(tool.Index)
		if !tool.NameSent && tool.Name != "" {
			responseTool.Custom.Name = tool.Name
			tool.NameSent = true
		}
	} else {
		responseTool = dto.ToolCallResponse{
			ID:   callID,
			Type: "function",
			Function: dto.FunctionResponse{
				Arguments: argsDelta,
			},
		}
		responseTool.SetIndex(tool.Index)
		if !tool.NameSent && tool.Name != "" {
			responseTool.Function.Name = tool.Name
			tool.NameSent = true
		}
	}
	if !tool.Sent {
		tool.Sent = true
	}
	if argsDelta != "" {
		tool.ArgsSentAt += len(argsDelta)
		s.usageText.WriteString(argsDelta)
	}
	if responseTool.Custom != nil && responseTool.Custom.Name != "" {
		s.usageText.WriteString(responseTool.Custom.Name)
	} else if responseTool.Function.Name != "" {
		s.usageText.WriteString(responseTool.Function.Name)
	}

	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		ToolCalls: []dto.ToolCallResponse{responseTool},
	}, nil))
	s.sawToolCall = true
	return chunks
}

func (s *ResponsesToChatStreamState) finalize(response *dto.OpenAIResponsesResponse) []dto.ChatCompletionsStreamResponse {
	if s.finalized {
		return nil
	}
	s.finalized = true

	chunks := s.flushAllPendingTools()
	chunks = append(chunks, s.ensureStart()...)

	finishReason := "stop"
	if mappedReason, ok := ResponsesFinishReasonFromStatus(response); ok {
		finishReason = mappedReason
	} else if s.sawToolCall {
		finishReason = "tool_calls"
	}
	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{}, &finishReason))
	if s.IncludeUsage && s.Usage != nil {
		chunks = append(chunks, dto.ChatCompletionsStreamResponse{
			Id:      s.ID,
			Object:  "chat.completion.chunk",
			Created: s.Created,
			Model:   s.Model,
			Choices: make([]dto.ChatCompletionsStreamResponseChoice, 0),
			Usage:   s.Usage,
		})
	}
	return chunks
}

func (s *ResponsesToChatStreamState) flushAllPendingTools() []dto.ChatCompletionsStreamResponse {
	keys := make([]string, 0, len(s.toolByKey)+len(s.pendingArgsByOutputIndex)+len(s.pendingArgsByItemID))
	seen := make(map[string]bool)
	for key := range s.toolByKey {
		keys = append(keys, key)
		seen[key] = true
	}
	for outputIndex := range s.pendingArgsByOutputIndex {
		key := fmt.Sprintf("output:%d", outputIndex)
		if !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	for itemID := range s.pendingArgsByItemID {
		key := "item:" + itemID
		if !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	sort.Strings(keys)

	var chunks []dto.ChatCompletionsStreamResponse
	for _, key := range keys {
		tool := s.toolByKey[key]
		if tool == nil {
			callID := strings.TrimPrefix(key, "item:")
			if after, ok := strings.CutPrefix(key, "output:"); ok {
				callID = "call_output_" + after
			}
			tool = &responsesStreamTool{
				Key:    key,
				Index:  s.nextToolIndex,
				CallID: callID,
			}
			s.nextToolIndex++
			s.toolByKey[key] = tool
		}
		if strings.HasPrefix(key, "output:") {
			var outputIndex int
			if _, err := fmt.Sscanf(key, "output:%d", &outputIndex); err == nil {
				tool.Arguments += s.pendingArgsByOutputIndex[outputIndex]
				delete(s.pendingArgsByOutputIndex, outputIndex)
			}
		}
		if after, ok := strings.CutPrefix(key, "item:"); ok {
			itemID := after
			tool.Arguments += s.pendingArgsByItemID[itemID]
			delete(s.pendingArgsByItemID, itemID)
		}
		chunks = append(chunks, s.toolDelta(tool, "")...)
	}
	return chunks
}

func (s *ResponsesToChatStreamState) makeChunk(delta dto.ChatCompletionsStreamResponseChoiceDelta, finishReason *string) dto.ChatCompletionsStreamResponse {
	return dto.ChatCompletionsStreamResponse{
		Id:      s.ID,
		Object:  "chat.completion.chunk",
		Created: s.Created,
		Model:   s.Model,
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Index:        0,
				Delta:        delta,
				FinishReason: finishReason,
			},
		},
	}
}

func (s *ResponsesToChatStreamState) keyForEvent(event *dto.ResponsesStreamResponse) string {
	if event == nil {
		return ""
	}
	if event.OutputIndex != nil {
		return fmt.Sprintf("output:%d", *event.OutputIndex)
	}
	if event.Item != nil {
		if itemID := strings.TrimSpace(event.Item.ID); itemID != "" {
			return "item:" + itemID
		}
		if callID := strings.TrimSpace(event.Item.CallId); callID != "" {
			return "call:" + callID
		}
	}
	if itemID := strings.TrimSpace(event.ItemID); itemID != "" {
		return "item:" + itemID
	}
	return ""
}

type ResponsesBufferedAccumulator struct {
	SkipCustomToolRecovery bool
	ambiguousOutput        bool
	items                  []*responsesBufferedItem
	outputIndexToItemIdx   map[int]int
	itemIDToItemIdx        map[string]int
	lastUnindexedItemIdx   int
	tools                  []*responsesBufferedTool
	outputIndexToToolIdx   map[int]int
	itemIDToToolIdx        map[string]int
	pendingByOutputIndex   map[int]string
	pendingByItemID        map[string]string
}

type responsesBufferedItem struct {
	OutputIndex         *int
	Done                *dto.ResponsesOutput
	Type                string
	ID                  string
	Text                strings.Builder
	Annotations         []any
	ToolIndex           int
	NeedsReasoningBreak bool
}

type responsesBufferedTool struct {
	CallID    string
	ItemID    string
	Name      string
	Arguments strings.Builder
}

func NewResponsesBufferedAccumulator() *ResponsesBufferedAccumulator {
	return &ResponsesBufferedAccumulator{
		outputIndexToItemIdx: make(map[int]int),
		itemIDToItemIdx:      make(map[string]int),
		lastUnindexedItemIdx: -1,
		outputIndexToToolIdx: make(map[int]int),
		itemIDToToolIdx:      make(map[string]int),
		pendingByOutputIndex: make(map[int]string),
		pendingByItemID:      make(map[string]string),
	}
}

func (a *ResponsesBufferedAccumulator) ProcessEvent(event *dto.ResponsesStreamResponse) {
	if a == nil || event == nil {
		return
	}
	switch event.Type {
	case responsesEventOutputTextDelta:
		item := a.ensureItem(event, responsesOutputTypeMessage)
		item.Text.WriteString(event.Delta)
	case responsesEventOutputTextAnnotationAdded:
		item := a.ensureItem(event, responsesOutputTypeMessage)
		var annotation any
		if err := kitutil.Unmarshal(event.Annotation, &annotation); err == nil && annotation != nil {
			item.Annotations = append(item.Annotations, annotation)
		}
	case responsesEventReasoningSummaryDelta, responsesEventReasoningTextDelta:
		item := a.ensureItem(event, responsesOutputTypeReasoning)
		if item.NeedsReasoningBreak {
			appendSeparatedText(&item.Text, event.Delta)
			item.NeedsReasoningBreak = false
		} else {
			item.Text.WriteString(event.Delta)
		}
	case responsesEventReasoningSummaryDone, responsesEventReasoningTextDone:
		item := a.ensureItem(event, responsesOutputTypeReasoning)
		if item.Text.Len() == 0 && event.Text != nil {
			item.Text.WriteString(*event.Text)
		}
		if item.Text.Len() > 0 {
			item.NeedsReasoningBreak = true
		}
	case responsesEventOutputItemAdded, responsesEventOutputItemDone:
		if event.Item == nil {
			return
		}
		switch {
		case event.Item.Type == responsesOutputTypeReasoning:
			item := a.ensureItem(event, event.Item.Type)
			if item.Text.Len() == 0 {
				item.Text.WriteString(reasoningOutputText(event.Item))
			}
		case event.Item.Type == responsesOutputTypeMessage:
			item := a.ensureItem(event, event.Item.Type)
			seedText := item.Text.Len() == 0
			seedAnnotations := len(item.Annotations) == 0
			for _, content := range event.Item.Content {
				if content.Type == "output_text" {
					if seedText {
						item.Text.WriteString(content.Text)
					}
					if seedAnnotations {
						item.Annotations = append(item.Annotations, content.Annotations...)
					}
				}
			}
		case isResponsesToolOutputType(event.Item.Type):
			tool := a.ensureTool(event)
			var args string
			if event.Item.Type == responsesOutputTypeCustomToolCall {
				args = event.Item.InputString()
			} else {
				args = event.Item.ArgumentsString()
			}
			if args != "" {
				tool.Arguments.Reset()
				tool.Arguments.WriteString(args)
			}
		case event.OutputIndex != nil && responseStreamEventItemID(event) != "":
			// Unknown and hosted items can anchor the terminal order. Keep
			// only the identity, never replay their payload as a new call.
			anchor := dto.ResponsesStreamResponse{OutputIndex: event.OutputIndex, ItemID: responseStreamEventItemID(event)}
			a.ensureItem(&anchor, event.Item.Type)
		}
	case responsesEventFunctionArgsDelta, responsesEventCustomToolInputDelta:
		if idx, ok := a.findToolIndex(event); ok {
			a.tools[idx].Arguments.WriteString(event.Delta)
			return
		}
		if event.OutputIndex != nil {
			a.pendingByOutputIndex[*event.OutputIndex] += event.Delta
		} else if itemID := strings.TrimSpace(event.ItemID); itemID != "" {
			a.pendingByItemID[itemID] += event.Delta
		}
	case responsesEventFunctionArgsDone:
		if event.Arguments != nil && *event.Arguments != "" {
			if idx, ok := a.findToolIndex(event); ok && a.tools[idx].Arguments.Len() == 0 {
				a.tools[idx].Arguments.WriteString(*event.Arguments)
			}
		}
	case responsesEventCustomToolInputDone:
		if event.Input != nil && *event.Input != "" {
			if idx, ok := a.findToolIndex(event); ok && a.tools[idx].Arguments.Len() == 0 {
				a.tools[idx].Arguments.WriteString(*event.Input)
			}
		}
	}
}

func (a *ResponsesBufferedAccumulator) SupplementResponseOutput(resp *dto.OpenAIResponsesResponse) {
	if a == nil || resp == nil {
		return
	}
	status := resp.StatusString()
	if len(resp.Output) == 0 {
		// Keep partial text, but never promote failed or malformed calls to
		// executable output. Some compatible streams only provide deltas.
		output := slices.DeleteFunc(a.BuildOutput(), func(out dto.ResponsesOutput) bool {
			return isResponsesToolOutputType(out.Type) && (a.ambiguousOutput || !a.recoverableBufferedOutput(&out, status))
		})
		if conflictingOutputIDs(output) {
			output = slices.DeleteFunc(output, func(out dto.ResponsesOutput) bool {
				return isResponsesToolOutputType(out.Type)
			})
		}
		resp.Output = output
		return
	}
	if a.ambiguousOutput || (status != "" && status != "completed" && status != "incomplete") {
		return
	}
	// A full terminal list can omit call_id too. Restore identity independently
	// of whether we can safely recover missing output items.
	resp.Output = a.restoreCallIDs(resp.Output)
	if len(a.outputIndexToItemIdx) != len(a.items) || len(resp.Output) >= len(a.items) {
		return
	}

	// A partial terminal list must be an ordered subsequence of known items.
	// Keep its values authoritative, and never guess where to place a call.
	merged := make([]dto.ResponsesOutput, 0, len(a.outputIndexToItemIdx))
	next := 0
	for _, item := range a.orderedItems() {
		out := item.Done
		matched := false
		if next < len(resp.Output) {
			final := &resp.Output[next]
			sameID := item.ID != "" && item.ID == final.ID
			sameCall := out != nil && out.CallId != "" && out.CallId == final.CallId
			matched = item.Type == final.Type && (sameID || sameCall)
			if matched {
				out = final
				next++
			}
		}
		if !matched && !a.recoverableBufferedOutput(out, status) {
			continue
		}
		recovered := *out
		if !matched && out.Type == responsesOutputTypeMessage {
			recovered.Content = slices.Clone(out.Content)
			for i := range recovered.Content {
				recovered.Content[i].Annotations = recoverableAnnotations(out.Content[i].Annotations)
			}
		}
		merged = append(merged, recovered)
	}
	if next == len(resp.Output) && len(merged) > next && !conflictingOutputIDs(merged) {
		resp.Output = merged
	}
}

// Match only by a stable item ID. Positions may shift in a sparse terminal
// list, and the same function can be called more than once.
func (a *ResponsesBufferedAccumulator) restoreCallIDs(output []dto.ResponsesOutput) []dto.ResponsesOutput {
	var restored []dto.ResponsesOutput
	for i := range output {
		out := &output[i]
		if !isResponsesToolOutputType(out.Type) || strings.TrimSpace(out.CallId) != "" {
			continue
		}
		index, ok := a.itemIDToItemIdx[strings.TrimSpace(out.ID)]
		if !ok {
			continue
		}
		item := a.items[index]
		if item.Type != out.Type || item.ToolIndex < 0 {
			continue
		}
		tool := a.tools[item.ToolIndex]
		if tool.CallID == "" || tool.Name != strings.TrimSpace(out.Name) {
			continue
		}
		if restored == nil {
			restored = slices.Clone(output)
		}
		restored[i].CallId = tool.CallID
	}
	if restored == nil || conflictingOutputIDs(restored) {
		return output
	}
	return restored
}

// Item and call IDs have distinct namespaces, but a missing call ID falls
// back to the item ID when emitting a Chat or Claude tool invocation.
func conflictingOutputIDs(output []dto.ResponsesOutput) bool {
	seenIDs := make(map[string]bool)
	seenCalls := make(map[string]bool)
	for i := range output {
		out := &output[i]
		if id := strings.TrimSpace(out.ID); id != "" {
			if seenIDs[id] {
				return true
			}
			seenIDs[id] = true
		}
		if isResponsesToolOutputType(out.Type) {
			id := responsesToolCallID(out.CallId, out.ID)
			if seenCalls[id] {
				return true
			}
			seenCalls[id] = true
		}
	}
	return false
}

// Filter only recovered annotations. Leave original events and authoritative
// terminal messages untouched, including their normal validation path.
func recoverableAnnotations(annotations []any) []any {
	return slices.DeleteFunc(slices.Clone(annotations), func(annotation any) bool {
		converted, err := responseAnnotationToChat(annotation)
		return err != nil || converted == nil
	})
}

func (a *ResponsesBufferedAccumulator) recoverableBufferedOutput(out *dto.ResponsesOutput, responseStatus string) bool {
	if out == nil || (strings.TrimSpace(out.ID) == "" && strings.TrimSpace(out.CallId) == "") {
		return false
	}
	// An incomplete response may still contain useful text, but it must
	// never gain an executable tool call from the buffer.
	if responseStatus != "" && responseStatus != "completed" && isResponsesToolOutputType(out.Type) {
		return false
	}
	partialText := responseStatus == "incomplete" && out.Type == responsesOutputTypeMessage && out.Status == "incomplete"
	if out.Status != "" && out.Status != "completed" && !partialText {
		return false
	}
	switch out.Type {
	case responsesOutputTypeMessage:
		return (out.Role == "" || out.Role == "assistant") && len(out.Content) > 0
	case responsesOutputTypeReasoning:
		return len(out.Content) > 0 || len(out.Summary) > 0
	case responsesOutputTypeFunctionCall:
		return strings.TrimSpace(out.Name) != "" && sharedopenai.IsToolArgumentObject(out.ArgumentsString())
	case responsesOutputTypeCustomToolCall:
		return !a.SkipCustomToolRecovery && strings.TrimSpace(out.Name) != "" && kitutil.GetJsonType(out.Input) == "string" && kitutil.Valid(out.Input)
	}
	return false
}

// Preserve arrival order when an upstream omits indexes. Never allocate
// by the largest provider-supplied index.
func (a *ResponsesBufferedAccumulator) orderedItems() []*responsesBufferedItem {
	if a.ambiguousOutput || len(a.outputIndexToItemIdx) != len(a.items) {
		return a.items
	}
	ordered := make([]*responsesBufferedItem, 0, len(a.items))
	for _, index := range slices.Sorted(maps.Keys(a.outputIndexToItemIdx)) {
		ordered = append(ordered, a.items[a.outputIndexToItemIdx[index]])
	}
	return ordered
}

func (a *ResponsesBufferedAccumulator) BuildOutput() []dto.ResponsesOutput {
	if a == nil {
		return nil
	}
	out := make([]dto.ResponsesOutput, 0, len(a.items))
	for _, item := range a.orderedItems() {
		if item == nil {
			continue
		}
		switch item.Type {
		case responsesOutputTypeReasoning:
			if item.Text.Len() == 0 {
				continue
			}
			out = append(out, dto.ResponsesOutput{
				Type: item.Type,
				ID:   item.ID,
				Summary: []dto.ResponsesReasoningSummaryPart{
					{Type: "summary_text", Text: item.Text.String()},
				},
			})
		case responsesOutputTypeMessage:
			if item.Text.Len() == 0 {
				continue
			}
			out = append(out, dto.ResponsesOutput{
				Type: item.Type,
				ID:   item.ID,
				Role: "assistant",
				Content: []dto.ResponsesOutputContent{
					{Type: "output_text", Text: item.Text.String(), Annotations: recoverableAnnotations(item.Annotations)},
				},
			})
		case responsesOutputTypeFunctionCall, responsesOutputTypeCustomToolCall:
			if item.ToolIndex < 0 || item.ToolIndex >= len(a.tools) || a.tools[item.ToolIndex] == nil {
				continue
			}
			tool := a.tools[item.ToolIndex]
			payloadRaw, _ := kitutil.Marshal(tool.Arguments.String())
			output := dto.ResponsesOutput{
				Type:   item.Type,
				ID:     tool.ItemID,
				CallId: responsesToolCallID(tool.CallID, tool.ItemID),
				Name:   tool.Name,
			}
			if item.Done != nil {
				output.Status = item.Done.Status
			}
			if item.Type == responsesOutputTypeCustomToolCall {
				output.Input = payloadRaw
			} else {
				output.Arguments = payloadRaw
			}
			out = append(out, output)
		}
	}
	return out
}

func (a *ResponsesBufferedAccumulator) ensureItem(event *dto.ResponsesStreamResponse, itemType string) *responsesBufferedItem {
	if idx, ok := a.findItemIndex(event); ok {
		item := a.items[idx]
		if item.Type == "" {
			item.Type = itemType
		} else if item.Type != itemType {
			a.ambiguousOutput = true
		}
		a.applyItemMetadata(idx, item, event)
		return item
	}
	if event != nil && event.OutputIndex == nil && responseStreamEventItemID(event) == "" && a.lastUnindexedItemIdx >= 0 {
		item := a.items[a.lastUnindexedItemIdx]
		if item != nil && item.Type == itemType {
			return item
		}
	}
	item := &responsesBufferedItem{Type: itemType, ToolIndex: -1}
	idx := len(a.items)
	a.items = append(a.items, item)
	a.lastUnindexedItemIdx = idx
	a.applyItemMetadata(idx, item, event)
	return item
}

func (a *ResponsesBufferedAccumulator) applyItemMetadata(idx int, item *responsesBufferedItem, event *dto.ResponsesStreamResponse) {
	if item == nil || event == nil {
		return
	}
	if event.Type == responsesEventOutputItemDone && event.Item != nil {
		item.Done = event.Item
		if item.ToolIndex >= 0 && strings.TrimSpace(event.Item.CallId) == "" {
			// Preserve an explicitly announced ID without mutating the event.
			done := *event.Item
			done.CallId = a.tools[item.ToolIndex].CallID
			item.Done = &done
		}
	}
	if event.OutputIndex != nil {
		if *event.OutputIndex < 0 || (item.OutputIndex != nil && *item.OutputIndex != *event.OutputIndex) {
			a.ambiguousOutput = true
		}
		item.OutputIndex = event.OutputIndex
		a.outputIndexToItemIdx[*event.OutputIndex] = idx
	}
	if itemID := responseStreamEventItemID(event); itemID != "" {
		if item.ID != "" && item.ID != itemID {
			a.ambiguousOutput = true
		}
		item.ID = itemID
		a.itemIDToItemIdx[itemID] = idx
	}
}

func (a *ResponsesBufferedAccumulator) findItemIndex(event *dto.ResponsesStreamResponse) (int, bool) {
	if event == nil {
		return 0, false
	}
	if event.OutputIndex != nil {
		if idx, ok := a.outputIndexToItemIdx[*event.OutputIndex]; ok {
			return idx, true
		}
	}
	if itemID := responseStreamEventItemID(event); itemID != "" {
		idx, ok := a.itemIDToItemIdx[itemID]
		return idx, ok
	}
	return 0, false
}

func (a *ResponsesBufferedAccumulator) ensureTool(event *dto.ResponsesStreamResponse) *responsesBufferedTool {
	if idx, ok := a.findToolIndex(event); ok {
		tool := a.tools[idx]
		a.applyToolMetadata(tool, event)
		item := a.ensureItem(event, event.Item.Type)
		item.ToolIndex = idx
		return tool
	}
	tool := &responsesBufferedTool{}
	a.applyToolMetadata(tool, event)
	idx := len(a.tools)
	a.tools = append(a.tools, tool)
	item := a.ensureItem(event, event.Item.Type)
	item.ToolIndex = idx
	if event.OutputIndex != nil {
		a.outputIndexToToolIdx[*event.OutputIndex] = idx
		if pending := a.pendingByOutputIndex[*event.OutputIndex]; pending != "" {
			tool.Arguments.WriteString(pending)
			delete(a.pendingByOutputIndex, *event.OutputIndex)
		}
	}
	if tool.ItemID != "" {
		a.itemIDToToolIdx[tool.ItemID] = idx
		if pending := a.pendingByItemID[tool.ItemID]; pending != "" {
			tool.Arguments.WriteString(pending)
			delete(a.pendingByItemID, tool.ItemID)
		}
	}
	return tool
}

func (a *ResponsesBufferedAccumulator) applyToolMetadata(tool *responsesBufferedTool, event *dto.ResponsesStreamResponse) {
	if tool == nil || event == nil || event.Item == nil {
		return
	}
	if itemID := strings.TrimSpace(event.Item.ID); itemID != "" {
		tool.ItemID = itemID
	}
	if callID := strings.TrimSpace(event.Item.CallId); callID != "" {
		if tool.CallID != "" && tool.CallID != callID {
			a.ambiguousOutput = true
		}
		tool.CallID = callID
	}
	if name := strings.TrimSpace(event.Item.Name); name != "" {
		tool.Name = name
	}
}

func (a *ResponsesBufferedAccumulator) findToolIndex(event *dto.ResponsesStreamResponse) (int, bool) {
	if event == nil {
		return 0, false
	}
	if event.OutputIndex != nil {
		if idx, ok := a.outputIndexToToolIdx[*event.OutputIndex]; ok {
			return idx, true
		}
	}
	itemID := strings.TrimSpace(event.ItemID)
	if itemID == "" && event.Item != nil {
		itemID = strings.TrimSpace(event.Item.ID)
	}
	if itemID != "" {
		idx, ok := a.itemIDToToolIdx[itemID]
		return idx, ok
	}
	return 0, false
}
