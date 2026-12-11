package controller

import (
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db"
)

func GetTrafficHistory(ctx *gin.Context) {
	hours := 24
	switch ctx.DefaultQuery("range", "24h") {
	case "24h":
	case "7d":
		hours = 7 * 24
	default:
		common.ResponseError(ctx, errors.New("range must be 24h or 7d"))
		return
	}
	window, err := db.TrafficHistory.Window(time.Now(), hours)
	if err != nil {
		common.ResponseError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, window)
}

func PutTrafficHistorySettings(ctx *gin.Context) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil || req.Enabled == nil {
		common.ResponseError(ctx, errors.New("expected a boolean enabled setting"))
		return
	}
	if err := db.TrafficHistory.SetEnabled(*req.Enabled); err != nil {
		common.ResponseError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, gin.H{"enabled": *req.Enabled})
}
