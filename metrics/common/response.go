// Package common 统一 HTTP 响应与错误映射。
package common

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Response 是所有接口的统一响应结构；成功时 code=0，失败时 code 为 HTTP 状态码。
type Response struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// PageResult 是所有列表接口的统一分页结构。
type PageResult[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

// HTTPError 是带状态码的业务错误，由 handler 用 BadRequest/NotFound/Conflict 创建。
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

func BadRequest(msg string) error { return &HTTPError{http.StatusBadRequest, msg} }
func NotFound(msg string) error   { return &HTTPError{http.StatusNotFound, msg} }
func Conflict(msg string) error   { return &HTTPError{http.StatusConflict, msg} }

func OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, Response{0, "ok", data})
}

func Created(c *gin.Context, data any) {
	c.JSON(http.StatusCreated, Response{0, "created", data})
}

// Fail 把错误统一转换为 JSON 响应：业务错误用自身状态码，gorm 未找到是 404，其余是 500。
func Fail(c *gin.Context, err error) {
	status, msg := http.StatusInternalServerError, "internal server error"
	var he *HTTPError
	switch {
	case errors.As(err, &he):
		status, msg = he.Status, he.Message
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, msg = http.StatusNotFound, "not found"
	}
	c.AbortWithStatusJSON(status, Response{status, msg, nil})
}

func PageData[T any](items []T, total int64, page, size int) PageResult[T] {
	if items == nil {
		items = []T{}
	}
	return PageResult[T]{items, total, page, size}
}
