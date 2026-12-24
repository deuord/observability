// Package common 统一 HTTP 响应、错误映射、参数绑定与分页。
package common

import (
	"errors"
	"net/http"
	"strconv"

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

// BindJSON 绑定并校验请求体；失败时已写 400 响应，返回 false。
func BindJSON(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, Response{http.StatusBadRequest, err.Error(), nil})
		return false
	}
	return true
}

// PathID 解析正整数路径参数；失败时已写 400 响应。
func PathID(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, Response{http.StatusBadRequest, "invalid " + name, nil})
		return 0, false
	}
	return id, true
}

// QueryID 解析可选的正整数查询参数；缺省返回 0,true。
func QueryID(c *gin.Context, name string) (int64, bool) {
	raw := c.Query(name)
	if raw == "" {
		return 0, true
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, Response{http.StatusBadRequest, "invalid " + name, nil})
		return 0, false
	}
	return id, true
}

// Page 读取 page(默认1)/page_size(默认20，最大100)。
func Page(c *gin.Context) (page, size int) {
	page, _ = strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	size, _ = strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return
}

func PageData[T any](items []T, total int64, page, size int) PageResult[T] {
	if items == nil {
		items = []T{}
	}
	return PageResult[T]{items, total, page, size}
}
