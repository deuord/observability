package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
)

// NewSlogHandler 返回一个 slog.Handler：stdout 打 JSON 行供本地查看，
// 同时经官方 otelslog 桥把 msg 作为 Body、属性作为 Attributes 发到 OTLP。
// endpoint 格式为 host:port（不含 http://），例如 localhost:14318。
// 调用方退出前需调用 provider.Shutdown(ctx) 以 flush 批量队列。
func NewSlogHandler(ctx context.Context, endpoint string) (slog.Handler, *sdklog.LoggerProvider, error) {
	exporter, err := otlploghttp.New(ctx, otlploghttp.WithEndpoint(endpoint), otlploghttp.WithInsecure())
	if err != nil {
		return nil, nil, fmt.Errorf("create otlp exporter: %w", err)
	}
	provider := sdklog.NewLoggerProvider(
		sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter)),
		sdklog.WithResource(resource.NewWithAttributes("",
			attribute.String("service.name", "order-api"),
			attribute.String("service.namespace", "logstudy"),
			attribute.String("deployment.environment.name", "local"),
		)),
	)
	return teeHandler{
		stdout: slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}),
		otel:   otelslog.NewHandler("logstudy", otelslog.WithLoggerProvider(provider)),
	}, provider, nil
}

// teeHandler 把同一条 slog.Record 分发给两个标准 Handler，不碰日志格式转换。
type teeHandler struct{ stdout, otel slog.Handler }

func (h teeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.stdout.Enabled(ctx, level)
}

func (h teeHandler) Handle(ctx context.Context, r slog.Record) error {
	if err := h.stdout.Handle(ctx, r); err != nil {
		return err
	}
	return h.otel.Handle(ctx, r)
}

func (h teeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return teeHandler{stdout: h.stdout.WithAttrs(attrs), otel: h.otel.WithAttrs(attrs)}
}

func (h teeHandler) WithGroup(name string) slog.Handler {
	return teeHandler{stdout: h.stdout.WithGroup(name), otel: h.otel.WithGroup(name)}
}
