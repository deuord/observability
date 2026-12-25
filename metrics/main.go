package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	otelgorm "gorm.io/plugin/opentelemetry/tracing"

	"observability/metrics/query"
	"observability/metrics/router"
	"observability/metrics/telemetry"
)

func main() {
	addr := envOr("ADDR", ":8082")
	logEndpoint := envOr("OTEL_LOG_ENDPOINT", "localhost:34318")
	traceEndpoint := envOr("OTEL_TRACE_ENDPOINT", "localhost:34318")
	metricEndpoint := envOr("OTEL_METRIC_ENDPOINT", "localhost:34318")
	dsn := fmt.Sprintf("root:%s@tcp(%s)/logstudy?parseTime=true&charset=utf8mb4&loc=Local&clientFoundRows=true",
		envOr("DB_PASSWORD", "rootpass"), envOr("DB_ADDR", "127.0.0.1:3310"))

	h, logProvider, err := telemetry.NewSlogHandler(context.Background(), logEndpoint)
	if err != nil {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
		slog.Error("init otlp log failed", "err", err.Error())
		os.Exit(1)
	}
	slog.SetDefault(slog.New(h))
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = logProvider.Shutdown(ctx)
	}()

	tracerProvider, err := telemetry.NewTracerProvider(context.Background(), traceEndpoint)
	if err != nil {
		slog.Error("init otlp trace failed", "err", err.Error())
		os.Exit(1)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tracerProvider.Shutdown(ctx)
	}()

	metricProvider, err := telemetry.NewMeterProvider(context.Background(), metricEndpoint)
	if err != nil {
		slog.Error("init otlp metric failed", "err", err.Error())
		os.Exit(1)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = metricProvider.Shutdown(ctx)
	}()

	// GORM 默认 logger 用标准库 log 写 stdout，绕过 slog 的 Handler；这里改用
	// telemetry.NewGormLogger()（基于 gormlogger.NewSlogLogger）：只记 Warn 及以上的
	// 慢 SQL / SQL 错误，并取请求 ctx 里的 slog logger，同样双写 stdout JSON + OTLP。
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: telemetry.NewGormLogger()})
	if err != nil {
		slog.Error("open db failed", "err", err.Error())
		os.Exit(1)
	}
	// GORM OTel 插件自动为每次 SQL 生成 client span（挂在当前 HTTP span 下）；不记录参数值。
	if err := db.Use(otelgorm.NewPlugin(
		otelgorm.WithTracerProvider(tracerProvider),
		otelgorm.WithAttributes(attribute.String("db.namespace", "logstudy")),
		otelgorm.WithoutQueryVariables(),
		otelgorm.WithoutMetrics(),
	)); err != nil {
		slog.Error("install gorm otel plugin failed", "err", err.Error())
		os.Exit(1)
	}
	sqlDB, err := db.DB()
	if err != nil {
		slog.Error("get sql db failed", "err", err.Error())
		os.Exit(1)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(10)
	sqlDB.SetMaxIdleConns(5)

	// 表由 initdb SQL 预先建好，这里只用 GORM Gen 生成的统一查询层。
	q := query.Use(db)
	// 装配方式 3 / 3：Provider 聚合结构。
	// 把两个 provider 收进 telemetry.Providers，router.New 的签名就不会越加越长。
	providers := telemetry.Providers{Tracer: tracerProvider, Meter: metricProvider}
	srv := &http.Server{Addr: addr, Handler: router.New(q, providers)}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("server starting", "addr", addr)
		errCh <- srv.ListenAndServe()
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server failed", "err", err.Error())
			os.Exit(1)
		}
	case <-stop:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
