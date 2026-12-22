package router

import (
	"database/sql"
	"net/http"

	"observability/traces/handler"
	"observability/traces/middleware"
	"observability/traces/telemetry"
)

// New 注册路由与中间件，返回可直接 ListenAndServe 的 http.Handler。
// 顺序：TracingMiddleware（建 root span + 带 trace_id 的 logger）→ AccessLogMiddleware
// （补 request_id、记录状态码/耗时/大小）→ mux。
func New(db *sql.DB) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", handler.Health)
	mux.HandleFunc("GET /api/order", handler.Order(db))
	return telemetry.TracingMiddleware(middleware.AccessLogMiddleware(mux))
}
