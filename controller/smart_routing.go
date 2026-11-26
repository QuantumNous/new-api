package controller

import (
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type resetSmartRoutingHealthRequest struct {
	ChannelID int    `json:"channel_id"`
	Model     string `json:"model"`
}

func GetSmartRoutingHealth(c *gin.Context) {
	items := service.GetSmartRouteHealthSnapshot()
	for i := range items {
		if ch, err := model.CacheGetChannel(items[i].ChannelID); err == nil && ch != nil {
			items[i].ChannelName = ch.Name
		}
	}
	common.ApiSuccess(c, items)
}

func ResetSmartRoutingHealth(c *gin.Context) {
	var req resetSmartRoutingHealthRequest
	if c.Request.Body != nil {
		if err := common.DecodeJson(c.Request.Body, &req); err != nil && !errors.Is(err, io.EOF) {
			common.ApiError(c, err)
			return
		}
	}
	if req.ChannelID <= 0 {
		if rawID := strings.TrimSpace(c.Query("channel_id")); rawID != "" {
			parsedID, err := strconv.Atoi(rawID)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			req.ChannelID = parsedID
		}
	}
	if req.Model == "" {
		req.Model = strings.TrimSpace(c.Query("model"))
	}

	cleared := service.ResetSmartRouteChannelHealth(req.ChannelID, req.Model)
	common.ApiSuccess(c, gin.H{"cleared": cleared})
}
