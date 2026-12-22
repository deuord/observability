package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"observability/traces/handler"
	"observability/traces/telemetry"
)

func main() {
	addr := envOr("ADDR", ":8081")
	endpoint := envOr("OTEL_TRACE_ENDPOINT", "localhost:24318")
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	provider, err := telemetry.NewTracerProvider(context.Background(), endpoint)
	if err != nil {
		slog.Error("init otel trace provider failed", "err", err.Error())
		os.Exit(1)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := provider.Shutdown(ctx); err != nil {
			slog.Error("shutdown otel trace provider failed", "err", err.Error())
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", handler.Health)
	mux.HandleFunc("GET /api/order", handler.Order)
	srv := &http.Server{Addr: addr, Handler: telemetry.TracingMiddleware(mux)}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("server starting", "addr", addr)
		errCh <- srv.ListenAndServe()
	}()

	// 先停 HTTP，再 Shutdown TracerProvider，确保 BatchSpanProcessor 里的 span 被 flush。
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
