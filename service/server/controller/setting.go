package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"github.com/v2rayA/v2rayA/server/service"
)

func GetSetting(ctx *gin.Context) {
	s := service.GetSetting()
	var localGFWListVersion string
	t, err := asset.GetGFWListModTime()
	if err == nil {
		localGFWListVersion = t.Local().Format("2006-01-02")
	}
	common.ResponseSuccess(ctx, gin.H{
		"setting":              s,
		"systemResolverStatus": v2ray.SystemResolverStatus(),
		"pendingRuleChanges":   v2ray.ProcessManager.GetRunningTemplate().HasPendingRuleChanges(),
		"localGFWListVersion":  localGFWListVersion,
	})
}

func PutSetting(ctx *gin.Context) {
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

	var data json.RawMessage
	if err := ctx.ShouldBindJSON(&data); err != nil {
		common.ResponseError(ctx, fmt.Errorf("invalid settings request"))
		return
	}
	if ctx.Request.Method == http.MethodPatch {
		novice, err := service.PatchSetting(data)
		if err != nil {
			settingSaveError(ctx, err)
			return
		}
		common.ResponseSuccess(ctx, gin.H{"novice": novice, "systemResolverStatus": v2ray.SystemResolverStatus()})
		return
	}
	if err := service.ReplaceSetting(data); err != nil {
		settingSaveError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, nil)
}

// Keep the legacy error message for older clients. A new settings dialog
// also needs the actual policy and service state after a failed release.
func settingSaveError(ctx *gin.Context, err error) {
	if errors.Is(err, v2ray.ErrResolverRecovery) {
		state := v2ray.ProcessManager.StateSince(v2ray.RuntimeSnapshot{})
		ctx.JSON(http.StatusOK, gin.H{"code": common.FAIL, "message": err.Error(), "data": gin.H{
			"systemResolverStatus": v2ray.SystemResolverStatus(),
			"preserveResolvConf":   service.GetSetting().PreserveResolvConf,
			"running":              state == "running",
			"coreState":            state,
		}})
		return
	}
	routingSettingsError(ctx, err)
}
