package controller

import (
	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/touch"
	"github.com/v2rayA/v2rayA/server/service"
)

/*修改Remarks*/
func PatchSubscription(ctx *gin.Context) {
	updatingMu.Lock()
	if updating {
		common.ResponseError(ctx, processingErr)
		updatingMu.Unlock()
		return
	}
	updating = true
	updatingMu.Unlock()
	defer func() { updatingMu.Lock(); updating = false; updatingMu.Unlock() }()

	var data struct {
		Subscription touch.Subscription `json:"subscription"`
	}
	err := ctx.ShouldBindJSON(&data)
	s := data.Subscription
	index := s.ID - 1
	if err != nil || s.TYPE != configure.SubscriptionType || index < 0 || index >= configure.GetLenSubscriptions() {
		common.ResponseError(ctx, logError("bad request"))
		return
	}
	err = service.ModifySubscriptionContext(ctx.Request.Context(), s)
	if err != nil {
		common.ResponseError(ctx, logError(service.SubscriptionUpdateError(err, true)))
		return
	}
	getTouch(ctx)
}

/*更新订阅*/
func PutSubscription(ctx *gin.Context) {
	var data struct {
		configure.Which
		SourceID int64 `json:"sourceID"`
	}
	err := ctx.ShouldBindJSON(&data)
	index := data.ID - 1
	if err != nil || data.TYPE != configure.SubscriptionType || index < 0 || index >= configure.GetLenSubscriptions() {
		common.ResponseError(ctx, logError("bad request: ID exceed range"))
		return
	}
	err = service.UpdateSubscriptionContext(ctx.Request.Context(), index, data.SourceID, false)
	if err != nil {
		common.ResponseError(ctx, logError(service.SubscriptionUpdateError(err, false)))
		return
	}
	getTouch(ctx)
}

func PostSubscriptionFilterPreview(ctx *gin.Context) {
	var data struct {
		ID    int                         `json:"id"`
		Extra configure.SubscriptionExtra `json:"extra"`
	}
	if err := ctx.ShouldBindJSON(&data); err != nil {
		common.ResponseError(ctx, err)
		return
	}
	total, matched, err := service.PreviewSubscriptionFilter(data.ID, data.Extra)
	if err != nil {
		common.ResponseError(ctx, err)
		return
	}
	common.ResponseSuccess(ctx, gin.H{"total": total, "matched": matched})
}
