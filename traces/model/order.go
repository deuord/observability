package model

import "errors"

type Order struct {
	ID       string  `json:"id"`
	Customer string  `json:"customer"`
	Amount   float64 `json:"amount"`
}

var ErrNotFound = errors.New("order not found")
