package relay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// 只有需要厂商专用 speech 转换或路由状态的 adaptor 才实现该接口。
// 其他渠道继续使用 OpenAI 兼容 JSON 直传，避免进入未实现的音频转换分支。
type audioSpeechRequestConverter interface {
	ConvertAudioSpeechRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error)
}

var openAIAudioRequestFields = map[string]struct{}{
	"model":                      {},
	"input":                      {},
	"voice":                      {},
	"instructions":               {},
	"response_format":            {},
	"speed":                      {},
	"stream_format":              {},
	"metadata":                   {},
	"task_type":                  {},
	"language":                   {},
	"ref_audio":                  {},
	"ref_text":                   {},
	"x_vector_only_mode":         {},
	"max_new_tokens":             {},
	"initial_codec_chunk_frames": {},
}

func audioOverrideRoot(path string) string {
	path = strings.TrimLeft(strings.TrimSpace(path), "/")
	if index := strings.IndexAny(path, "./["); index >= 0 {
		path = path[:index]
	}
	return strings.ToLower(strings.TrimSpace(path))
}

func isOpenAIAudioOverridePath(path string) bool {
	_, ok := openAIAudioRequestFields[audioOverrideRoot(path)]
	return ok
}

func isAudioHeaderOperation(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "set_header", "delete_header", "copy_header", "move_header", "pass_headers":
		return true
	default:
		return false
	}
}

// audioOperationTargetsOpenAI routes an operation only when every source and
// destination belongs to the OpenAI request. Cross-schema moves stay post
// conversion, where the provider payload is available.
func audioOperationTargetsOpenAI(operation map[string]any) bool {
	if mode, _ := operation["mode"].(string); isAudioHeaderOperation(mode) {
		return false
	}
	pathKeys := []string{"path"}
	mode, _ := operation["mode"].(string)
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "move", "copy":
		pathKeys = append(pathKeys, "from", "to")
	}
	foundPath := false
	for _, key := range pathKeys {
		path, _ := operation[key].(string)
		if strings.TrimSpace(path) == "" {
			continue
		}
		if !isOpenAIAudioOverridePath(path) {
			return false
		}
		foundPath = true
	}
	return foundPath
}

// splitAudioParamOverride keeps legacy OpenAI rules working after provider
// conversion while allowing provider-specific rules on the final JSON.
func splitAudioParamOverride(info *relaycommon.RelayInfo) (map[string]any, map[string]any) {
	if len(info.ParamOverride) == 0 {
		return nil, nil
	}
	pre := make(map[string]any)
	post := make(map[string]any)
	for key, value := range info.ParamOverride {
		if key != "operations" {
			// Legacy direct values are literal object keys, not dot paths.
			field := strings.ToLower(strings.TrimSpace(key))
			if _, ok := openAIAudioRequestFields[field]; ok {
				pre[key] = value
			} else {
				post[key] = value
			}
			continue
		}

		var operations []any
		switch typed := value.(type) {
		case []any:
			operations = typed
		case []map[string]any:
			operations = make([]any, len(typed))
			for index := range typed {
				operations[index] = typed[index]
			}
		default:
			post[key] = value
			continue
		}

		var preOperations []any
		var postOperations []any
		for _, raw := range operations {
			operation, ok := raw.(map[string]any)
			if ok && audioOperationTargetsOpenAI(operation) {
				preOperations = append(preOperations, raw)
			} else {
				postOperations = append(postOperations, raw)
			}
		}
		if len(preOperations) > 0 {
			pre[key] = preOperations
		}
		if len(postOperations) > 0 {
			post[key] = postOperations
		}
	}
	return pre, post
}

func prepareAudioSpeechBody(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.Adaptor, request *dto.AudioRequest) (io.Reader, *types.NewAPIError) {
	jsonData, err := common.Marshal(request)
	if err != nil {
		return nil, newConvertRequestFailedError(c, info, err)
	}

	// Outbound runs once on the OpenAI body, preserving the original audio
	// plugin contract. Provider-specific JSON changes belong to operations.
	jsonData, apiErr := requestplugin.Outbound(c, info, jsonData)
	if apiErr != nil {
		return nil, apiErr
	}

	preOverride := map[string]any(nil)
	postOverride := info.ParamOverride
	converter, hasProviderConversion := adaptor.(audioSpeechRequestConverter)
	if hasProviderConversion {
		preOverride, postOverride = splitAudioParamOverride(info)
	}
	if len(preOverride) > 0 {
		jsonData, err = relaycommon.ApplyParamOverrideMapWithRelayInfo(jsonData, info, preOverride)
		if err != nil {
			return nil, newAPIErrorFromParamOverride(err)
		}
	}
	preOverrideAudit := append([]string(nil), info.ParamOverrideAudit...)

	if hasProviderConversion {
		updatedRequest := &dto.AudioRequest{}
		if err = common.Unmarshal(jsonData, updatedRequest); err != nil {
			return nil, newConvertRequestFailedError(c, info, err)
		}
		*request = *updatedRequest

		var reader io.Reader
		reader, err = converter.ConvertAudioSpeechRequest(c, info, *request)
		if err != nil {
			return nil, newConvertRequestFailedError(c, info, err)
		}
		if reader == nil {
			return nil, nil
		}
		jsonData, err = io.ReadAll(reader)
		if err != nil {
			return nil, types.NewError(
				fmt.Errorf("error reading converted audio speech request: %w", err),
				types.ErrorCodeConvertRequestFailed,
				types.ErrOptionWithSkipRetry(),
			)
		}
	}

	if len(postOverride) > 0 {
		jsonData, err = relaycommon.ApplyParamOverrideMapWithRelayInfo(jsonData, info, postOverride)
		if err != nil {
			return nil, newAPIErrorFromParamOverride(err)
		}
	}
	if len(preOverride) > 0 && len(postOverride) > 0 {
		info.ParamOverrideAudit = append(preOverrideAudit, info.ParamOverrideAudit...)
	}
	if apiErr = requestplugin.Egress(c, info, jsonData); apiErr != nil {
		return nil, apiErr
	}
	return bytes.NewReader(jsonData), nil
}

func AudioHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	audioReq, ok := info.Request.(*dto.AudioRequest)
	if !ok {
		return types.NewError(errors.New("invalid request type"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	request, err := common.DeepCopy(audioReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to AudioRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)

	var ioReader io.Reader
	if info.RelayMode == relayconstant.RelayModeAudioSpeech {
		ioReader, newAPIError = prepareAudioSpeechBody(c, info, adaptor, request)
		if newAPIError != nil {
			return newAPIError
		}
	} else {
		ioReader, err = adaptor.ConvertAudioRequest(c, info, *request)
		if err != nil {
			return newConvertRequestFailedError(c, info, err)
		}
	}

	resp, err := adaptor.DoRequest(c, info, ioReader)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}
	statusCodeMappingStr := c.GetString("status_code_mapping")

	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		if httpResp.StatusCode != http.StatusOK {
			newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
			// reset status code 重置状态码
			service.ResetStatusCode(newAPIError, statusCodeMappingStr)
			return newAPIError
		}
	}

	usage, newAPIError := adaptor.DoResponse(c, httpResp, info)
	if newAPIError != nil {
		// reset status code 重置状态码
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}
	if usage.(*dto.Usage).CompletionTokenDetails.AudioTokens > 0 || usage.(*dto.Usage).PromptTokensDetails.AudioTokens > 0 {
		service.PostAudioConsumeQuota(c, info, usage.(*dto.Usage), nil)
	} else {
		service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), nil)
	}

	return nil
}
