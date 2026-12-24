package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type ctxKey int

const loggerKey ctxKey = iota

// LoggerFrom 取请求级 logger（已带 trace_id/request_id）。
func LoggerFrom(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(loggerKey).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

// 仅 logs 阶段：没有真实 trace，用随机 trace_id 占位，接入 Traces 后改为读取 OTel span。
func newID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// AccessLog 为每个请求生成 trace_id/request_id，写响应头并记录一条 http.access 日志。
func AccessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		traceID, requestID := newID(16), newID(6)
		logger := slog.Default().With("trace_id", traceID, "request_id", requestID)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), loggerKey, logger))
		c.Header("X-Trace-ID", traceID)
		c.Header("X-Request-ID", requestID)

		c.Next()

		logger.Info("http.access",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
			"body_size", c.Writer.Size(),
			"latency_ms", float64(time.Since(start).Microseconds())/1000.0,
			"client_ip", clientIP(c.Request),
		)
	}
}
