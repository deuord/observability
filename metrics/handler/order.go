package handler

import (
	"context"
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"observability/metrics/common"
	"observability/metrics/middleware"
	"observability/metrics/model"
	"observability/metrics/query"
)

type orderItemInput struct {
	ProductID int64 `json:"product_id" binding:"required,gt=0"`
	Quantity  int32 `json:"quantity" binding:"required,gt=0"`
}

type orderCreateInput struct {
	CustomerID int64            `json:"customer_id" binding:"required,gt=0"`
	Remark     string           `json:"remark" binding:"max=255"`
	Items      []orderItemInput `json:"items" binding:"required,min=1,dive"`
}

type orderUpdateInput struct {
	Status string `json:"status" binding:"required,oneof=CREATED PAID SHIPPED CANCELLED"`
	Remark string `json:"remark" binding:"max=255"`
}

type itemQuantityInput struct {
	Quantity int32 `json:"quantity" binding:"required,gt=0"`
}

// orderDetail 是订单 + 明细的组合返回；嵌入生成的 model.Order 直接展开 JSON 字段。
type orderDetail struct {
	*model.Order
	Items []*model.OrderItem `json:"items"`
}

// 订单状态机：CREATED → PAID → SHIPPED，CREATED 也可直接 → CANCELLED。
var nextStatuses = map[string][]string{"CREATED": {"PAID", "CANCELLED"}, "PAID": {"SHIPPED"}}

func validTransition(from, to string) bool {
	if from == to {
		return true
	}
	for _, s := range nextStatuses[from] {
		if s == to {
			return true
		}
	}
	return false
}

func (h *Handler) loadOrder(ctx context.Context, q *query.Query, id int64) (*orderDetail, error) {
	row, err := q.Order.WithContext(ctx).Where(q.Order.ID.Eq(id)).First()
	if err != nil {
		return nil, err
	}
	items, err := q.OrderItem.WithContext(ctx).Where(q.OrderItem.OrderID.Eq(id)).Order(q.OrderItem.ID.Asc()).Find()
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []*model.OrderItem{}
	}
	return &orderDetail{Order: row, Items: items}, nil
}

func recalcOrderTotal(ctx context.Context, q *query.Query, orderID int64) error {
	items, err := q.OrderItem.WithContext(ctx).Where(q.OrderItem.OrderID.Eq(orderID)).Find()
	if err != nil {
		return err
	}
	var total int64
	for _, it := range items {
		total += it.UnitPriceCents * int64(it.Quantity)
	}
	_, err = q.Order.WithContext(ctx).Where(q.Order.ID.Eq(orderID)).Updates(map[string]any{"total_cents": total})
	return err
}

func (h *Handler) CreateOrder(c *gin.Context) {
	var in orderCreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, common.BadRequest(err.Error()))
		return
	}
	ctx := c.Request.Context()
	order := &model.Order{CustomerID: in.CustomerID, Status: "CREATED", Remark: in.Remark}
	err := h.q.Transaction(func(tx *query.Query) error {
		if _, err := tx.Customer.WithContext(ctx).Where(tx.Customer.ID.Eq(in.CustomerID)).First(); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NotFound("customer not found")
			}
			return err
		}
		if err := tx.Order.WithContext(ctx).Create(order); err != nil {
			return err
		}
		seen := map[int64]bool{}
		var total int64
		for _, it := range in.Items {
			if seen[it.ProductID] {
				return common.BadRequest("duplicate product_id in items")
			}
			seen[it.ProductID] = true
			p, err := tx.Product.WithContext(ctx).Where(tx.Product.ID.Eq(it.ProductID)).First()
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return common.NotFound("product not found")
				}
				return err
			}
			total += p.PriceCents * int64(it.Quantity)
			item := &model.OrderItem{OrderID: order.ID, ProductID: p.ID, Quantity: it.Quantity, UnitPriceCents: p.PriceCents}
			if err := tx.OrderItem.WithContext(ctx).Create(item); err != nil {
				return err
			}
		}
		_, err := tx.Order.WithContext(ctx).Where(tx.Order.ID.Eq(order.ID)).Updates(map[string]any{"total_cents": total})
		return err
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	detail, err := h.loadOrder(ctx, h.q, order.ID)
	if err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("order.created", "order_id", order.ID, "total_cents", detail.TotalCents)
	common.Created(c, detail)
}

func (h *Handler) ListOrders(c *gin.Context) {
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
	var customerID int64
	if raw := c.Query("customer_id"); raw != "" {
		parsed, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || parsed <= 0 {
			h.fail(c, common.BadRequest("invalid customer_id"))
			return
		}
		customerID = parsed
	}
	ctx := c.Request.Context()
	do := h.q.Order.WithContext(ctx)
	if status := c.Query("status"); status != "" {
		do = do.Where(h.q.Order.Status.Eq(status))
	}
	if customerID > 0 {
		do = do.Where(h.q.Order.CustomerID.Eq(customerID))
	}
	rows, total, err := do.Order(h.q.Order.ID.Desc()).FindByPage((page-1)*size, size)
	if err != nil {
		h.fail(c, err)
		return
	}
	common.OK(c, common.PageData(rows, total, page, size))
}

func (h *Handler) GetOrder(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	ctx := c.Request.Context()
	detail, err := h.loadOrder(ctx, h.q, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("order.fetched", "order_id", id, "status", detail.Status, "total_cents", detail.TotalCents)
	common.OK(c, detail)
}

func (h *Handler) UpdateOrder(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	var in orderUpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, common.BadRequest(err.Error()))
		return
	}
	ctx := c.Request.Context()
	row, err := h.q.Order.WithContext(ctx).Where(h.q.Order.ID.Eq(id)).First()
	if err != nil {
		h.fail(c, err)
		return
	}
	if !validTransition(row.Status, in.Status) {
		h.fail(c, common.Conflict("invalid status transition: "+row.Status+" -> "+in.Status))
		return
	}
	if _, err := h.q.Order.WithContext(ctx).Where(h.q.Order.ID.Eq(id)).Updates(map[string]any{"status": in.Status, "remark": in.Remark}); err != nil {
		h.fail(c, err)
		return
	}
	detail, err := h.loadOrder(ctx, h.q, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("order.updated", "order_id", id, "status", in.Status)
	common.OK(c, detail)
}

func (h *Handler) DeleteOrder(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	ctx := c.Request.Context()
	row, err := h.q.Order.WithContext(ctx).Where(h.q.Order.ID.Eq(id)).First()
	if err != nil {
		h.fail(c, err)
		return
	}
	if row.Status != "CREATED" && row.Status != "CANCELLED" {
		h.fail(c, common.Conflict("only CREATED or CANCELLED orders can be deleted"))
		return
	}
	err = h.q.Transaction(func(tx *query.Query) error {
		if _, err := tx.OrderItem.WithContext(ctx).Where(tx.OrderItem.OrderID.Eq(id)).Delete(); err != nil {
			return err
		}
		_, err := tx.Order.WithContext(ctx).Where(tx.Order.ID.Eq(id)).Delete()
		return err
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("order.deleted", "order_id", id)
	common.OK(c, gin.H{"id": id})
}

func (h *Handler) AddOrderItem(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	var in orderItemInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, common.BadRequest(err.Error()))
		return
	}
	ctx := c.Request.Context()
	err := h.q.Transaction(func(tx *query.Query) error {
		order, err := tx.Order.WithContext(ctx).Where(tx.Order.ID.Eq(id)).First()
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NotFound("order not found")
			}
			return err
		}
		if order.Status != "CREATED" {
			return common.Conflict("order items can only be changed when status is CREATED")
		}
		p, err := tx.Product.WithContext(ctx).Where(tx.Product.ID.Eq(in.ProductID)).First()
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NotFound("product not found")
			}
			return err
		}
		if _, err := tx.OrderItem.WithContext(ctx).Where(tx.OrderItem.OrderID.Eq(id), tx.OrderItem.ProductID.Eq(in.ProductID)).First(); err == nil {
			return common.Conflict("product already exists in order; update its quantity instead")
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		item := &model.OrderItem{OrderID: id, ProductID: p.ID, Quantity: in.Quantity, UnitPriceCents: p.PriceCents}
		if err := tx.OrderItem.WithContext(ctx).Create(item); err != nil {
			return err
		}
		return recalcOrderTotal(ctx, tx, id)
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	detail, err := h.loadOrder(ctx, h.q, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("order.item_added", "order_id", id, "product_id", in.ProductID, "quantity", in.Quantity)
	common.OK(c, detail)
}

func (h *Handler) UpdateOrderItem(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	itemID, parseErr := strconv.ParseInt(c.Param("item_id"), 10, 64)
	if parseErr != nil || itemID <= 0 {
		h.fail(c, common.BadRequest("invalid item_id"))
		return
	}
	var in itemQuantityInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, common.BadRequest(err.Error()))
		return
	}
	ctx := c.Request.Context()
	err := h.q.Transaction(func(tx *query.Query) error {
		order, err := tx.Order.WithContext(ctx).Where(tx.Order.ID.Eq(id)).First()
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NotFound("order not found")
			}
			return err
		}
		if order.Status != "CREATED" {
			return common.Conflict("order items can only be changed when status is CREATED")
		}
		if _, err := tx.OrderItem.WithContext(ctx).Where(tx.OrderItem.ID.Eq(itemID), tx.OrderItem.OrderID.Eq(id)).First(); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NotFound("order item not found")
			}
			return err
		}
		if _, err := tx.OrderItem.WithContext(ctx).Where(tx.OrderItem.ID.Eq(itemID), tx.OrderItem.OrderID.Eq(id)).Updates(map[string]any{"quantity": in.Quantity}); err != nil {
			return err
		}
		return recalcOrderTotal(ctx, tx, id)
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	detail, err := h.loadOrder(ctx, h.q, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("order.item_updated", "order_id", id, "item_id", itemID, "quantity", in.Quantity)
	common.OK(c, detail)
}

func (h *Handler) RemoveOrderItem(c *gin.Context) {
	id, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil || id <= 0 {
		h.fail(c, common.BadRequest("invalid id"))
		return
	}
	itemID, parseErr := strconv.ParseInt(c.Param("item_id"), 10, 64)
	if parseErr != nil || itemID <= 0 {
		h.fail(c, common.BadRequest("invalid item_id"))
		return
	}
	ctx := c.Request.Context()
	err := h.q.Transaction(func(tx *query.Query) error {
		order, err := tx.Order.WithContext(ctx).Where(tx.Order.ID.Eq(id)).First()
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NotFound("order not found")
			}
			return err
		}
		if order.Status != "CREATED" {
			return common.Conflict("order items can only be changed when status is CREATED")
		}
		if _, err := tx.OrderItem.WithContext(ctx).Where(tx.OrderItem.ID.Eq(itemID), tx.OrderItem.OrderID.Eq(id)).First(); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NotFound("order item not found")
			}
			return err
		}
		if _, err := tx.OrderItem.WithContext(ctx).Where(tx.OrderItem.ID.Eq(itemID), tx.OrderItem.OrderID.Eq(id)).Delete(); err != nil {
			return err
		}
		return recalcOrderTotal(ctx, tx, id)
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	detail, err := h.loadOrder(ctx, h.q, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	middleware.LoggerFrom(ctx).Info("order.item_removed", "order_id", id, "item_id", itemID)
	common.OK(c, detail)
}
