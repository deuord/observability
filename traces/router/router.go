package router

import (
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel/trace"

	"observability/traces/common"
	"observability/traces/handler"
	"observability/traces/middleware"
	"observability/traces/query"
)

// 装配方式 2 / 3：构造器逐参显式注入。
// main 创建 TracerProvider → router.New 的参数 → otelgin.WithTracerProvider。
// 不调用 otel.SetTracerProvider，也不读全局：依赖在签名上可见，测试可注入替身，
// 一个进程可以用多个 Provider。代价是依赖变多后签名会越加越长（对比 metrics 的聚合结构）。
func New(q *query.Query, tracerProvider trace.TracerProvider) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	// otelgin 必须套在 AccessLog 外层：先建 HTTP server span，日志才能拿到真实 trace_id。
	r.Use(
		gin.Recovery(),
		otelgin.Middleware("order-api", otelgin.WithTracerProvider(tracerProvider)),
		middleware.AccessLog(),
	)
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
