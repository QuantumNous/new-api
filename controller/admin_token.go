package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

type adminUserTokenRequest struct {
	Name                string `json:"name" binding:"required"`
	ExpiredTime         int64  `json:"expired_time"`
	RemainQuota         int    `json:"remain_quota"`
	UnlimitedQuota      bool   `json:"unlimited_quota"`
	ModelLimitsEnabled  bool   `json:"model_limits_enabled"`
	ModelLimits         string `json:"model_limits"`
	Group               string `json:"group"`
	AllowUserQuotaQuery *bool  `json:"allow_user_quota_query"`
}

// CreateAdminUserToken creates an API token owned by the user in the path.
// It is intentionally root-only and does not use the caller's user ID.
func CreateAdminUserToken(c *gin.Context) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var request adminUserTokenRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	request.Name = strings.TrimSpace(request.Name)
	if request.Name == "" || len(request.Name) > 50 {
		common.ApiErrorT(c, "Token name is too long")
		return
	}
	if !request.UnlimitedQuota {
		if request.RemainQuota < 0 {
			common.ApiErrorT(c, "Quota value cannot be negative")
			return
		}
		if request.RemainQuota > maxTokenQuota() {
			common.ApiErrorT(c, "Quota value exceeds valid range")
			return
		}
	}
	user, err := model.GetUserById(userID, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	maxTokens := operation_setting.GetMaxUserTokens()
	count, err := model.CountUserTokens(user.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if int(count) >= maxTokens {
		common.ApiErrorT(c, "Maximum number of tokens reached ({{max}})", map[string]any{"max": maxTokens})
		return
	}
	key, err := common.GenerateKey()
	if err != nil {
		common.ApiErrorT(c, "Failed to generate token")
		return
	}
	now := common.GetTimestamp()
	token := model.Token{
		UserId:              user.Id,
		Name:                request.Name,
		Key:                 key,
		Status:              common.TokenStatusEnabled,
		CreatedTime:         now,
		AccessedTime:        now,
		ExpiredTime:         request.ExpiredTime,
		RemainQuota:         request.RemainQuota,
		UnlimitedQuota:      request.UnlimitedQuota,
		ModelLimitsEnabled:  request.ModelLimitsEnabled,
		ModelLimits:         request.ModelLimits,
		Group:               request.Group,
		AllowUserQuotaQuery: request.AllowUserQuotaQuery == nil || *request.AllowUserQuotaQuery,
	}
	if err := token.Insert(); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"user_id":  user.Id,
		"token_id": token.Id,
		"name":     token.Name,
		"key":      key,
	})
}

// DeleteAdminToken deletes any token by ID, regardless of its owner.
func DeleteAdminToken(c *gin.Context) {
	tokenID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	token, err := model.GetTokenById(tokenID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := token.Delete(); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}
