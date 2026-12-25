package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// NewTracerProvider 建立 OTLP HTTP exporter 与 BatchSpanProcessor。
// endpoint 格式为 host:port（不含 http://），例如 localhost:24318。
// resource 属性与 telemetry/log.go 保持一致，Tempo 与 Loki 里的服务标识才能对上。
func NewTracerProvider(ctx context.Context, endpoint string) (*sdktrace.TracerProvider, error) {
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpoint(endpoint), otlptracehttp.WithInsecure())
	if err != nil {
		return nil, fmt.Errorf("create otlp trace exporter: %w", err)
	}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(resource.NewWithAttributes("",
			attribute.String("service.name", "order-api"),
			attribute.String("service.namespace", "logstudy"),
			attribute.String("deployment.environment.name", "local"),
		)),
		sdktrace.WithSampler(sdktrace.AlwaysSample()), // 学习项目全采；生产需按流量采样
	)
	// 返回的 provider 由调用方显式传给 otelgin / otelgorm；本函数不设置全局 provider。
	return provider, nil
}
