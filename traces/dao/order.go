package dao

import (
	"context"
	"database/sql"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"observability/traces/model"
)

const queryFindByID = "SELECT id, amount, status, created_at FROM orders WHERE id = ?"

// FindByID 是唯一执行 SQL 的地方，把 sql.ErrNoRows 翻译成业务错误。
// db.FindByID span 记下 DB 系统、操作名、语句（占位符版本，不带参数值）和结果状态。
func FindByID(ctx context.Context, db *sql.DB, id string) (model.Order, error) {
	ctx, span := otel.Tracer("observability/traces").Start(ctx, "db.FindByID",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("db.system.name", "mysql"),
			attribute.String("db.operation.name", "SELECT"),
			attribute.String("db.query.text", queryFindByID),
			attribute.String("order.id", id),
		),
	)
	defer span.End()

	var o model.Order
	err := db.QueryRowContext(ctx, queryFindByID, id).Scan(&o.ID, &o.Amount, &o.Status, &o.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = model.ErrNotFound
		}
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return model.Order{}, err
	}
	return o, nil
}
