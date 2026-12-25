package telemetry

import (
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// Providers 把 otelgin 需要的两个 Provider 打成一个依赖对象。
//
// 装配方式 3 / 3：Provider 聚合结构（Dependencies struct）。
// 相比 traces 的逐个参数、logs 的全局注册，这里把同属「遥测供给端」的
// TracerProvider 与 MeterProvider 收进一个 struct，由 main 填好、router.New 接收。
// 好处：调用点不会因为新增一个 Provider 就改签名；新增字段只改结构体和构造处。
// 注意：这不是 OTel 提供的 API，只是本模块自己的依赖结构体。
type Providers struct {
	Tracer trace.TracerProvider
	Meter  metric.MeterProvider
}
