package common

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/v2rayA/v2rayA/infra/dataStructure/lru"
)

type Code string

type Resp struct {
	Status int
	Body   gin.H
}

var RespCache = lru.New(lru.FixedLength, 10)

const (
	SUCCESS                = "SUCCESS"
	FAIL                   = "FAIL"
	UNAUTHORIZED           = "UNAUTHORIZED"
	RequestIdHeader        = "X-V2raya-Request-Id"
	ResponseSuccessKey     = "v2raya.response-success"
	RequestCacheContextKey = "v2raya.request-cache-key"
)

// 当code为FAIL时，data为string类型返回给前端的消息
func Response(ctx *gin.Context, code Code, data interface{}) (status int, body gin.H) {
	// Only authenticated requests admitted by ReqCache may use response caching.
	if reqId := ctx.GetString(RequestCacheContextKey); reqId != "" {
		if resp := RespCache.Get(reqId); resp != nil {
			resp, ok := resp.(Resp)
			if !ok {
				ctx.JSON(http.StatusInternalServerError, gin.H{
					"code":    FAIL,
					"message": "internal cache error",
					"data":    nil,
				})
				return http.StatusInternalServerError, nil
			}
			ctx.JSON(resp.Status, resp.Body)
			return resp.Status, resp.Body
		}
		defer func() {
			if code == FAIL && ctx.Request.Context().Err() != nil {
				return // a canceled, uncommitted request can be retried
			}
			RespCache.Insert(reqId, Resp{
				Status: status,
				Body:   body,
			})
		}()
	}
	status = http.StatusOK
	if code == UNAUTHORIZED {
		code = FAIL
		status = http.StatusUnauthorized
	}
	if code == FAIL {
		switch data.(type) {
		case string:
			data = data.(string)
			body = gin.H{
				"code":    code,
				"message": data,
				"data":    nil,
			}
		default:
			body = gin.H{
				"code":    code,
				"message": nil,
				"data":    data,
			}
		}
		ctx.JSON(status, body)
		return status, body
	}
	ctx.Set(ResponseSuccessKey, code == SUCCESS)
	body = gin.H{
		"code":    code,
		"message": nil,
		"data":    data,
	}
	ctx.JSON(status, body)
	return status, body
}

func ResponseError(ctx *gin.Context, err error) {
	Response(ctx, FAIL, err.Error())
}
func ResponseSuccess(ctx *gin.Context, data interface{}) {
	Response(ctx, SUCCESS, data)
}
