package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/server/service"
)

func PostImportLink(ctx *gin.Context) {
	var req struct {
		URL string `json:"url"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		common.ResponseError(ctx, logError("invalid import link request"))
		return
	}
	link, err := service.ParseImportLink(req.URL)
	if err != nil {
		common.ResponseError(ctx, logError(err))
		return
	}
	common.ResponseSuccess(ctx, link)
}

func PostImportPreview(ctx *gin.Context) {
	// Allow JSON escaping of a bounded text body plus the request envelope.
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 6*service.MaxOutboundJSON+4096)
	var req service.ImportRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		common.Response(ctx, common.FAIL, "json_invalid")
		return
	}
	preview, err := service.PreviewImport(req)
	if err != nil {
		common.ResponseError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, preview)
}

func PostImport(ctx *gin.Context) {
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

	var req service.ImportRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		common.ResponseError(ctx, logError("invalid import request"))
		return
	}
	result, err := service.ImportProfile(req)
	if err != nil {
		common.ResponseError(ctx, logError(err))
		return
	}
	data := touchData()
	data["importResult"] = result
	common.ResponseSuccess(ctx, data)
}

func PostNodeChecks(ctx *gin.Context) {
	var req service.NodeCheckRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		common.ResponseError(ctx, logError("invalid node checks request"))
		return
	}
	page, err := service.CheckNodes(req)
	if err != nil {
		common.ResponseError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, page)
}
