package handler

import (
	"github.com/gin-gonic/gin"

	"observability/metrics/common"
	"observability/metrics/middleware"
	"observability/metrics/query"
)

type Handler struct{ q *query.Query }

func New(q *query.Query) *Handler { return &Handler{q: q} }

// fail 统一记录错误日志（带 trace_id/request_id）并输出统一错误响应。
func (h *Handler) fail(c *gin.Context, err error) {
	middleware.LoggerFrom(c.Request.Context()).Error("request failed", "err", err.Error())
	common.Fail(c, err)
}

func (h *Handler) Health(c *gin.Context) {
	common.OK(c, gin.H{"status": "ok"})
}
