# 04 · Provider 装配的三种方式

这一篇回答两个问题：

1. OpenTelemetry 的 Tracer / Meter / Logger 到底要「显式传」还是「设全局」？有没有「Trace 显式，Metrics / Logs 全局」这种官方分工？
2. 这个仓库的 logs / traces / metrics 三个模块为什么用了三种不同的装配方式，各自代价是什么？

## 1. 先给结论

- **OTel 规范对三个信号一视同仁**：API 都 SHOULD 提供「设置/读取全局默认 Provider」的入口，也都不禁止你创建多个 Provider 实例。
- **没有「Trace 必须显式、Metrics / Logs 用全局」的官方规定**。用不用全局是工程风格选择，与信号种类无关。
- 真正该用来选的维度是**代码角色**：`main`（组合根）还是可复用组件 / 库；要不要同进程多个 Provider；要不要测试隔离。
- 可执行的建议：
  - 应用入口（main）里 `otel.Set*Provider` 注册一次全局默认，样板最少，官方入门示例也是这样；
  - 可复用库 / 组件不要替宿主改全局：从参数或 option 接收 Provider，没传才用 `otel.Get*Provider()` 兜底；
  - 需要多个 Provider、多租户或测试隔离时，一切显式传。
- 「显式传」不等于只能一个参数一个参数地传：也可以像 metrics 模块那样收进 `telemetry.Providers` 结构体，依然是显式注入。

## 2. 规范原文：三信号是对称的

| 信号 | 规范里的「全局默认」要求 |
| --- | --- |
| Traces | "Normally, the TracerProvider is expected to be accessed from a central place. Thus, the API SHOULD provide a way to set/register and access a global default TracerProvider." |
| Metrics | "Normally, the MeterProvider is expected to be accessed from a central place. Thus, the API SHOULD provide a way to set/register and access a global default MeterProvider." |
| Logs | 同构：LoggerProvider 也定义全局默认（`otel.SetLoggerProvider` / `otel.GetLoggerProvider`）。 |

出处：[Trace API #tracerprovider](https://opentelemetry.io/docs/specs/otel/trace/api/#tracerprovider)、[Metrics API #meterprovider](https://opentelemetry.io/docs/specs/otel/metrics/api/#meterprovider)、[Logs API #loggerprovider](https://opentelemetry.io/docs/specs/otel/logs/api/#loggerprovider)。

关于多实例，Trace 规范还写了 "implementations SHOULD allow creating an arbitrary number of TracerProvider instances"——**「全局默认」只能有一个，Provider 实例可以有任意多个**。

OTel Go 的官方文档同样两种都演示：

- [Go Getting Started](https://opentelemetry.io/docs/languages/go/getting-started/) 用 `otel.SetTracerProvider(tp)`、`otel.SetMeterProvider(mp)`；
- [Go Instrumentation](https://opentelemetry.io/docs/languages/go/instrumentation/) 也直接教 `otel.SetTracerProvider` / `otel.SetMeterProvider` / `otel.SetLoggerProvider`，并说明大量 instrumentation 库「默认使用全局 MeterProvider，未设置时是 no-op」。

## 3. 常见误读

| 说法 | 判断 | 实际情况 |
| --- | --- | --- |
| Trace 偏显式，Metrics / Logs 偏全局，是官方规律 | ✗ | 三个信号规范同构，没有这种官方分工；这是经验印象 |
| 不显式传 Tracer 容易丢 span / context 断裂 | ✗ | trace context 在 `context.Context` 里，靠 `tracer.Start(ctx, ...)` 和继续往下传 ctx；Tracer 来自全局还是参数不影响传播。不传 ctx 才会断 |
| 全局 Provider 不是线程安全的 | ✗ | Go 的全局 provider 是并发安全的；真实代价是测试间共享可变状态、一个进程只有一个全局默认 |
| 一个进程只能有一个 TracerProvider | ✗ | 只是「全局默认」有一个；可以创建任意多个实例并显式传 |
| 全局注册有 init 顺序坑 | 部分对 | Go 的全局封装会在 `Set*Provider` 时替换之前拿到的 no-op Tracer；但在 Set 之前已开始的 span 仍是 no-op。规则是：处理请求前把 SDK / Provider 初始化好（见 `go.opentelemetry.io/otel/internal/global`） |
| 官方不鼓励从全局拿 Tracer | 未找到依据 | 规范与 OTel Go 官方文档都提供并演示全局默认入口；「库不要设全局」的工程建议不等于「不许读全局」 |

## 4. 本仓库的三种装配方式（只作教学对照）

> 注意：三个模块选三种方式，是为了同一个仓库里能并排对照，**不是**在宣称 logs 就该全局、traces 就该显式、metrics 就该用 struct。真实项目请选一种统一用。

| 方式 | 模块 | 关键代码 | 好处 | 代价 |
| --- | --- | --- | --- | --- |
| 1 / 3 全局注册 | logs | `main.go`：`otel.SetLoggerProvider(provider)`；`telemetry/log.go`：`otelslog.NewHandler("logstudy")` 不传 `WithLoggerProvider`，otelslog 内部调 `otel.GetLoggerProvider()` 取到它 | 样板最少；调用方无感 | 全局默认只有一份，所有消费者共用；测试共享全局，改了不恢复就会互相影响（可用 t.Cleanup 恢复）；依赖藏在全局里，看 handler 签名看不出来 |
| 2 / 3 构造器逐参注入 | traces | `main.go`：`router.New(q, tracerProvider)`、`otelgorm.WithTracerProvider(tracerProvider)`；`router/router.go`：`New(q *query.Query, tracerProvider trace.TracerProvider)` → `otelgin.WithTracerProvider(tracerProvider)` | 依赖在签名上可见；可注入替身；可多实例 | 依赖变多就要改签名和所有调用点 |
| 3 / 3 Provider 聚合结构 | metrics | `telemetry/providers.go`：`type Providers struct { Tracer trace.TracerProvider; Meter metric.MeterProvider }`；`main.go`：`telemetry.Providers{Tracer: tracerProvider, Meter: metricProvider}` → `router.New(q, providers)`；router 用 `providers.Tracer` / `providers.Meter` 传给 otelgin | 调用签名稳定；同类依赖集中 | 多一层本项目自定义的 struct（不是 OTel API）；字段是否为 nil 要自己保证 |

三条链路最终都落在 otelgin 的同一个入口：

```go
otelgin.Middleware("order-api",
    otelgin.WithTracerProvider(...),
    otelgin.WithMeterProvider(...),
)
```

区别只在**这两个 Provider 从哪里来**：全局 `Get*Provider()`、函数参数、还是聚合 struct 的字段。

## 5. 看代码的顺序

1. [logs/main.go](../logs/main.go) → [logs/telemetry/log.go](../logs/telemetry/log.go)：`otel.SetLoggerProvider` + 不传 option 的 `otelslog.NewHandler`。
2. [traces/main.go](../traces/main.go) → [traces/router/router.go](../traces/router/router.go)：`router.New(q, tracerProvider)` / `otelgin.WithTracerProvider(tracerProvider)`。
3. [metrics/telemetry/providers.go](../metrics/telemetry/providers.go) → [metrics/main.go](../metrics/main.go) → [metrics/router/router.go](../metrics/router/router.go)：`telemetry.Providers`。

可以自己验证「到底谁用了全局」：

```bash
grep -rn --include='*.go' "SetTracerProvider\|SetMeterProvider\|SetLoggerProvider" .
grep -rn --include='*.go' "otel\.GetTracerProvider\|otel\.GetMeterProvider\|otel\.GetLoggerProvider" .
grep -rn --include='*.go' "otel\.Tracer(\|otel\.Meter(\|otel\.Logger(" .
```

第一条里真正的调用只有 `logs/main.go` 的 `otel.SetLoggerProvider(provider)`（另外两处是注释）；第二条只命中注释，业务代码没有直接调 `otel.Get*Provider()`（是 otelslog 等内部读全局）；第三条没有输出，业务代码也没有直接调 `otel.Tracer/Meter/Logger`，都是通过 otelgin / otelgorm / otelslog 或显式 option 拿到。

## 6. 一张备查表：谁接受 Provider 参数

| 组件 | 显式传的 option | 不传时会怎样 |
| --- | --- | --- |
| `otelgin` | `otelgin.WithTracerProvider(tp)` / `otelgin.WithMeterProvider(mp)` | 读 `otel.GetTracerProvider()` / `otel.GetMeterProvider()` |
| `otelgorm` | `otelgorm.WithTracerProvider(tp)` | 读全局（本仓库 traces/metrics 都显式传） |
| `otelslog` | `otelslog.WithLoggerProvider(lp)` | 读 `otel.GetLoggerProvider()` |
| `runtime` | `runtime.WithMeterProvider(mp)` | 读全局（本仓库显式传） |

所以「要不要设全局」的判断方法是：**看用到的组件有没有 option 入口、你有没有把 Provider 传进去**。只要所有消费者都拿到显式 Provider，`Set*Provider` 就不是必需的；反之，有组件只能读全局（或不传 option），就必须在启动时 Set 一次。
