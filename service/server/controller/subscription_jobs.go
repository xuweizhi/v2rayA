package controller

import (
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/server/service"
)

func writeUpdate(ctx *gin.Context, status service.SubscriptionUpdateStatus, err error) {
	if err != nil {
		common.ResponseError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, status)
}

func StartSubscriptionUpdate(ctx *gin.Context) {
	var req service.SubscriptionUpdateRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		common.ResponseError(ctx, errors.New("invalid subscription update request"))
		return
	}
	status, err := service.StartSubscriptionUpdate(ctx.GetString("Name"), req)
	writeUpdate(ctx, status, err)
}
func ListSubscriptionUpdates(ctx *gin.Context) {
	common.ResponseSuccess(ctx, gin.H{"jobs": service.SubscriptionUpdates(ctx.GetString("Name"))})
}
func GetSubscriptionUpdate(ctx *gin.Context) {
	status, err := service.SubscriptionUpdate(ctx.GetString("Name"), ctx.Param("id"))
	writeUpdate(ctx, status, err)
}
func CancelSubscriptionUpdate(ctx *gin.Context) {
	status, err := service.CancelSubscriptionUpdate(ctx.GetString("Name"), ctx.Param("id"))
	writeUpdate(ctx, status, err)
}

func RetrySubscriptionProbes(ctx *gin.Context) {
	status, err := service.RetrySubscriptionProbes(ctx.GetString("Name"), ctx.Param("id"))
	writeUpdate(ctx, status, err)
}
