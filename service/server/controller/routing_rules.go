package controller

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/server/service"
)

func GetRoutingRules(ctx *gin.Context) {
	common.ResponseSuccess(ctx, service.GetRoutingRules())
}

func PutRoutingRules(ctx *gin.Context) {
	var req struct {
		Rules    []configure.RoutingRuleItem `json:"rules"`
		Revision string                      `json:"revision"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil || req.Rules == nil || req.Revision == "" {
		common.ResponseError(ctx, errors.New("expected a rules array and its revision"))
		return
	}
	state, err := service.UpdateRoutingRules(req.Rules, req.Revision)
	if err != nil {
		routingSettingsError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, state)
}

func routingSettingsError(ctx *gin.Context, err error) {
	if errors.Is(err, service.ErrRoutingRulesChanged) {
		ctx.JSON(http.StatusConflict, gin.H{"code": common.FAIL, "data": nil, "message": err.Error()})
		return
	}
	common.ResponseError(ctx, logError(err))
}
