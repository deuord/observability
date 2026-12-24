package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"observability/metrics/common"
	"observability/metrics/middleware"
	"observability/metrics/model"
)

type customerInput struct {
	Name  string `json:"name" binding:"required,max=64"`
	Email string `json:"email" binding:"required,email,max=128"`
	Phone string `json:"phone" binding:"max=32"`
}

func (h *Handler) CreateCustomer(c *gin.Context) {
	var in customerInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, common.BadRequest(err.Error()))
		return
	}
	ctx := c.Request.Context()
	// 邮箱唯一：先查重，给出明确的 409 提示（表上还有唯一索引兜底）。
	_, err := h.q.Customer.WithContext(ctx).Where(h.q.Customer.Email.Eq(in.Email)).First()
	if err == nil {
		h.fail(c, common.Conflict("email already exists"))
		return
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		h.fail(c, err)
		return
	}
	row := &model.Customer{Name: in.Name, Email: in.Email, Phone: in.Phone}
	if err := h.q.Customer.WithContext(ctx).Create(row); err != nil {
		h.fail(c, err)
		return
	}
	// 重新读取一次，拿到数据库默认值生成的时间（Create 不会回填这些字段）。
	if fresh, err := h.q.Customer.WithContext(ctx).Where(h.q.Customer.ID.Eq(row.ID)).First(); err == nil {
		row = fresh
	}
	middleware.LoggerFrom(ctx).Info("customer.created", "customer_id", row.ID, "email", row.Email)
	common.Created(c, row)
}

func (h *Handler) ListCustomers(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	size, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	ctx := c.Request.Context()
	do := h.q.Customer.WithContext(ctx)
	if kw := c.Query("keyword"); kw != "" {
		do = do.Where(h.q.Customer.Name.Like("%" + kw + "%")).Or(h.q.Customer.Email.Like("%" + kw + "%"))
	}
	rows, total, err := do.Order(h.q.Customer.ID.Desc()).FindByPage((page-1)*size, size)
	if err != nil {
		h.fail(c, err)
		return
	}
	common.OK(c, common.PageData(rows, total, page, size))
}

func (h *Handler) GetCustomer(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	row, err := h.q.Customer.WithContext(c.Request.Context()).Where(h.q.Customer.ID.Eq(id)).First()
	if err != nil {
		h.fail(c, err)
		return
	}
	common.OK(c, row)
}

func (h *Handler) UpdateCustomer(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	var in customerInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, common.BadRequest(err.Error()))
		return
	}
	ctx := c.Request.Context()
	if _, err := h.q.Customer.WithContext(ctx).Where(h.q.Customer.ID.Eq(id)).First(); err != nil {
		h.fail(c, err)
		return
	}
	if _, err := h.q.Customer.WithContext(ctx).Where(h.q.Customer.Email.Eq(in.Email), h.q.Customer.ID.Neq(id)).First(); err == nil {
		h.fail(c, common.Conflict("email already exists"))
		return
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		h.fail(c, err)
		return
	}
	if _, err := h.q.Customer.WithContext(ctx).Where(h.q.Customer.ID.Eq(id)).Updates(map[string]any{
		"name": in.Name, "email": in.Email, "phone": in.Phone,
	}); err != nil {
		h.fail(c, err)
		return
	}
	row, err := h.q.Customer.WithContext(ctx).Where(h.q.Customer.ID.Eq(id)).First()
	if err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("customer.updated", "customer_id", row.ID)
	common.OK(c, row)
}

func (h *Handler) DeleteCustomer(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	ctx := c.Request.Context()
	if _, err := h.q.Customer.WithContext(ctx).Where(h.q.Customer.ID.Eq(id)).First(); err != nil {
		h.fail(c, err)
		return
	}
	count, err := h.q.Order.WithContext(ctx).Where(h.q.Order.CustomerID.Eq(id)).Count()
	if err != nil {
		h.fail(c, err)
		return
	}
	if count > 0 {
		h.fail(c, common.Conflict("customer has orders and cannot be deleted"))
		return
	}
	if _, err := h.q.Customer.WithContext(ctx).Where(h.q.Customer.ID.Eq(id)).Delete(); err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("customer.deleted", "customer_id", id)
	common.OK(c, gin.H{"id": id})
}
