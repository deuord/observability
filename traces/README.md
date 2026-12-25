# traces（L + T：日志 + 链路联动）

`traces/` 是 `logs/` 的累积演进版：**同一套 Gin + GORM Gen + MySQL 四表 CRUD 应用、同一套日志栈**，在此基础上叠加 OpenTelemetry Traces、Tempo 和自动埋点——

- HTTP 入口不再手写 span，`router.New(q, tracerProvider)` 把 TracerProvider 显式传给 `otelgin.Middleware("order-api", otelgin.WithTracerProvider(tracerProvider))`，自动为每个请求建 HTTP server span；
- DB 访问不再手写 span，GORM OTel 插件自动为每条 ORM 查询建 DB client span；
- 请求中间件从 OTel span context 取真实 `trace_id`/`span_id`，响应头 `X-Trace-ID`、stdout JSON 日志、Loki 日志、Tempo 链路四者一致；
- Alloy 一个 OTLP 入口同时收日志和链路，分别转给 Loki 与 Tempo；Grafana 里日志 ⇄ 链路双向跳转。

**Provider 装配方式：构造器逐参显式注入（2 / 3）**——`main` 把 `tracerProvider` 传给 `router.New(q, tracerProvider)`，router 再交给 `otelgin.WithTracerProvider(tracerProvider)`；otelgorm 也用同一个显式 provider，全程不设全局。三种方式对照见 [docs/04-provider-wiring.md](../docs/04-provider-wiring.md)。

## 相比 logs 阶段多了什么

| 层 | 变化 |
| --- | --- |
| HTTP 埋点 | 新增 OTel `otelgin` 中间件自动建 HTTP SERVER span，记录 method、route、url.path、status 等属性 |
| DB 埋点 | 新增 `gorm.io/plugin/opentelemetry` 的 `otelgorm` 插件，所有 GORM 查询自动建 DB CLIENT span，parent 是指当次请求的 HTTP span |
| 手动 span | 无。`telemetry/trace.go` 只负责 `NewTracerProvider`（OTLP HTTP exporter + BatchSpanProcessor + resource + AlwaysSample），没有自定义 StartSpan/TracingMiddleware |
| 日志关联 | `middleware/accesslog.go` 注册在 otelgin 之后，从 `trace.SpanContextFromContext` 读 TraceID/SpanID，绑定到请求级 slog logger（`trace_id`、`span_id`、`request_id`），handler 复用 `middleware.LoggerFrom` |
| 中间件顺序 | `gin.Recovery() → otelgin.Middleware("order-api", otelgin.WithTracerProvider(tracerProvider)) → middleware.AccessLog()`，顺序必须保持：先有 span，日志才能拿到真实 trace_id |
| Provider | main 初始化 LoggerProvider + TracerProvider，分别显式传给 otelslog handler、otelgorm 和 router.New 的 otelgin（不设全局）；退出时 HTTP Shutdown 后按 LIFO 先 Shutdown Tracer 再 Shutdown Logger |
| Alloy / 栈 | 复用 traces 的 Alloy（OTLP receiver 的 logs 给 Loki、traces 给 Tempo）；compose 含 MySQL + Loki + Tempo + Alloy + Grafana |
| 端口 | 应用 8080→8081、Loki 3100→3101、MySQL 3308→3309、Grafana 3000→3001、Alloy 14317/14318→24317/24318；Tempo 宿主机 3201 |

## 数据流

```text
                     ┌─ stdout JSON（本地看）
slog（teeHandler）───┤
                     └─ otelslog → OTLP HTTP :24318 ─┐
otel/trace SDK（otelgin + GORM 插件自动埋点）──────────┤
                                                      ▼
                                                 Alloy :4317/:4318
                                                   ├─ otlphttp → Loki  http://loki:3100/otlp/v1/logs
                                                   └─ otlp     → Tempo :4317
                                                      ▼
                                      Grafana :3001  Loki ⇄ Tempo 双向跳转
```

## 目录结构

```text
main.go                   # 6 个环境变量直接读；初始化 Logger + Tracer Provider；GORM 挂 OTel 插件；HTTP server；优雅退出
common/response.go        # 与 logs 相同的统一响应/分页结构与错误映射；handler 直接调用 Gin 的 c.ShouldBindJSON，路径/查询参数用 c.Param/c.Query 与 strconv
handler/{handler,customer,product,order}.go  # 同样的四表 CRUD 接口；用 middleware.LoggerFrom 写请求级日志
router/router.go          # gin.Recovery + otelgin.Middleware("order-api", otelgin.WithTracerProvider(tracerProvider)) + middleware.AccessLog；全部 REST 路由
middleware/accesslog.go   # 从真实 span 取 trace_id/span_id，写 X-Trace-ID/X-Request-ID 与 http.access
model/*.gen.go            # GORM Gen 从 3309 库真实表生成的四实体（不要手改）
query/*.gen.go            # GORM Gen 生成的类型安全查询层（不要手改）
cmd/gen/main.go           # go run ./cmd/gen 重新生成；默认 DSN 指向 3309
telemetry/log.go          # teeHandler：stdout JSON + 官方 otelslog 桥（与 logs 相同）
telemetry/trace.go        # NewTracerProvider：OTLP HTTP exporter、BatchSpanProcessor、resource、AlwaysSample
initdb/01_schema.sql      # 四张表 customers/products/orders/order_items
initdb/02_seed.sql        # 3 个客户、5 个商品、2 个订单、3 条订单明细
loki-config.yaml          # 7 天保留期、allow_structured_metadata
tempo-config.yaml         # Tempo 3.1.1 单体，本地 WAL/blocks，OTLP 4317/4318，HTTP 3200
alloy-config.alloy        # otelcol.receiver.otlp → batch → 扇出 Loki(otlphttp) 与 Tempo(otlp gRPC)
grafana-datasources.yaml  # Loki derivedFields(TraceID→Tempo) + Tempo tracesToLogsV2(→Loki)
docker-compose.yml        # MySQL + Loki + Tempo + Alloy + Grafana
```

module 路径为 `observability/traces`。环境变量：`ADDR`（默认 `:8081`）、`OTEL_LOG_ENDPOINT` / `OTEL_TRACE_ENDPOINT`（默认都 `localhost:24318`）、`DB_ADDR`（默认 `127.0.0.1:3309`）、`DB_PASSWORD`（默认 `rootpass`）。资源属性（两 Provider 共用）：`service.name=order-api`、`service.namespace=logstudy`、`deployment.environment.name=local`。TracerProvider 的 service.name 是 `order-api`，otelgin Middleware 的 tracer 名也是 `order-api`。

## 启动与重建

```bash
cd traces
docker compose up -d      # MySQL 3309 + Loki 3101 + Tempo 3201 + Alloy 24317/24318 + Grafana 3001
go run .                  # 应用监听 :8081
```

首次启动（`mysql_data/` 为空）时 MySQL 自动执行 `initdb/01_schema.sql` 与 `02_seed.sql`。要重置本地示例库：

```bash
cd traces
docker compose down
rm -rf mysql_data         # 确认当前目录是 traces/ 再删；仅本地示例数据
docker compose up -d
```

表结构变化后在 traces 目录重新生成查询层：

```bash
go run ./cmd/gen          # 默认连 127.0.0.1:3309/logstudy；可用 GEN_DSN 覆盖
```

## 接口与业务规则

业务代码与 [logs 阶段](../logs/README.md#接口)相同：同一套四表 `customers`/`products`/`orders`/`order_items`，同一套 REST 路径（`/api/health` 概览；`/api/customers`、`/api/products`、`/api/orders` 及 `/api/orders/:id/items[/:item_id]`），同一套统一响应 `{code,message,data}`、分页、校验、订单金额快照/重算与状态机规则。区别只在端口（基地址 `http://localhost:8081`）、数据库端口（3309）和链路埋点。详细请求字段、校验与状态规则见 [logs/README.md 的接口章节](../logs/README.md#接口)。

简要规则：客户邮箱唯一，被订单引用的客户不可删；商品被订单明细引用不可删；建单要求客户/商品存在、明细非空且不重复 `product_id`，事务内快照商品当前单价并计算 `total_cents`；明细仅 CREATED 订单可加改删且每次重算总价（改数量保留原单价）；状态迁移仅 CREATED→PAID→SHIPPED、CREATED→CANCELLED（同状态幂等），其他迁移 409；仅 CREATED/CANCELLED 订单可删。`stock` 只存储不做库存扣减/回补。

## 自动埋点说明（关键点）

1. `router.New(q, tracerProvider)` 使用 `gin.New()`，中间件顺序为 `gin.Recovery()`、`otelgin.Middleware("order-api", otelgin.WithTracerProvider(tracerProvider))`、`middleware.AccessLog()`；otelgin 建 HTTP server span 并把 span context 放进 `c.Request.Context()`。
2. `middleware.AccessLog` 在 c.Next() 前读取 `trace.SpanContextFromContext` 的 TraceID/SpanID，生成 `request_id`，创建 `slog.Default().With("trace_id", traceID, "span_id", spanID, "request_id", requestID)` 存入请求 context；handler 通过 `middleware.LoggerFrom(ctx)` 取同一个 logger。响应头 `X-Trace-ID` 为 32 位 hex，`X-Request-ID` 为 12 位 hex（随机生成）。
3. `main.go` 用 GORM 创建连接后执行 `db.Use(otelgorm.NewPlugin(otelgorm.WithTracerProvider(tracerProvider), otelgorm.WithAttributes(attribute.String("db.namespace", "logstudy")), otelgorm.WithoutQueryVariables(), otelgorm.WithoutMetrics()))`，再把 db 交给 `query.Use(db)`。每个 GORM 方法都带 `WithContext(ctx)`，插件从 ctx 取当前 HTTP span 作为 parent，自动生成 DB CLIENT span。
4. `otelgorm.WithoutQueryVariables()` 保留 `db.query.text` 的 SQL 模板（`?` 占位）而不记录 SQL 参数值；`WithoutMetrics()` 表示当前阶段不产出 DB 指标。插件自动标注 `db.system.name=mysql`、`db.operation.name`、`db.collection.name`、`db.query.text`、`server.address` 等。
5. `telemetry/trace.go` 的 TracerProvider 用 OTLP HTTP（默认 `localhost:24318`）、BatchSpanProcessor、AlwaysSample；学习项目全采，生产需按流量采样。

## 验证

两栈启动后先做 HTTP CRUD 冒烟：

```bash
python3 scripts/smoke_crud.py http://localhost:8081
# 通过时输出：OK http://localhost:8081: 407 checks passed
```

脚本同 logs 阶段，覆盖 407 项断言（四表真实增删改查、统一响应、分页校验、唯一/引用冲突、事务金额、状态机等）；每次运行用时间戳后缀生成测试数据，可重复运行但会留下少量测试记录。

### 看链路与日志是否关联

```bash
# 1) 发请求，从响应头拿 trace_id
curl -i 'http://localhost:8081/api/orders?page=1&page_size=2'

# 2) Tempo 查链路（宿主机 3201）
curl -s 'http://localhost:3201/api/traces/<trace_id>' | python3 -m json.tool

# 3) Loki 按 trace_id 查日志（trace_id 是 Structured Metadata，可直接当标签过滤）
curl -s -G 'http://localhost:3101/loki/api/v1/query_range' \
  --data-urlencode 'query={service_name="order-api"} | trace_id="<trace_id>"' | python3 -m json.tool
```

本机实测（2026-12-24，自动埋点版本）：

- `GET /api/orders?page=1&page_size=2`（200）：3 个 span，根 `GET /api/orders`（SERVER，`http.route=/api/orders`、status 200），两个子 span `select orders`（CLIENT，parent 为根 span：分页查询 `SELECT * FROM orders ORDER BY ... LIMIT ?` 与 `SELECT count(*) FROM orders`）。Loki 按同一 trace_id 查到 1 条 `http.access`。
- `GET /api/orders/999999`（404）：2 个 span，根 `GET /api/orders/:id`（url.path=/api/orders/999999、status 404），子 span `select orders` 带 `WHERE orders.id = ?`；Loki 查到 `http.access` 与 `request failed` 两条，同一 trace_id。
- `POST /api/customers`（201）：4 个 span，根 `POST /api/customers`（status 201），子 span 依次为查重 `select customers`、`insert customers`、回填 `select customers`（SQL 参数用 `?` 占位）；Loki 查到 `http.access` 与 `customer.created` 两条。

三条请求都验证了：响应头 X-Trace-ID == Tempo traceId == Loki 每条日志的 `trace_id`；Loki 日志的 `span_id` == Tempo 根 HTTP span 的 SpanID（Tempo API 返回的 `spanId` 是 base64，Loki 里是 hex；手动比对需 `base64.b64decode(spanId).hex()`，例如 `base64.b64decode('hJEPO063dC4=').hex() == '84910f3b4eb7742e'`）。业务日志由请求级 logger 发出，绑定的是 HTTP 根 span 的 span_id；DB 子 span 由 GORM 插件自动产生，没有手动往 DB span 上打日志。

Loki 里的日志行 Body 是纯消息文本（`http.access` 等），severity/trace_id/span_id/method/path/status/latency_ms 等都在 Structured Metadata，展开即可。GET 列表只产生 `http.access` 一条日志是正常的（ListOrders 没有业务事件日志）。

## Grafana 里怎么点

打开 http://localhost:3001（admin / admin）→ Explore：

1. **日志 → 链路**：数据源选 Loki，查 `{service_name="order-api"}`。展开日志行，`trace_id` 旁会出现 `TraceID` 链接（`derivedFields`，matcherType=label 匹配 Structured Metadata 的 `trace_id`），点它直接打开 Tempo 对应的 Trace。
2. **链路 → 日志**：数据源选 Tempo → 搜 Trace ID（或按服务名搜）→ 打开 Trace → 点某个 span 详情里的 `Logs for this span`，跳回 Loki 并自动加 `trace_id="..."` 过滤（`tracesToLogsV2.filterByTraceID`）。

为什么 `filterBySpanID: false`：所有请求日志里的 `span_id` 都是 HTTP 根 span 的 ID（请求级 logger 在 otelgin 创建根 span 后绑定），而 GORM 自动产生的 DB 子 span 的 span_id 不同；日志全挂在 trace 维度，按 span_id 过滤只能命中根 span 或查不到 DB span 的日志，所以按 trace_id 过滤才能一次看全这条请求。

## 配置要点

- `alloy-config.alloy`：`otelcol.receiver.otlp` 的 output 同时给 logs 和 traces；`otelcol.exporter.otlp`（去 Tempo）默认开 TLS，连容器内明文 gRPC 必须写 `tls { insecure = true }`，否则报 `tls: first record does not look like a TLS handshake`。
- `tempo-config.yaml`：本地校验用 `docker run ... grafana/tempo:3.1.1 -config.file=... -config.verify=true`（`-config.verify` 带值，必须写 `=true`）。
- `grafana-datasources.yaml`：provisioning 里 `$` 要写成 `$$`，所以 `url: '$${__value.raw}'` 实际生效为 `${__value.raw}`；`tracesToLogsV2` 的 `tags` 把 span 的 `service.name` 映射到 Loki 标签 `service_name`。
- Tempo 宿主机端口用 3201：本机已有 env-tempo-1 容器占用 3200（同时占用 4317/4318）。
- `loki-config.yaml`：与 logs 阶段一致，`allow_structured_metadata: true`；`retention_period: 168h` + compactor 7 天保留。

## 当前边界

- 这是 L + T 阶段；Metrics（RED 指标、Prometheus）已在 [metrics/](../metrics/README.md) 阶段继续叠加。
- 链路仅有 HTTP 与 DB 自动埋点，没有手写业务子 span；追踪 `AlwaysSample` 全采，仅学习用。
- `logs/` 作为第一阶段快照仍是随机 trace_id 的日志版；`traces/` 是复制后演进，Business CRUD 规则两阶段一致，但不要反向把 Tempo/Tracing 回写进 logs。
