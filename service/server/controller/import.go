package controller

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/infra/dataStructure/lru"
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

// Keep a small receipt instead of a complete (and potentially stale) list
// of nodes. Routine polling must not evict a just-completed import from
// the shared ten-response cache before the browser has time to retry.
type importReceipt struct {
	digest  [sha256.Size]byte
	result  service.ImportResult
	expires time.Time
}

var importReceipts = lru.New(lru.FixedLength, 128)

func PostImport(ctx *gin.Context) {
	// ReqCache serializes duplicate requests and scopes the key to the
	// authenticated credential, method and URL.
	key := ctx.GetString(common.RequestCacheContextKey)
	ctx.Set(common.RequestCacheContextKey, "")
	var req service.ImportRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		common.ResponseError(ctx, logError("invalid import request"))
		return
	}
	var digest [sha256.Size]byte
	if key != "" {
		h := sha256.New()
		if err := json.NewEncoder(h).Encode(req); err != nil {
			common.ResponseError(ctx, err)
			return
		}
		h.Sum(digest[:0])
		if prior, ok := importReceipts.Get(key).(importReceipt); ok && time.Now().Before(prior.expires) {
			if prior.digest != digest {
				common.ResponseError(ctx, logError("request id already used for a different import"))
				return
			}
			respondImport(ctx, prior.result)
			return
		}
	}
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

	result, err := service.ImportProfileContext(ctx.Request.Context(), req)
	if err != nil {
		common.ResponseError(ctx, logError(err))
		return
	}
	if key != "" {
		importReceipts.Insert(key, importReceipt{digest: digest, result: result, expires: time.Now().Add(15 * time.Minute)})
	}
	respondImport(ctx, result)
}

func respondImport(ctx *gin.Context, result service.ImportResult) {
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
