package controller

import (
	"time"

	"github.com/gin-gonic/gin"
	jsoniter "github.com/json-iterator/go"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/server/service"
)

func GetPingLatency(ctx *gin.Context) {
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

	var wt []*configure.Which
	err := jsoniter.Unmarshal([]byte(ctx.Query("whiches")), &wt)
	if err != nil {
		common.ResponseError(ctx, logError("bad request"))
		return
	}
	wt, err = service.PingAtRevision(ctx.Request.Context(), wt, time.Second, ctx.Query("revision"))
	if err != nil {
		common.ResponseError(ctx, logError(err))
		return
	}
	common.ResponseSuccess(ctx, gin.H{
		"whiches": wt,
	})
}

func GetHttpLatency(ctx *gin.Context) {
	var req struct {
		Whiches  []*configure.Which `json:"whiches"`
		TestURL  string             `json:"testUrl"`
		Revision string             `json:"revision"`
	}
	var err error
	if ctx.Request.Method == "POST" {
		err = ctx.ShouldBindJSON(&req)
	} else {
		err = jsoniter.Unmarshal([]byte(ctx.Query("whiches")), &req.Whiches)
		req.TestURL = ctx.Query("testUrl")
		req.Revision = ctx.Query("revision")
	}
	if err != nil {
		common.ResponseError(ctx, logError("bad request"))
		return
	}
	wt, skipped, err := service.TestHTTPAtRevision(ctx.Request.Context(), req.Whiches, 8*time.Second, 32, false, req.TestURL, req.Revision)
	if err != nil {
		common.ResponseError(ctx, logError(err))
		return
	}
	common.ResponseSuccess(ctx, gin.H{"whiches": wt, "skipped": skipped})
}

func GetDiagnosticTargets(ctx *gin.Context) {
	common.ResponseSuccess(ctx, gin.H{"udpTarget": service.UDPTestResolver, "udpDomain": service.UDPTestDomain, "exitIP": service.ExitIPTarget()})
}

func PostExitIP(ctx *gin.Context) {
	// The result belongs only to the open dialog, not the retry cache.
	ctx.Set(common.RequestCacheContextKey, "")
	ctx.Header("Cache-Control", "no-store")
	var req service.ExitIPRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		common.Response(ctx, common.FAIL, "exit_choice")
		return
	}
	result, err := service.QueryExitIP(ctx.Request.Context(), req)
	if err != nil {
		common.ResponseError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, result)
}

func PostUDPLatency(ctx *gin.Context) {
	var req struct {
		Whiches  []*configure.Which `json:"whiches"`
		Revision string             `json:"revision"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		common.ResponseError(ctx, logError("invalid UDP test request"))
		return
	}
	report, err := service.TestUDPLatency(ctx.Request.Context(), req.Whiches, req.Revision)
	if err != nil {
		common.ResponseError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, report)
}
