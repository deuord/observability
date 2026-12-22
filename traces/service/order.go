package service

import (
	"context"
	"database/sql"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"observability/traces/dao"
	"observability/traces/model"
)

// ErrSimulatedFailure 是可控故障入口（?fail=1），属于业务规则。
var ErrSimulatedFailure = errors.New("simulated: db timeout")

// GetOrder 先判定故障模拟，再委托存储层查询；两层各建一个子 span，
// 方便在 Tempo 瀑布图里看到业务层 → 数据层的耗时与错误。
func GetOrder(ctx context.Context, db *sql.DB, id string, fail bool) (model.Order, error) {
	tracer := otel.Tracer("observability/traces")
	ctx, span := tracer.Start(ctx, "service.GetOrder", trace.WithAttributes(attribute.String("order.id", id)))
	defer span.End()

	if fail {
		span.RecordError(ErrSimulatedFailure)
		return model.Order{}, ErrSimulatedFailure
	}
	o, err := dao.FindByID(ctx, db, id)
	if err != nil {
		span.RecordError(err)
		return model.Order{}, err
	}
	return o, nil
}
