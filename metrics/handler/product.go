package handler

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"observability/metrics/common"
	"observability/metrics/middleware"
	"observability/metrics/model"
)

type productInput struct {
	Name       string `json:"name" binding:"required,max=128"`
	PriceCents int64  `json:"price_cents" binding:"required,gt=0"`
	Stock      int64  `json:"stock" binding:"gte=0"`
}

func (h *Handler) CreateProduct(c *gin.Context) {
	var in productInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, common.BadRequest(err.Error()))
		return
	}
	ctx := c.Request.Context()
	row := &model.Product{Name: in.Name, PriceCents: in.PriceCents, Stock: in.Stock}
	if err := h.q.Product.WithContext(ctx).Create(row); err != nil {
		h.fail(c, err)
		return
	}
	if fresh, err := h.q.Product.WithContext(ctx).Where(h.q.Product.ID.Eq(row.ID)).First(); err == nil {
		row = fresh
	}
	middleware.LoggerFrom(ctx).Info("product.created", "product_id", row.ID)
	common.Created(c, row)
}

func (h *Handler) ListProducts(c *gin.Context) {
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
	do := h.q.Product.WithContext(ctx)
	if kw := c.Query("keyword"); kw != "" {
		do = do.Where(h.q.Product.Name.Like("%" + kw + "%"))
	}
	rows, total, err := do.Order(h.q.Product.ID.Desc()).FindByPage((page-1)*size, size)
	if err != nil {
		h.fail(c, err)
		return
	}
	common.OK(c, common.PageData(rows, total, page, size))
}

func (h *Handler) GetProduct(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	row, err := h.q.Product.WithContext(c.Request.Context()).Where(h.q.Product.ID.Eq(id)).First()
	if err != nil {
		h.fail(c, err)
		return
	}
	common.OK(c, row)
}

func (h *Handler) UpdateProduct(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	var in productInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, common.BadRequest(err.Error()))
		return
	}
	ctx := c.Request.Context()
	if _, err := h.q.Product.WithContext(ctx).Where(h.q.Product.ID.Eq(id)).First(); err != nil {
		h.fail(c, err)
		return
	}
	if _, err := h.q.Product.WithContext(ctx).Where(h.q.Product.ID.Eq(id)).Updates(map[string]any{
		"name": in.Name, "price_cents": in.PriceCents, "stock": in.Stock,
	}); err != nil {
		h.fail(c, err)
		return
	}
	row, err := h.q.Product.WithContext(ctx).Where(h.q.Product.ID.Eq(id)).First()
	if err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("product.updated", "product_id", row.ID)
	common.OK(c, row)
}

func (h *Handler) DeleteProduct(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	ctx := c.Request.Context()
	if _, err := h.q.Product.WithContext(ctx).Where(h.q.Product.ID.Eq(id)).First(); err != nil {
		h.fail(c, err)
		return
	}
	count, err := h.q.OrderItem.WithContext(ctx).Where(h.q.OrderItem.ProductID.Eq(id)).Count()
	if err != nil {
		h.fail(c, err)
		return
	}
	if count > 0 {
		h.fail(c, common.Conflict("product is referenced by order items and cannot be deleted"))
		return
	}
	if _, err := h.q.Product.WithContext(ctx).Where(h.q.Product.ID.Eq(id)).Delete(); err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("product.deleted", "product_id", id)
	common.OK(c, gin.H{"id": id})
}
