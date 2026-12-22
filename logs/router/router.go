package router

import (
	"database/sql"
	"net/http"

	"observability/logs/handler"
	"observability/logs/middleware"
)

// New 注册路由与中间件，返回可直接 ListenAndServe 的 http.Handler。
func New(db *sql.DB) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", handler.Health)
	mux.HandleFunc("GET /api/order", handler.Order(db))
	return middleware.AccessLogMiddleware(mux)
}
