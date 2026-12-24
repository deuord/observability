package router

import (
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"

	"observability/metrics/common"
	"observability/metrics/handler"
	"observability/metrics/middleware"
	"observability/metrics/query"
)

func New(q *query.Query) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	// otelgin 必须套在 AccessLog 外层：先建 HTTP server span，日志才能拿到真实 trace_id。
	r.Use(gin.Recovery(), otelgin.Middleware("order-api"), middleware.AccessLog())
	r.NoRoute(func(c *gin.Context) { common.Fail(c, common.NotFound("route not found")) })

	h := handler.New(q)
	r.GET("/api/health", h.Health)
	api := r.Group("/api")
	{
		api.POST("/customers", h.CreateCustomer)
		api.GET("/customers", h.ListCustomers)
		api.GET("/customers/:id", h.GetCustomer)
		api.PUT("/customers/:id", h.UpdateCustomer)
		api.DELETE("/customers/:id", h.DeleteCustomer)

		api.POST("/products", h.CreateProduct)
		api.GET("/products", h.ListProducts)
		api.GET("/products/:id", h.GetProduct)
		api.PUT("/products/:id", h.UpdateProduct)
		api.DELETE("/products/:id", h.DeleteProduct)

		api.POST("/orders", h.CreateOrder)
		api.GET("/orders", h.ListOrders)
		api.GET("/orders/:id", h.GetOrder)
		api.PUT("/orders/:id", h.UpdateOrder)
		api.DELETE("/orders/:id", h.DeleteOrder)
		api.POST("/orders/:id/items", h.AddOrderItem)
		api.PUT("/orders/:id/items/:item_id", h.UpdateOrderItem)
		api.DELETE("/orders/:id/items/:item_id", h.RemoveOrderItem)
	}
	return r
}
