package model

import (
	"errors"
	"time"
)

// ErrNotFound 是业务语义上的“查无此单”：调用方应回 404，而不是 500。
var ErrNotFound = errors.New("order not found")

// Order 是订单实体；JSON 标签供 HTTP 层直接序列化。
type Order struct {
	ID        string    `json:"id"`
	Amount    int       `json:"amount"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}
