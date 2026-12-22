package service

import (
	"context"
	"database/sql"
	"errors"

	"observability/logs/dao"
	"observability/logs/model"
)

// ErrSimulatedFailure 是可控故障入口（?fail=1），属于业务规则。
var ErrSimulatedFailure = errors.New("simulated: db timeout")

// GetOrder 先判定故障模拟，再委托存储层查询。
func GetOrder(ctx context.Context, db *sql.DB, id string, fail bool) (model.Order, error) {
	if fail {
		return model.Order{}, ErrSimulatedFailure
	}
	return dao.FindByID(ctx, db, id)
}
