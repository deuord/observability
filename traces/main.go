package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"observability/traces/router"
	"observability/traces/telemetry"
)

func main() {
	addr := envOr("ADDR", ":8081")
	// 日志和链路都发到同一个 Alloy OTLP HTTP 入口（宿主机 24318），由 Alloy 扇出到 Loki 和 Tempo。
	logEndpoint := envOr("OTEL_LOG_ENDPOINT", "localhost:24318")
	traceEndpoint := envOr("OTEL_TRACE_ENDPOINT", "localhost:24318")
	dsn := fmt.Sprintf("root:%s@tcp(%s)/logstudy?parseTime=true&charset=utf8mb4",
		envOr("DB_PASSWORD", "rootpass"), envOr("DB_ADDR", "127.0.0.1:3309"))

	logHandler, logProvider, err := telemetry.NewSlogHandler(context.Background(), logEndpoint)
	if err != nil {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
		slog.Error("init otlp log failed", "err", err.Error())
		os.Exit(1)
	}
	slog.SetDefault(slog.New(logHandler))
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := logProvider.Shutdown(ctx); err != nil {
			slog.Error("shutdown otlp log provider failed", "err", err.Error())
		}
	}()

	traceProvider, err := telemetry.NewTracerProvider(context.Background(), traceEndpoint)
	if err != nil {
		slog.Error("init otlp trace provider failed", "err", err.Error())
		if serr := logProvider.Shutdown(context.Background()); serr != nil {
			slog.Error("shutdown otlp log provider failed", "err", serr.Error())
		}
		os.Exit(1)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := traceProvider.Shutdown(ctx); err != nil {
			slog.Error("shutdown otlp trace provider failed", "err", err.Error())
		}
	}()

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		slog.Error("open db failed", "err", err.Error())
		os.Exit(1)
	}
	defer db.Close()
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)

	srv := &http.Server{Addr: addr, Handler: router.New(db)}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("server starting", "addr", addr)
		errCh <- srv.ListenAndServe()
	}()

	// 收到 Ctrl+C / SIGTERM 时先停 HTTP，再按 defer 的 LIFO 顺序 Shutdown：
	// TracerProvider 先把未发的 span flush 到 Alloy，LoggerProvider 再把未发的日志 flush 出去。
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
