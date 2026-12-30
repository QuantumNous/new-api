package controller

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

type userGroupRatioOverrideInput struct {
	UserID int     `json:"user_id"`
	Ratio  float64 `json:"ratio"`
}

type userGroupRatioOverrideView struct {
	UserID       int     `json:"user_id"`
	BillingGroup string  `json:"billing_group"`
	Ratio        float64 `json:"ratio"`
	Email        string  `json:"email"`
	Username     string  `json:"username"`
	DisplayName  string  `json:"display_name"`
	Status       int     `json:"status"`
	UpdatedAt    int64   `json:"updated_at"`
}

func validateBillingGroupOverride(group string) string {
	return strings.TrimSpace(group)
}

func requireBillingGroupOverrideGroup(c *gin.Context) (string, bool) {
	group := validateBillingGroupOverride(c.Param("group"))
	if group == "" || !ratio_setting.ContainsGroupRatio(group) {
		common.ApiErrorMsg(c, "billing group not found")
		return "", false
	}
	return group, true
}

func GetUserGroupRatioOverrides(c *gin.Context) {
	group, ok := requireBillingGroupOverrideGroup(c)
	if !ok {
		return
	}
	overrides, err := model.ListUserGroupRatioOverrides(group)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	ids := make([]int, 0, len(overrides))
	for _, override := range overrides {
		ids = append(ids, override.UserID)
	}
	users := make([]model.User, 0, len(ids))
	if len(ids) > 0 {
		if err := model.DB.Select("id", "email", "username", "display_name", "status").Where("id IN ?", ids).Find(&users).Error; err != nil {
			common.ApiError(c, err)
			return
		}
	}
	userByID := make(map[int]model.User, len(users))
	for _, user := range users {
		userByID[user.Id] = user
	}
	result := make([]userGroupRatioOverrideView, 0, len(overrides))
	for _, override := range overrides {
		user := userByID[override.UserID]
		result = append(result, userGroupRatioOverrideView{
			UserID:       override.UserID,
			BillingGroup: override.BillingGroup,
			Ratio:        override.Ratio,
			Email:        user.Email,
			Username:     user.Username,
			DisplayName:  user.DisplayName,
			Status:       user.Status,
			UpdatedAt:    override.UpdatedAt,
		})
	}
	common.ApiSuccess(c, result)
}

func ReplaceUserGroupRatioOverrides(c *gin.Context) {
	group, ok := requireBillingGroupOverrideGroup(c)
	if !ok {
		return
	}
	var request struct {
		Entries []userGroupRatioOverrideInput `json:"entries"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}

	seen := make(map[int]struct{}, len(request.Entries))
	ids := make([]int, 0, len(request.Entries))
	overrides := make([]model.UserGroupRatioOverride, 0, len(request.Entries))
	for _, entry := range request.Entries {
		if entry.UserID <= 0 {
			common.ApiErrorMsg(c, "invalid user id")
			return
		}
		if _, exists := seen[entry.UserID]; exists {
			common.ApiErrorMsg(c, "duplicate user id")
			return
		}
		if math.IsNaN(entry.Ratio) || math.IsInf(entry.Ratio, 0) || entry.Ratio < 0 {
			common.ApiErrorMsg(c, "invalid ratio")
			return
		}
		seen[entry.UserID] = struct{}{}
		ids = append(ids, entry.UserID)
		overrides = append(overrides, model.UserGroupRatioOverride{
			UserID:       entry.UserID,
			BillingGroup: group,
			Ratio:        entry.Ratio,
		})
	}

	if len(ids) > 0 {
		var count int64
		if err := model.DB.Model(&model.User{}).Where("id IN ?", ids).Count(&count).Error; err != nil {
			common.ApiError(c, err)
			return
		}
		if count != int64(len(ids)) {
			common.ApiErrorMsg(c, "user not found")
			return
		}
	}
	if err := model.ReplaceUserGroupRatioOverrides(group, overrides); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"group": group, "count": len(overrides)})
}

func DeleteUserGroupRatioOverride(c *gin.Context) {
	group, ok := requireBillingGroupOverrideGroup(c)
	if !ok {
		return
	}
	userID, err := strconv.Atoi(c.Param("user_id"))
	if err != nil || userID <= 0 {
		if err == nil {
			err = errors.New("invalid user id")
		}
		common.ApiError(c, err)
		return
	}
	if err := model.DeleteUserGroupRatioOverride(userID, group); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}
