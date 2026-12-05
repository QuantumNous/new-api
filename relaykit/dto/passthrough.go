package dto

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// RawPassthroughRequest 表示"请求体原样转发"类端点的元信息。
// 这类端点（/v1/file_parse、/v1/systemone）上游协议各不相同，New-API 不做
// 任何协议转换，只从请求里提取渠道选择所需的 model，其余字段留在原始 body 中。
type RawPassthroughRequest struct {
	BaseRequest
	Model string `json:"model" form:"model"`
}

func (r *RawPassthroughRequest) SetModelName(modelName string) {
	if modelName != "" {
		r.Model = modelName
	}
}

// SystemOneRequest 表示 Jev System One 决策模型的请求（POST /v1/systemone）。
// 上游对顶层字段做严格白名单校验（只接受 model/state/questions），
// 因此 body 必须原样转发，任何多余字段都要在本地提前拒绝。
type SystemOneRequest struct {
	BaseRequest
	Model     string                     `json:"model" form:"model"`
	State     json.RawMessage            `json:"state,omitempty"`
	Questions map[string]json.RawMessage `json:"questions,omitempty"`
}

func (r *SystemOneRequest) SetModelName(modelName string) {
	if modelName != "" {
		r.Model = modelName
	}
}

// SystemOneFieldError 描述一次被拒绝的 System One 请求。
// Status 对齐上游语义：顶层白名单/结构问题 = 400，问题级定义问题 = 422。
type SystemOneFieldError struct {
	Message string
	Status  int
}

func (e *SystemOneFieldError) Error() string { return e.Message }

var systemOneAllowedFields = map[string]struct{}{
	"model":     {},
	"state":     {},
	"questions": {},
}

var systemOneQuestionTypes = map[string]struct{}{
	"noul":   {},
	"choice": {},
	"score":  {},
}

// ValidateSystemOneBody 在转发前做与上游一致的白名单与结构校验。
// 目的有二：①避免把 OpenAI 客户端的字段（messages/temperature/stream/max_tokens）
// 直接打到上游拿 400；②问题级错误提前暴露，不让整单在付费链路上失败。
func ValidateSystemOneBody(body []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return &SystemOneFieldError{Message: "request body must be a JSON object", Status: 400}
	}

	unknown := make([]string, 0, 4)
	for field := range fields {
		if _, ok := systemOneAllowedFields[field]; !ok {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		quoted := make([]string, 0, len(unknown))
		for _, field := range unknown {
			quoted = append(quoted, "'"+field+"'")
		}
		return &SystemOneFieldError{
			Message: fmt.Sprintf("unknown request fields: [%s]", strings.Join(quoted, ", ")),
			Status:  400,
		}
	}

	modelRaw, ok := fields["model"]
	if !ok || len(strings.TrimSpace(string(modelRaw))) == 0 || !isJSONString(modelRaw) {
		return &SystemOneFieldError{Message: "decision request model must be a non-empty string", Status: 400}
	}
	if strings.TrimSpace(decodeJSONString(modelRaw)) == "" {
		return &SystemOneFieldError{Message: "decision request model must be a non-empty string", Status: 400}
	}

	stateRaw, ok := fields["state"]
	if !ok {
		return &SystemOneFieldError{Message: "state is required", Status: 400}
	}
	if !isSystemOneTextLike(stateRaw) {
		return &SystemOneFieldError{Message: "state must be text, an object, or an array", Status: 400}
	}

	questionsRaw, ok := fields["questions"]
	if !ok {
		return &SystemOneFieldError{Message: "questions must be a nonempty mapping of question IDs", Status: 400}
	}
	var questions map[string]json.RawMessage
	if err := json.Unmarshal(questionsRaw, &questions); err != nil || len(questions) == 0 {
		return &SystemOneFieldError{Message: "questions must be a nonempty mapping of question IDs", Status: 400}
	}

	ids := make([]string, 0, len(questions))
	for id := range questions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := validateSystemOneQuestion(questions[id]); err != nil {
			return err
		}
	}
	return nil
}

func validateSystemOneQuestion(raw json.RawMessage) error {
	var question struct {
		Type         string          `json:"type"`
		Instructions string          `json:"instructions"`
		Criteria     json.RawMessage `json:"criteria"`
	}
	if err := json.Unmarshal(raw, &question); err != nil {
		return &SystemOneFieldError{Message: "each question must be an object", Status: 422}
	}
	questionType := strings.TrimSpace(question.Type)
	if _, ok := systemOneQuestionTypes[questionType]; !ok {
		return &SystemOneFieldError{Message: "type must be one of ['choice','noul','score']", Status: 422}
	}
	switch questionType {
	case "noul":
		if strings.TrimSpace(question.Instructions) == "" && !hasJSONValue(question.Criteria) {
			return &SystemOneFieldError{
				Message: "a noul question needs instructions or criteria describing an outcome",
				Status:  422,
			}
		}
	case "choice":
		count, ok := jsonObjectLen(question.Criteria)
		if !ok || count < 2 || count > 255 {
			return &SystemOneFieldError{Message: "criteria must name 2 to 255 options", Status: 422}
		}
	case "score":
		count, ok := jsonArrayLen(question.Criteria)
		if !ok || count < 2 || count > 10 {
			return &SystemOneFieldError{Message: "criteria must list 2 to 10 levels", Status: 422}
		}
	}
	return nil
}

func isJSONString(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return strings.HasPrefix(trimmed, "\"")
}

func decodeJSONString(raw json.RawMessage) string {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return value
}

// isSystemOneTextLike 对应上游的 "text / object / array" 判定：
// 数字、布尔、null 一律不合法（上游对这些返回 400）。
func isSystemOneTextLike(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return false
	}
	switch trimmed[0] {
	case '"', '{', '[':
		return true
	default:
		return false
	}
}

func hasJSONValue(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null"
}

func jsonObjectLen(raw json.RawMessage) (int, bool) {
	var value map[string]json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, false
	}
	return len(value), true
}

func jsonArrayLen(raw json.RawMessage) (int, bool) {
	var value []json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, false
	}
	return len(value), true
}
