package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

// NewMeterProvider 建立 OTLP HTTP 指标 exporter 与 PeriodicReader，
// 并通过全局 MeterProvider 让 otelgin 自动产出 HTTP RED 指标；
// runtime.Start 再注册 Go 运行时指标（goroutine、内存、GC 等）。
// endpoint 格式为 host:port（不含 http://），例如 localhost:34318。
// 调用方退出前需调用 provider.Shutdown(ctx) 以 flush 最后一批指标。
func NewMeterProvider(ctx context.Context, endpoint string) (*metric.MeterProvider, error) {
	exporter, err := otlpmetrichttp.New(ctx,
		otlpmetrichttp.WithEndpoint(endpoint),
		otlpmetrichttp.WithInsecure(),
		otlpmetrichttp.WithTemporalitySelector(metric.CumulativeTemporalitySelector),
	)
	if err != nil {
		return nil, fmt.Errorf("create otlp metric exporter: %w", err)
	}
	provider := metric.NewMeterProvider(
		metric.WithReader(metric.NewPeriodicReader(exporter)),
		metric.WithResource(resource.NewWithAttributes("",
			attribute.String("service.name", "order-api"),
			attribute.String("service.namespace", "logstudy"),
			attribute.String("deployment.environment.name", "local"),
		)),
	)
	otel.SetMeterProvider(provider)
	if err := runtime.Start(runtime.WithMeterProvider(provider)); err != nil {
		return nil, fmt.Errorf("start runtime metrics: %w", err)
	}
	return provider, nil
}
