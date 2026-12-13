package controller

import (
	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset/dat"
	"github.com/v2rayA/v2rayA/server/service"
)

func PutGFWList(ctx *gin.Context) {
	var data struct {
		DownloadLink string `json:"downloadLink"`
	}
	err := ctx.ShouldBindJSON(&data)
	if err != nil {
		common.ResponseError(ctx, logError("bad request"))
		return
	}
	localGFWListVersion, err := service.UpdateGFWList(ctx.Request.Context(), data.DownloadLink)
	if err != nil {
		common.ResponseError(ctx, logError(err))
		return
	}
	common.ResponseSuccess(ctx, gin.H{
		"localGFWListVersion": localGFWListVersion,
	})
}

func DeleteGFWList(ctx *gin.Context) {
	err := service.WithMembershipLock(dat.DeleteGFWList)
	if err != nil {
		common.ResponseError(ctx, logError(err))
		return
	}
	common.ResponseSuccess(ctx, gin.H{})
}
