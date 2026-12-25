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

	"go.opentelemetry.io/otel"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"observability/logs/query"
	"observability/logs/router"
	"observability/logs/telemetry"
)

func main() {
	addr := envOr("ADDR", ":8080")
	endpoint := envOr("OTEL_LOG_ENDPOINT", "localhost:14318")
	dsn := fmt.Sprintf("root:%s@tcp(%s)/logstudy?parseTime=true&charset=utf8mb4&loc=Local&clientFoundRows=true",
		envOr("DB_PASSWORD", "rootpass"), envOr("DB_ADDR", "127.0.0.1:3308"))

	provider, err := telemetry.NewLoggerProvider(context.Background(), endpoint)
	if err != nil {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
		slog.Error("init otlp log failed", "err", err.Error())
		os.Exit(1)
	}
	// 装配方式 1 / 3：全局注册。
	// main 是组合根：把 LoggerProvider 注册为进程级全局默认，之后 otelslog
	// 的 handler 不传 WithLoggerProvider，也会通过 otel.GetLoggerProvider() 拿到它。
	// 代价：全局默认只有一份，同一进程里的消费者都会用它；测试共享这份状态，
	// 改了不恢复就会互相影响（可用 t.Cleanup 恢复原值），多实例也不易隔离。
	otel.SetLoggerProvider(provider)
	slog.SetDefault(slog.New(telemetry.NewSlogHandler()))
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = provider.Shutdown(ctx)
	}()

	// GORM 默认 logger 用标准库 log 写 stdout，绕过 slog 的 Handler；这里改用
	// telemetry.NewGormLogger()（基于 gormlogger.NewSlogLogger）：只记 Warn 及以上的
	// 慢 SQL / SQL 错误，并取请求 ctx 里的 slog logger，同样双写 stdout JSON + OTLP。
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: telemetry.NewGormLogger()})
	if err != nil {
		slog.Error("open db failed", "err", err.Error())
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
	srv := &http.Server{Addr: addr, Handler: router.New(q)}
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
