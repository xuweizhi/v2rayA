package controller

import (
	"fmt"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/pkg/util/log"
	"github.com/v2rayA/v2rayA/server/service"
)

// Revision is a request precondition. It must never be stored as part of a
// connection or included in identity comparisons. Older clients may omit it.
type connectionRequest struct {
	configure.Which
	Revision string `json:"revision"`
}

func PostConnection(ctx *gin.Context) {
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

	var req connectionRequest
	err := ctx.ShouldBindJSON(&req)
	if err != nil {
		common.ResponseError(ctx, logError("bad request"))
		return
	}
	err = service.ConnectAtRevision(&req.Which, req.Revision)
	if err == service.ErrPreviewChanged {
		common.ResponseError(ctx, err)
		return
	}
	if err != nil {
		log.Warn("PostConnection: %v", err)
		common.ResponseError(ctx, logError(fmt.Errorf("failed to connect: %w", err)))
		return
	}
	getTouch(ctx)
}

func DeleteConnection(ctx *gin.Context) {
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

	var req connectionRequest
	err := ctx.ShouldBindJSON(&req)
	if err != nil {
		common.ResponseError(ctx, logError("bad request"))
		return
	}
	err = service.DisconnectAtRevision(req.Which, false, req.Revision)
	if err != nil {
		common.ResponseError(ctx, logError(err))
		return
	}
	getTouch(ctx)
}

func PostV2ray(ctx *gin.Context) {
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

	err := service.StartV2ray()
	if err != nil {
		common.ResponseError(ctx, logError(fmt.Errorf("failed to start v2ray-core: %w", err)))
		return
	}
	getTouch(ctx)
}

func DeleteV2ray(ctx *gin.Context) {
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

	err := service.StopV2ray()
	if err != nil {
		common.ResponseError(ctx, logError(fmt.Errorf("failed to stop v2ray-core: %w", err)))
		return
	}
	getTouch(ctx)
}

// GetConnections returns the recent connection events parsed from core logs.
func GetConnections(ctx *gin.Context) {
	limit, _ := strconv.Atoi(ctx.Query("limit"))
	connections := v2ray.GetRecentConnections(limit)
	common.ResponseSuccess(ctx, gin.H{
		"connections": connections,
	})
}
