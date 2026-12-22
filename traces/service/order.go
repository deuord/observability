package service

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"observability/traces/model"
)

var ErrSimulatedFailure = errors.New("simulated: db timeout")

var orders = map[string]model.Order{
	"1": {ID: "1", Customer: "alice", Amount: 99.5},
	"2": {ID: "2", Customer: "bob", Amount: 199.0},
}

// GetOrder 产生嵌套 span：service.GetOrder → db.FindByID，便于在 Tempo 瀑布图里看层级和耗时。
func GetOrder(ctx context.Context, id string, fail bool) (model.Order, error) {
	var tracer = otel.Tracer("observability/traces")
	ctx, span := tracer.Start(ctx, "service.GetOrder", trace.WithAttributes(attribute.String("order.id", id)))
	defer span.End()

	o, err := findByID(ctx, id, fail)
	if err != nil {
		span.RecordError(err)
		return model.Order{}, err
	}
	return o, nil
}

func findByID(ctx context.Context, id string, fail bool) (model.Order, error) {
	_, span := otel.Tracer("observability/traces").Start(ctx, "db.FindByID")
	defer span.End()

	time.Sleep(20 * time.Millisecond) // 模拟 DB 耗时，让瀑布图有可见宽度
	if fail {
		err := ErrSimulatedFailure
		span.RecordError(err)
		return model.Order{}, err
	}
	o, ok := orders[id]
	if !ok {
		err := model.ErrNotFound
		span.RecordError(err)
		return model.Order{}, err
	}
	return o, nil
}
