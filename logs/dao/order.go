package dao

import (
	"context"
	"database/sql"
	"errors"

	"observability/logs/model"
)

// FindByID 是唯一执行 SQL 的地方，把 sql.ErrNoRows 翻译成业务错误。
func FindByID(ctx context.Context, db *sql.DB, id string) (model.Order, error) {
	var o model.Order
	err := db.QueryRowContext(ctx,
		"SELECT id, amount, status, created_at FROM orders WHERE id = ?", id,
	).Scan(&o.ID, &o.Amount, &o.Status, &o.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Order{}, model.ErrNotFound
	}
	if err != nil {
		return model.Order{}, err
	}
	return o, nil
}
