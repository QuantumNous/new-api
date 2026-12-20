package controller

import (
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
)

// 桌面客户端试用奖励接口。全部只认 desktop_device 会话；错误码是稳定字符
// 串，客户端据此展示文案，不透传内部错误。

// GetDesktopRewards 返回当前活动与两档奖励的状态快照。
func GetDesktopRewards(c *gin.Context) {
	setAuthNoStore(c)
	identity, ok := middleware.GetDesktopSessionAuthIdentity(c)
	if !ok {
		writeDesktopSessionRequired(c)
		return
	}
	view, err := service.DesktopRewardOverview(identity.UserID, time.Now())
	if err != nil {
		writeDesktopRewardError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": view})
}

// ClaimDesktopReward 领取一档奖励。开启挑战签名校验时必须带有效的
// X-Desktop-Attestation 头；签名错误返回 400，资格与身份问题返回各自错误
// 码，成功返回入账后的新余额。
func ClaimDesktopReward(c *gin.Context) {
	setAuthNoStore(c)
	identity, ok := middleware.GetDesktopSessionAuthIdentity(c)
	if !ok {
		writeDesktopSessionRequired(c)
		return
	}
	stage := c.Param("stage")
	if !setting.DesktopRewardStageExists(stage) {
		writeDesktopRewardError(c, &service.DesktopRewardError{Code: "reward_unknown"})
		return
	}
	if setting.SanitizedDesktopRewardsSetting().RequireAttestation {
		if err := service.ConsumeDesktopRewardAttestation(
			c.GetHeader(service.DesktopRewardAttestationHeader),
			identity,
			service.DesktopRewardClaimPurpose(stage),
		); err != nil {
			writeDesktopRewardError(c, err)
			return
		}
	}
	view, err := service.ClaimDesktopRewardForStage(stage, identity, time.Now())
	if err != nil {
		writeDesktopRewardError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": view})
}

// CreateDesktopRewardAttestation 发放一次挑战签名的 nonce。
func CreateDesktopRewardAttestation(c *gin.Context) {
	setAuthNoStore(c)
	identity, ok := middleware.GetDesktopSessionAuthIdentity(c)
	if !ok {
		writeDesktopSessionRequired(c)
		return
	}
	view, err := service.IssueDesktopRewardAttestation(identity)
	if err != nil {
		writeDesktopRewardError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": view})
}

func writeDesktopRewardError(c *gin.Context, err error) {
	var flowErr *service.DesktopRewardError
	if !errors.As(err, &flowErr) {
		flowErr = &service.DesktopRewardError{Code: "temporarily_unavailable", Cause: err}
	}
	status := service.DesktopRewardHTTPStatus(flowErr.Code)
	if status >= 500 {
		common.SysError(common.LogText("desktop reward request failed: %s", err.Error()))
	}
	c.JSON(status, gin.H{"success": false, "code": flowErr.Code})
}
