package relay

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// maxPassthroughResponseBytes 限制原样转发端点的响应体大小，
// 避免异常上游把网关内存打满。
const maxPassthroughResponseBytes = 16 << 20

// passthroughSpec 描述一个"请求体原样转发"端点。
type passthroughSpec struct {
	// UpstreamPath 是拼在渠道 base_url 后面的路径；base_url 已带 /v1 时自动去重。
	UpstreamPath string
	// BillByTokens 为 true 时按上游返回的 usage.input_tokens 结算；
	// 否则按调用次数结算（usage 置空，沿用 model_price 的按次计费）。
	BillByTokens bool
	// Validate 在转发前校验原始 body，返回错误则直接拒绝，不打上游。
	Validate func([]byte) error
}

// SystemOneHelper 转发 Jev System One 决策模型请求到 /v1/systemone。
//
// 该端点与 OpenAI 协议不同构：只有 model/state/questions，不带 messages，
// 也不接受 temperature/top_p/max_tokens/stream。因此这里不做任何协议转换，
// body 原样转发，响应原样回写。
func SystemOneHelper(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	return rawPassthrough(c, info, passthroughSpec{
		UpstreamPath: "/v1/systemone",
		BillByTokens: true,
		Validate:     dto.ValidateSystemOneBody,
	})
}

// MinerUHelper 转发 /v1/file_parse 的 multipart 表单到渠道 base_url + /file_parse，
// 保 boundary 原样透传，按次计费。
func MinerUHelper(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	return rawPassthrough(c, info, passthroughSpec{UpstreamPath: "/v1/file_parse"})
}

func rawPassthrough(c *gin.Context, info *relaycommon.RelayInfo, spec passthroughSpec) (newAPIError *types.NewAPIError) {
	if info == nil {
		return types.NewError(errors.New("missing relay info"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	// ChannelBaseUrl / ApiKey / ChannelSetting 都是内嵌 ChannelMeta 的提升字段：
	// 不初始化 ChannelMeta 直接取值会命中 nil 解引用（ChannelMeta 由 Distribute
	// 写入上下文，每次尝试都要重建）。
	info.InitChannelMeta(c)
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	body, err := storage.Bytes()
	if err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if spec.Validate != nil {
		if validateErr := spec.Validate(body); validateErr != nil {
			status := http.StatusBadRequest
			var fieldErr *dto.SystemOneFieldError
			if errors.As(validateErr, &fieldErr) && fieldErr.Status > 0 {
				status = fieldErr.Status
			}
			return types.NewErrorWithStatusCode(validateErr, types.ErrorCodeInvalidRequest, status, types.ErrOptionWithSkipRetry())
		}
	}

	targetURL, err := buildPassthroughURL(info.ChannelBaseUrl, spec.UpstreamPath)
	if err != nil {
		return types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return types.NewError(err, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
	}
	req.Header.Set("Content-Type", passthroughContentType(c))
	// 不强制 Accept：file_parse 可能返回 zip，由客户端自己声明更安全。
	if accept := strings.TrimSpace(c.Request.Header.Get("Accept")); accept != "" {
		req.Header.Set("Accept", accept)
	}
	if strings.TrimSpace(info.ApiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+info.ApiKey)
	}

	client, err := passthroughHTTPClient(info)
	if err != nil {
		return types.NewError(err, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
	}
	resp, err := client.Do(req)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}
	defer service.CloseResponseBodyGracefully(resp)

	respBody, err := readLimited(resp.Body, maxPassthroughResponseBytes)
	if err != nil {
		return types.NewError(err, types.ErrorCodeReadResponseBodyFailed, types.ErrOptionWithSkipRetry())
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode > 299 {
		// 上游错误体（413 / 422 / 400）原样交给调用方判断语义：状态码保留，
		// 消息取上游 error.message；标记为不可重试 —— 413 是稳定失败，重试只会放大延迟。
		return upstreamPassthroughError(resp.StatusCode, respBody)
	}

	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/json; charset=utf-8"
	}
	c.Writer.Header().Set("Content-Type", contentType)
	if disposition := resp.Header.Get("Content-Disposition"); disposition != "" {
		c.Writer.Header().Set("Content-Disposition", disposition)
	}
	c.Status(resp.StatusCode)
	if _, writeErr := c.Writer.Write(respBody); writeErr != nil {
		// 状态行已提交，无法更换状态码；返回不可重试错误让预扣费走失败退款。
		return types.NewError(writeErr, types.ErrorCodeReadResponseBodyFailed, types.ErrOptionWithSkipRetry())
	}

	usage := &dto.Usage{}
	if spec.BillByTokens {
		usage = systemOneUsage(respBody, info)
	}
	service.PostTextConsumeQuota(c, info, usage, nil)
	return nil
}

// buildPassthroughURL 拼装上游地址。约定与 MinerU 渠道一致：
//   - base_url = https://host            → https://host/v1/systemone
//   - base_url = https://host/v1         → https://host/v1/systemone（不重复 /v1）
func buildPassthroughURL(baseURL string, upstreamPath string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return "", errors.New("channel base URL is required")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return "", fmt.Errorf("channel base URL must start with http:// or https://, got %q", base)
	}
	if strings.HasSuffix(base, "/v1") && strings.HasPrefix(upstreamPath, "/v1/") {
		return base + strings.TrimPrefix(upstreamPath, "/v1"), nil
	}
	return base + upstreamPath, nil
}

func passthroughContentType(c *gin.Context) string {
	contentType := strings.TrimSpace(c.Request.Header.Get("Content-Type"))
	if contentType == "" {
		return "application/json"
	}
	// multipart 的 boundary 必须原样保留，否则上游无法解析表单。
	return contentType
}

func passthroughHTTPClient(info *relaycommon.RelayInfo) (*http.Client, error) {
	if info != nil && strings.TrimSpace(info.ChannelSetting.Proxy) != "" {
		return service.GetHttpClientWithProxy(strings.TrimSpace(info.ChannelSetting.Proxy))
	}
	return service.GetHttpClient(), nil
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("upstream response exceeds %d bytes", limit)
	}
	return body, nil
}

func upstreamPassthroughError(statusCode int, body []byte) *types.NewAPIError {
	message := ""
	var payload struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err == nil {
		message = strings.TrimSpace(payload.Error.Message)
	}
	if message == "" {
		message = strings.TrimSpace(common.LocalLogPreview(string(body)))
	}
	if message == "" {
		message = http.StatusText(statusCode)
	}
	return types.NewErrorWithStatusCode(errors.New(message), types.ErrorCodeBadResponseStatusCode, statusCode, types.ErrOptionWithSkipRetry())
}

// systemOneUsage 把上游 usage.input_tokens 映射成 New-API 的 prompt tokens。
// 该模型输出恒为 0 token；上游缺 usage 时按 body 长度本地估算，避免计费为 0。
// 估算刻意不依赖 tokenkit（它依赖进程级初始化），保守取 4 字符 ≈ 1 token。
func systemOneUsage(body []byte, info *relaycommon.RelayInfo) *dto.Usage {
	var payload struct {
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	inputTokens := 0
	if err := json.Unmarshal(body, &payload); err == nil {
		inputTokens = payload.Usage.InputTokens
	}
	if inputTokens <= 0 && info != nil {
		inputTokens = info.GetEstimatePromptTokens()
	}
	if inputTokens <= 0 {
		inputTokens = (len(body) + 3) / 4
	}
	return &dto.Usage{
		PromptTokens:     inputTokens,
		CompletionTokens: 0,
		TotalTokens:      inputTokens,
	}
}
