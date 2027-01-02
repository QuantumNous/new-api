package controller

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// GetGeneration returns the cost of one finished request of the caller, looked up by the
// "id" of its response (msg_..., chatcmpl-..., resp_...) or by its X-Oneapi-Request-Id.
// The shape follows OpenRouter's GET /api/v1/generation; total_cost is in USD.
func GetGeneration(c *gin.Context) {
	id := strings.TrimSpace(c.Query("id"))
	if id == "" || len(id) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": types.OpenAIError{
			Message: i18n.T(c, i18n.MsgGenerationIdRequired),
			Type:    "invalid_request_error",
			Param:   "id",
			Code:    "invalid_generation_id",
		}})
		return
	}
	log, err := model.GetConsumeLogByGenerationId(c.GetInt("id"), id)
	if err != nil {
		common.SysError(common.LogText("failed to get generation: %s", err.Error()))
		c.JSON(http.StatusInternalServerError, gin.H{"error": types.OpenAIError{
			Message: i18n.T(c, i18n.MsgDatabaseError),
			Type:    "server_error",
			Code:    "database_error",
		}})
		return
	}
	if log == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": types.OpenAIError{
			Message: i18n.T(c, i18n.MsgGenerationNotFound),
			Type:    "invalid_request_error",
			Param:   "id",
			Code:    "generation_not_found",
		}})
		return
	}
	responseId := log.ResponseId
	if responseId == "" {
		responseId = id
	}
	quota := log.Quota
	if taskId := gjson.Get(log.Other, "task_id").String(); taskId != "" {
		// a task is charged again when it completes, in logs that carry its task id
		charged, ok, err := model.GetTaskChargedQuota(log.UserId, taskId, log.CreatedAt)
		if err != nil {
			// The submission quota alone may not be what the task was charged.
			common.SysError(common.LogText("failed to get the task charge: %s", err.Error()))
			c.JSON(http.StatusInternalServerError, gin.H{"error": types.OpenAIError{
				Message: i18n.T(c, i18n.MsgDatabaseError),
				Type:    "server_error",
				Code:    "database_error",
			}})
			return
		}
		if ok {
			quota = charged
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"id":                responseId,
		"request_id":        log.RequestId,
		"model":             log.ModelName,
		"created_at":        log.CreatedAt,
		"streamed":          log.IsStream,
		"generation_time":   log.UseTime,
		"tokens_prompt":     log.PromptTokens,
		"tokens_completion": log.CompletionTokens,
		"total_cost":        float64(quota) / common.QuotaPerUnit,
	}})
}
