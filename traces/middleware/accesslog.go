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

	"observability/traces/telemetry"
)

// LoggerFrom 返回当前请求的 logger；trace_id / span_id 由 telemetry.TracingMiddleware 绑定。
func LoggerFrom(ctx context.Context) *slog.Logger {
	return telemetry.LoggerFrom(ctx)
}

// newID 只用于生成请求级 request_id；trace_id 已改为从真实 OTel span context 取，不再随机生成。
func newID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.bytes += n
	return n, err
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

// AccessLogMiddleware 给每个请求补上 request_id，并在请求结束时打 access log。
// 它必须跑在 TracingMiddleware 里面：那时候 logger 已经带上真实的 trace_id / span_id。
func AccessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		requestID := newID(6)

		logger := telemetry.LoggerFrom(r.Context()).With("request_id", requestID)
		ctx := telemetry.WithLogger(r.Context(), logger)

		w.Header().Set("X-Request-ID", requestID)

		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r.WithContext(ctx))

		logger.Info("http.access",
			"method", r.Method,
			"path", r.URL.Path,
			"status", sw.status,
			"body_size", sw.bytes,
			"latency_ms", float64(time.Since(start).Microseconds())/1000.0,
			"client_ip", clientIP(r),
		)
	})
}
