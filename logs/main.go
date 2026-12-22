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
	"observability/logs/router"
	"observability/logs/telemetry"
)

func main() {
	addr := envOr("ADDR", ":8080")
	endpoint := envOr("OTEL_LOG_ENDPOINT", "localhost:14318")
	dsn := fmt.Sprintf("root:%s@tcp(%s)/logstudy?parseTime=true&charset=utf8mb4",
		envOr("DB_PASSWORD", "rootpass"), envOr("DB_ADDR", "127.0.0.1:3308"))

	handler, provider, err := telemetry.NewSlogHandler(context.Background(), endpoint)
	if err != nil {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
		slog.Error("init otlp log failed", "err", err.Error())
		os.Exit(1)
	}
	slog.SetDefault(slog.New(handler))
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := provider.Shutdown(ctx); err != nil {
			slog.Error("shutdown otlp log provider failed", "err", err.Error())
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

	// 收到 Ctrl+C / SIGTERM 时先停 HTTP，再 Shutdown OTel provider，
	// 确保 BatchProcessor 里还没发出的日志被 flush 到 Alloy。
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
