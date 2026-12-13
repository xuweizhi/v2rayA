package controller

import (
	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/touch"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/server/service"
)

func GetTouch(ctx *gin.Context) {
	updatingMu.Lock()
	if updating {
		common.ResponseError(ctx, processingErr)
		updatingMu.Unlock()
		return
	}
	updatingMu.Unlock()
	defer func() {
		updatingMu.Lock()
		updatingMu.Unlock()
	}()
	getTouch(ctx)

}
func getTouch(ctx *gin.Context) {
	common.ResponseSuccess(ctx, touchData())
}

func touchData() gin.H {
	// Keep the rows, their revision and the selected group members consistent
	// even when a background subscription job publishes between DB reads.
	var data gin.H
	service.WithMembershipLock(func() error {
		data = gin.H{
			"running":       v2ray.ProcessManager.ServiceRunning(),
			"networkPaused": v2ray.ProcessManager.NetworkPaused(),
			"touch":         touch.GenerateTouch(),
		}
		return nil
	})
	return data
}

func DeleteTouch(ctx *gin.Context) {
	updatingMu.Lock()
	if updating {
		common.ResponseError(ctx, processingErr)
		updatingMu.Unlock()
		return
	}
	updating = true
	updatingMu.Unlock()
	defer func() {
		updatingMu.Lock()
		updating = false
		updatingMu.Unlock()
	}()

	var req struct {
		configure.Whiches
		Revision string `json:"revision"`
	}
	err := ctx.ShouldBindJSON(&req)
	if err != nil {
		common.ResponseError(ctx, logError("bad request"))
		return
	}
	err = service.DeleteWhichAtRevision(req.Get(), req.Revision)
	if err != nil {
		common.ResponseError(ctx, logError(err))
		return
	}
	getTouch(ctx)
}
