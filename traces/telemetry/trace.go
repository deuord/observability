package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type loggerKey struct{}

// LoggerFrom 取出绑定了真实 trace_id / span_id 的 logger。
func LoggerFrom(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

// NewTracerProvider 建立 OTLP HTTP exporter 与 BatchSpanProcessor。
// endpoint 格式为 host:port（不含 http://），例如 localhost:24318。
func NewTracerProvider(ctx context.Context, endpoint string) (*sdktrace.TracerProvider, error) {
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpoint(endpoint), otlptracehttp.WithInsecure())
	if err != nil {
		return nil, fmt.Errorf("create otlp trace exporter: %w", err)
	}
	res := resource.NewWithAttributes("",
		attribute.String("service.name", "order-api"),
		attribute.String("service.namespace", "logstudy"),
		attribute.String("deployment.environment.name", "local"),
	)
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.AlwaysSample()), // 学习项目全采；生产需按流量采样
	)
	otel.SetTracerProvider(provider)
	return provider, nil
}

// TracingMiddleware 为每个请求创建 root span，并把真实 trace_id / span_id 注入日志和响应头。
func TracingMiddleware(next http.Handler) http.Handler {
	tracer := otel.Tracer("observability/traces")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := tracer.Start(r.Context(), r.Method+" "+r.URL.Path,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("http.request.method", r.Method),
				attribute.String("url.path", r.URL.Path),
			),
		)
		defer span.End()

		sc := span.SpanContext()
		w.Header().Set("X-Trace-ID", sc.TraceID().String())
		logger := slog.Default().With("trace_id", sc.TraceID().String(), "span_id", sc.SpanID().String())
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, loggerKey{}, logger)))
	})
}
