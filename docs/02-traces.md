# 02 · 链路（L+T）：从零搭建与按需修改指南

> 前置：先按 [01-logs.md](01-logs.md) 把 L 阶段跑通。本文只讲「在 L 上叠加什么、为什么、怎么验、怎么改」，不重复日志部分。
> 本仓库参考实现：[traces/](../traces/README.md)。核心原则：**HTTP/DB 埋点全用官方自动埋点，不手写 span、不造自定义 Tracing 封装**。

## 目录

1. [加上 T 后解决了什么问题](#1-加上-t-后解决了什么问题)
2. [整体链路与职责划分](#2-整体链路与职责划分)
3. [版本与依赖](#3-版本与依赖)
4. [从零叠加：按顺序做 6 步](#4-从零叠加按顺序做-6-步)
5. [配置逐项解释：为什么这么写、改哪里](#5-配置逐项解释为什么这么写改哪里)
6. [验收清单：确认日志⇄链路真的关联](#6-验收清单确认日志链路真的关联)
7. [按需修改：常见演进方向](#7-按需修改常见演进方向)
8. [常见坑与排查](#8-常见坑与排查)
9. [本仓库参考文件](#9-本仓库参考文件)

## 1. 加上 T 后解决了什么问题

L 阶段能看到「这条请求报了错」，但看不到「时间花在哪个 SQL、哪个下游调用」。T 阶段让同一个 `trace_id` 串起三类证据：

- **HTTP server span**：`otelgin.Middleware` 自动建，记录 method、route、status、耗时；
- **DB client span**：`otelgorm` 插件自动建，parent 是当次 HTTP span，记录 SQL 模板（不记录参数值）；
- **日志**：从真实 OTel span context 取 `trace_id`/`span_id`，不再随机生成；Grafana 里日志和链路可以双向点击跳转。

## 2. 整体链路与职责划分

```text
Go 应用
  ├─ slog（teeHandler）─→ stdout JSON + otelslog → OTLP HTTP :24318 ─┐
  ├─ TracerProvider（otelgin / otelgorm 自动埋点）──────────────────┤
  │                                                                ▼
  │                                                     Alloy :4317/:4318
  │                                                       ├─ otlphttp → Loki :3100/otlp/v1/logs
  │                                                       └─ otlp(gRPC, TLS insecure) → Tempo :4317
  │                                                                ▼
  └─ 响应头 X-Trace-ID == Loki 日志 trace_id == Tempo traceId
                          Grafana :3001  Loki ⇄ Tempo 双向跳转
```

| 组件 | 只负责什么 | 不负责什么 |
| --- | --- | --- |
| `otelgin` | 给每个 HTTP 请求建 SERVER span，并把 span context 放进 `c.Request.Context()` | 不写业务日志 |
| `otelgorm` | 给每条 GORM 操作建 CLIENT span，自动从 ctx 取 parent | 不记录 SQL 参数值（用 `WithoutQueryVariables()`） |
| `middleware.AccessLog` | 从 span context 读 `trace_id`/`span_id`，绑定到请求级 slog logger 与响应头 | 不生成随机 trace_id，不创建 span |
| `telemetry/trace.go` | 建 TracerProvider（OTLP HTTP + BatchSpanProcessor + resource + Sampler），由调用方显式传给 otelgin / otelgorm | 不设全局，不写任何 StartSpan 助手 |
| Alloy | 一个 OTLP 入口同时接 logs 与 traces，分别扇出 | 不做采样/改写 |
| Tempo | 存储与查询 trace，本地 WAL + blocks | 不做日志存储 |
| Grafana | 配 `derivedFields` 与 `tracesToLogsV2` 实现双向跳转 | 不参与数据写入 |

## 3. 版本与依赖

在 L 阶段已有依赖上追加（版本以本仓库为准）：

```bash
go get go.opentelemetry.io/otel/trace@v1.48.0
go get go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp@v1.48.0
go get go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin@v0.73.0
go get gorm.io/plugin/opentelemetry@v0.1.16
go mod tidy
```

注意 `otelgin` v0.73.0 需要 `go.opentelemetry.io/otel` v1.48.0 / Go 1.26+；版本不匹配会编译失败。
另外 Go 1.27 环境下 `gorm.io/gen v0.3.29` 拉入的旧 `x/tools` 与 `dbresolver` 会编译报错，需升 `golang.org/x/tools v0.54.0` 与 `gorm.io/plugin/dbresolver v1.6.2`。

后端镜像：Tempo `grafana/tempo:3.1.1`，其余与 L 阶段相同（Loki 3.7.9、Alloy v1.23.0、Grafana 11.5.1）。

## 4. 从零叠加：按顺序做 6 步

### 第 1 步：加 Tempo 容器与 `tempo-config.yaml`

`tempo-config.yaml` 最小配置（见 [traces/tempo-config.yaml](../traces/tempo-config.yaml)）：

```yaml
stream_over_http_enabled: true
server:
  http_listen_port: 3200
distributor:
  receivers:
    otlp:
      protocols:
        grpc:
          endpoint: "0.0.0.0:4317"
        http:
          endpoint: "0.0.0.0:4318"
storage:
  trace:
    backend: local
    wal:
      path: /var/tempo/wal
    local:
      path: /var/tempo/blocks
usage_report:
  reporting_enabled: false
```

compose 里挂 `./tempo-config.yaml:/etc/tempo/config.yaml:ro` 与卷 `tempo-data:/var/tempo`，命令 `-config.file=/etc/tempo/config.yaml`；宿主机端口映射到 `3201:3200`（3200 常被本机其他 Tempo 占用，容器内仍是 3200）。
本地校验配置用 `docker run --rm -v ... grafana/tempo:3.1.1 -config.file=... -config.verify=true`（`=true` 必须带值）。

### 第 2 步：Alloy 增加 traces 输出

在 `otelcol.receiver.otlp` 与 `otelcol.processor.batch` 的 `output` 里加 `traces = [otelcol.exporter.otlp.default.input]`；新增 exporter：

```hcl
otelcol.exporter.otlp "default" {
  client {
    endpoint = "tempo:4317"
    tls { insecure = true }
  }
}
```

**必须写 `tls { insecure = true }`**：`otelcol.exporter.otlp` 默认开 TLS，而 Tempo 4317 是明文 gRPC，否则报 `tls: first record does not look like a TLS handshake`。

### 第 3 步：应用侧加 `telemetry/trace.go`

见 [traces/telemetry/trace.go](../traces/telemetry/trace.go)：

```go
exporter, err := otlptracehttp.New(ctx,
    otlptracehttp.WithEndpoint(endpoint), // host:port，不含 http://
    otlptracehttp.WithInsecure(),         // 明文 HTTP
)
provider := sdktrace.NewTracerProvider(
    sdktrace.WithBatcher(exporter),
    sdktrace.WithResource(resource.NewWithAttributes("",
        attribute.String("service.name", "order-api"),
        attribute.String("service.namespace", "logstudy"),
        attribute.String("deployment.environment.name", "local"),
    )),
    sdktrace.WithSampler(sdktrace.AlwaysSample()),
)
// provider 由 main 显式传给 router.New / otelgorm（不设全局）
```

**resource 属性必须与 `telemetry/log.go` 完全一致**，否则 Grafana 的 tracesToLogsV2 按 `service.name` 映射标签时对不上。

`main.go` 里先初始化 LoggerProvider，再初始化 TracerProvider；`tracerProvider` 不设全局，而是显式传给 `router.New(q, tracerProvider)`（再交给 otelgin）与 `otelgorm.WithTracerProvider(tracerProvider)`。defer 按 LIFO 执行，退出时会自动「先 Shutdown Tracer、再 Shutdown Logger」，保证最后一批 span 和日志都发出去。这种「构造器逐参显式注入」是三种装配方式中的 **2 / 3**，另外两种（logs 的全局注册、metrics 的 Providers 聚合结构）见 [04 · Provider 装配的三种方式](04-provider-wiring.md)。

### 第 4 步：router 加 otelgin，middleware 改读真实 span

`router.New(q, tracerProvider)` 把 main 里的 provider 显式传给 otelgin；中间件顺序是整套链路的关键，不能颠倒：

```go
r.Use(
	gin.Recovery(),
	otelgin.Middleware("order-api", otelgin.WithTracerProvider(tracerProvider)),
	middleware.AccessLog(),
)
```

1. `otelgin.Middleware("order-api", otelgin.WithTracerProvider(tracerProvider))` 先建 HTTP server span，并把 span context 注入 `c.Request.Context()`；
2. `middleware.AccessLog()` 随后从 `trace.SpanContextFromContext(c.Request.Context())` 读取 `TraceID().String()` / `SpanID().String()`，用它们构造请求级 logger 与 `X-Trace-ID` 响应头。

相比 L 阶段，[traces/middleware/accesslog.go](../traces/middleware/accesslog.go) 只改了两处：`traceID/spanID` 来源、logger 多带一个 `span_id`；`request_id` 仍是 6 字节随机值。

### 第 5 步：GORM 挂 OTel 插件

在 `gorm.Open` 之后、`query.Use(db)` 之前：

```go
db.Use(otelgorm.NewPlugin(
    otelgorm.WithTracerProvider(tracerProvider),
    otelgorm.WithAttributes(attribute.String("db.namespace", "logstudy")),
    otelgorm.WithoutQueryVariables(),
    otelgorm.WithoutMetrics(),
))
```

前提是**所有 GORM 调用都带 `WithContext(ctx)`**（本项目用 GORM Gen，每个方法链都传 `ctx`），插件才能从 ctx 拿到当前 HTTP span 作为 parent；否则会生成孤立 trace。
`WithoutQueryVariables()` 保留 `db.query.text` 的 `?` 占位模板，不记录 SQL 参数值；`WithoutMetrics()` 表示这个阶段不产出 DB 指标。

### 第 6 步：Grafana 配双向跳转

在 [traces/grafana-datasources.yaml](../traces/grafana-datasources.yaml) 中，Loki 加 `derivedFields`，Tempo 加 `tracesToLogsV2`：

```yaml
# Loki 侧
jsonData:
  derivedFields:
    - name: TraceID
      matcherType: label
      matcherRegex: trace_id
      url: '$${__value.raw}'
      datasourceUid: tempo

# Tempo 侧
jsonData:
  tracesToLogsV2:
    datasourceUid: loki
    spanStartTimeShift: '-5m'
    spanEndTimeShift: '5m'
    filterByTraceID: true
    filterBySpanID: false
    customQuery: false
    tags:
      - key: service.name
        value: service_name
```

`$${__value.raw}` 里的 `$$` 是 Grafana Provisioning 的转义写法，生效后是 `${__value.raw}`；写成单个 `$` 会被 provisioner 当成环境变量吃掉。

## 5. 配置逐项解释：为什么这么写、改哪里

| 参数 / 代码 | 含义 | 为什么这么写 / 怎么改 |
| --- | --- | --- |
| `otelgin.Middleware("order-api", otelgin.WithTracerProvider(tracerProvider))` | 第一个参数作为 tracer 名与 SERVER span 的 `service.name` 兜底；option 显式传入 TracerProvider | 改成你的服务名；和 resource 的 `service.name` 保持一致；不要删掉 WithTracerProvider |
| 中间件顺序 | `Recovery → otelgin → AccessLog` | 必须先有 span，日志才能拿到真实 trace_id；把 AccessLog 放前面只会得到全零 trace_id |
| `sdktrace.WithSampler(AlwaysSample())` | 采样策略 | 学习/本地全采；生产按流量改 `TraceIDRatioBased(0.1)` 或 ParentBased |
| `sdktrace.WithBatcher(exporter)` | 批量异步导出 span | 避免每次请求同步阻塞；退出前 Shutdown 才会 flush |
| `otlptracehttp.WithEndpoint/WithInsecure` | OTLP HTTP 地址与明文 | 宿主机跑应用写 `localhost:24318`；应用进 compose 写 `alloy:4318` |
| `otelgorm.WithAttributes(db.namespace)` | 给 DB span 加库名属性 | 多库时填对应库名，便于按库查慢查询 |
| `otelgorm.WithoutQueryVariables()` | 不记录 SQL 参数 | 防止密码/手机号等敏感值进链路；调试需要时可去掉，但注意隐私 |
| `otelgorm.WithoutMetrics()` | 关闭 GORM 自带指标 | 到 M 阶段仍保持关闭，指标用 HTTP RED + runtime；要 DB 指标时删掉该选项 |
| `otelcol.exporter.otlp.client.tls.insecure` | 到 Tempo 的 gRPC 明文 | 容器间明文必须 `true`；生产 TLS 时改为配置 CA 并删掉 |
| `Loki derivedFields.matcherType: label` | 同时匹配标签与 Structured Metadata | 原生 OTLP 把 `trace_id` 放在 Structured Metadata，不能用 `structuredMetadata` 以外的正则解析方式 |
| `Tempo tracesToLogsV2.filterBySpanID: false` | 跳 Loki 时只按 trace_id 过滤 | 所有请求日志都挂在 HTTP 根 span 的 span_id 上，DB 子 span 的 id 不同；按 span_id 过滤会漏日志 |
| `tags: service.name → service_name` | 把 span 服务名映射成 Loki 标签 | 与 Loki 侧 resource 属性对应，改服务名时两边同步 |
| `compose` 宿主机端口 24317/24318、3201 | 避开本机已占用端口 | 容器内端口不动；改宿主机映射后同步改应用 `OTEL_TRACE_ENDPOINT` |

## 6. 验收清单：确认日志⇄链路真的关联

```bash
(cd traces && docker compose up -d)            # 在仓库根执行
curl -s http://localhost:3201/ready            # 期望 ready
(cd traces && go run .)                        # 监听 :8081（另一个终端）

# 1) 发请求，拿 X-Trace-ID
curl -i 'http://localhost:8081/api/orders?page=1&page_size=2' | head -20

# 2) 用 trace_id 查 Tempo，看根 span 和 DB 子 span
curl -s 'http://localhost:3201/api/traces/<trace_id>' | python3 -m json.tool

# 3) 用 trace_id 查 Loki，看日志的 trace_id / span_id
curl -s -G 'http://localhost:3101/loki/api/v1/query_range' \
  --data-urlencode 'query={service_name="order-api"} | trace_id="<trace_id>"' | python3 -m json.tool
```

**必须同时满足的 4 个等式**（本仓库 `/tmp/all_api_trace_check.py` 就是按这个逐接口验的）：

1. 响应头 `X-Trace-ID` == Tempo 根 span 的 `traceId`（32 位 hex）；
2. `X-Trace-ID` == Loki 每条日志 `stream.trace_id`；
3. Loki 日志 `stream.span_id`（16 位 hex）== Tempo **根 HTTP span** 的 `spanId`；
4. DB 查询的 CLIENT span 的 `parentSpanId` == 根 HTTP span 的 `spanId`。

**Tempo API 的坑**：`spanId` / `parentSpanId` 是 **base64**，Loki 里是 hex。比对要 `base64.b64decode(root["spanId"]).hex()`；`traceId` 在 Tempo API 里也是 base64，解码后才是 32 位 hex。根 span 的 `parentSpanId` 为空。span kind 是字符串如 `SPAN_KIND_SERVER` / `SPAN_KIND_CLIENT`，不是数字。

典型预期（本机实测）：

| 请求 | Tempo spans | Loki 日志 |
| --- | --- | --- |
| `GET /api/orders?page=1&page_size=2` (200) | 3：根 `GET /api/orders` + 2 个 `select orders`（分页与 count） | 1 条 `http.access` |
| `GET /api/orders/999999` (404) | 2：根 `GET /api/orders/:id` + `select orders WHERE id=?` | 2 条：`http.access`、`request failed` |
| `POST /api/customers` (201) | 4：根 + 查重 select + insert + 回填 select | 2 条：`http.access`、`customer.created` |
| `POST /api/orders` (201) | 8：根 + 7 个 DB span | 2 条：`http.access`、`order.created` |

Grafana：http://localhost:3001（admin / admin）→ Explore：
- **日志 → 链路**：Loki 查 `{service_name="order-api"}`，展开日志行点 `trace_id` 旁的 `TraceID` 链接；
- **链路 → 日志**：Tempo 搜 Trace ID → 打开 trace → 点 span 详情里的 `Logs for this span`。

再跑全量冒烟：

```bash
python3 scripts/smoke_crud.py http://127.0.0.1:8081   # 407 checks passed
```

## 7. 按需修改：常见演进方向

| 需求 | 改哪里 | 注意点 |
| --- | --- | --- |
| 换服务名 / 多服务部署 | `telemetry/log.go`、`trace.go` 的 `service.name`，`otelgin.Middleware("...", otelgin.WithTracerProvider(tracerProvider))` | 三处与 Grafana 的 `service.name → service_name` 映射一致；不同服务用不同名字 |
| 生产采样 | `sdktrace.WithSampler(...)` 换 `ParentBased(TraceIDRatioBased(0.1))` | 全采只适合学习；采样后日志与链路仍一致，因为采样决定在根 span 做出并随 context 传播 |
| 跨服务链路传播 | 下游 HTTP 调用用 `otelhttp.NewTransport(nil)` 或 `otelhttp.NewClient(...)` | 自动注入/提取 W3C `traceparent`，无需手写 span |
| 加业务子 span | 仅在确实需要细粒度计时处，把 `tracerProvider` 传进组件并用 `tracerProvider.Tracer("...").Start(ctx, "步骤名")` | 不要给每个 CRUD 包装自定义 Tracing 助手；HTTP 和 SQL 已自动覆盖；去掉全局 Set 后不要再调 `otel.Tracer` |
| 看 SQL 参数 | 去掉 `otelgorm.WithoutQueryVariables()` | 敏感字段会进 Tempo，生产慎用 |
| 打开 DB 指标 | 去掉 `otelgorm.WithoutMetrics()` | 同时按 [03-metrics.md](03-metrics.md) 配好 MeterProvider，否则指标无处导出 |
| 换 Tempo 后端 | 改 `tempo-config.yaml` 的 `storage.trace.backend` 为 `s3`/`gcs` | 单体 local 仅适合本地；多副本需对象存储 + memberlist ring |
| 加 Alertmanager | 在 Loki 的 `ruler.alertmanager_url` 写 compose 服务名 | 不是 `localhost` |
| 应用也放进 compose | 删掉宿主机端口映射或仍保留；应用 `OTEL_TRACE_ENDPOINT` 改 `alloy:4318` | 与 Alloy 同网络即可 |

## 8. 常见坑与排查

| 现象 | 原因 | 解法 |
| --- | --- | --- |
| Alloy 报 `tls: first record does not look like a TLS handshake` | `otelcol.exporter.otlp` 默认开 TLS | 在 `client` 下加 `tls { insecure = true }` |
| Tempo 里只有 HTTP span，没有 DB 子 span | GORM 调用没传 `WithContext(ctx)`，或插件装得太晚 | 确保所有 Gen 查询带 ctx；`db.Use(otelgorm...)` 放在 `query.Use(db)` 之前 |
| 所有日志 `trace_id` 都是 `00000000000000000000000000000000` | `AccessLog` 注册在 `otelgin` 之前 | 调整中间件顺序为 `Recovery → otelgin → AccessLog` |
| 所有请求都没有 HTTP span | 删除全局 Set 后没有把 TracerProvider 传给 otelgin | `router.New(q, tracerProvider)`，并给 `otelgin.Middleware(...)` 加 `otelgin.WithTracerProvider(tracerProvider)` |
| Grafana 日志里的 `TraceID` 链接点不开 | `derivedFields` 的 `url` 没写 `$${__value.raw}` 或 `datasourceUid` 不匹配 | 核对 provisioning 文件里的 `$$` 转义与 Tempo 的 `uid` |
| Tempo→Loki 跳转查不到日志 | `filterByTraceID` 没开，或 `service.name`/`service_name` 标签对不上 | 按第 6 节四个等式逐项核对 |
| 手动比对 spanId 永远不相等 | Tempo API 返回 base64，Loki 是 hex | `base64.b64decode(spanId).hex()` 再比 |
| `otelgin` 编译报版本冲突 | `otelgin` v0.73.0 需要 OTel v1.48.0 / Go 1.26+ | 统一升级 `go.opentelemetry.io/otel*` 到 v1.48.0 |
| `go run ./cmd/gen` 报 `invalid array length -delta * delta` 或 `undefined: gorm.Stmt` | `gorm.io/gen v0.3.29` 拉入旧 `x/tools` / `dbresolver` | 升 `golang.org/x/tools v0.54.0`、`gorm.io/plugin/dbresolver v1.6.2` |
| 进程退出丢最后几条 span | 没 Shutdown TracerProvider | defer 中调用 `tracerProvider.Shutdown(ctx)` |

## 9. 本仓库参考文件

| 文件 | 作用 |
| --- | --- |
| [traces/docker-compose.yml](../traces/docker-compose.yml) | MySQL + Loki + Tempo + Alloy + Grafana |
| [traces/tempo-config.yaml](../traces/tempo-config.yaml) | Tempo 3.1.1 单体配置 |
| [traces/alloy-config.alloy](../traces/alloy-config.alloy) | OTLP 扇出 Loki + Tempo |
| [traces/grafana-datasources.yaml](../traces/grafana-datasources.yaml) | 日志 ⇄ 链路双向跳转配置 |
| [traces/telemetry/trace.go](../traces/telemetry/trace.go) | TracerProvider（无自定义 span 助手） |
| [traces/router/router.go](../traces/router/router.go) | 中间件顺序 |
| [traces/middleware/accesslog.go](../traces/middleware/accesslog.go) | 从 span context 取真实 trace_id / span_id |
| [traces/main.go](../traces/main.go) | Logger + Tracer Provider 初始化与退出顺序 |
| [traces/README.md](../traces/README.md) | 本阶段仓库说明与实测记录 |

下一步：加上指标与 RED 看板，继续看 [03-metrics.md](03-metrics.md)。
