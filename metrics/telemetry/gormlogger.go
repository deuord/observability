package telemetry

import (
	"context"
	"time"

	gormlogger "gorm.io/gorm/logger"

	"observability/metrics/middleware"
)

// NewGormLogger 让 GORM 自己的 SQL 日志走 slog（stdout JSON + OTLP）。
// GORM 的默认 logger 用标准库 log 写 stdout，绕过 slog 的 Handler；
// 这里改用 GORM 自带的 slog 适配器，并把请求 ctx 里的请求级 logger 传给它，
// 让慢 SQL / SQL 错误也带上 trace_id、request_id。
// 只记 Warn 及以上；ParameterizedQueries 不把 SQL 参数值写进日志。
func NewGormLogger() gormlogger.Interface {
	return gormSlogLogger{cfg: gormlogger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  gormlogger.Warn,
		IgnoreRecordNotFoundError: true,
		ParameterizedQueries:      true,
	}}
}

type gormSlogLogger struct {
	cfg gormlogger.Config
}

func (l gormSlogLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	l.cfg.LogLevel = level
	return l
}

func (l gormSlogLogger) withContext(ctx context.Context) gormlogger.Interface {
	return gormlogger.NewSlogLogger(middleware.LoggerFrom(ctx), l.cfg)
}

func (l gormSlogLogger) Info(ctx context.Context, msg string, data ...interface{}) {
	l.withContext(ctx).Info(ctx, msg, data...)
}

func (l gormSlogLogger) Warn(ctx context.Context, msg string, data ...interface{}) {
	l.withContext(ctx).Warn(ctx, msg, data...)
}

func (l gormSlogLogger) Error(ctx context.Context, msg string, data ...interface{}) {
	l.withContext(ctx).Error(ctx, msg, data...)
}

func (l gormSlogLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	l.withContext(ctx).Trace(ctx, begin, fc, err)
}

func (l gormSlogLogger) ParamsFilter(ctx context.Context, sql string, params ...interface{}) (string, []interface{}) {
	if l.cfg.ParameterizedQueries {
		return sql, nil
	}
	return sql, params
}
