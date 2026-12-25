# metrics（L + T + M：日志 + 链路 + 指标）

`metrics/` 是 `traces/` 的累积演进版：**同一套 Gin + GORM Gen + MySQL 四表 CRUD 应用、同一套 Loki + Tempo + Grafana 栈**，在此基础上叠加 OpenTelemetry Metrics SDK 与 Prometheus——

- `otelgin` 从 `router.New` 收到的 `telemetry.Providers.Meter` 显式拿到 MeterProvider 后，自动产出 HTTP 服务端 RED 指标（`http.server.request.duration`、`http.server.request.body.size`、`http.server.response.body.size`）；
**Provider 装配方式：Providers 聚合结构（3 / 3）**——`telemetry.Providers{Tracer, Meter}` 由 main 填好、`router.New(q, providers)` 接收，再分别传给 otelgin 的 WithTracerProvider / WithMeterProvider。三种方式对照见 [docs/04-provider-wiring.md](../docs/04-provider-wiring.md)。

- `go.opentelemetry.io/contrib/instrumentation/runtime` 的 `runtime.Start()` 自动产出 Go 运行时指标（goroutine、内存、GC、调度等）；
- Alloy 一个 OTLP 入口同时收 logs / traces / metrics：logs 给 Loki、traces 给 Tempo、metrics 经 `otelcol.exporter.prometheus` 转给 Prometheus Remote Write；
- Grafana 预置 `Order API · 三支柱总览（L+T+M）` 看板：请求速率 / 5xx 错误率 / P95 延迟 / Go 运行时指标 + Loki 日志 + Tempo 链路，三支柱在一个页面里对照。

## 相比 traces 阶段多了什么

| 层 | 变化 |
| --- | --- |
| 指标埋点 | 无自定义指标封装。新增 `telemetry/metric.go` 的 `NewMeterProvider`（OTLP HTTP exporter + PeriodicReader + CumulativeTemporality + resource），`main.go` 初始化后放进 `telemetry.Providers` 传给 `router.New`，退出时 Shutdown |
| 自动 RED | `otelgin` v0.73.0 自动产出 HTTP 请求时长直方图与请求/响应体大小；`router.New` 改收 `telemetry.Providers`（`Tracer` / `Meter` 两个字段），并给 otelgin 加 `otelgin.WithMeterProvider(providers.Meter)` |
| 自动 Runtime | `runtime.Start(runtime.WithMeterProvider(provider))` 自动采集 Go 运行时指标 |
| Alloy | OTLP receiver 的 `metrics` 输出 → batch → `otelcol.exporter.prometheus` → `prometheus.remote_write`；另加 `prometheus.exporter.self "alloy"` 采集 Alloy 自身指标 |
| Prometheus | 新增 `prom/prometheus:v3.5.0`，启动参数 `--web.enable-remote-write-receiver`，配置 `prometheus.yml`（15s 自采） |
| Grafana | 新增 Prometheus 数据源（uid `prometheus`）与 `grafana-dashboards.yaml` / `grafana-dashboard.json` 预置看板 |
| 端口 | 应用 8081→8082、Loki 3101→3102、MySQL 3309→3310、Tempo 3201→3202、Grafana 3001→3002、Alloy 24317/24318→34317/34318；Prometheus 9090 |

## 数据流

```text
                     ┌─ stdout JSON（本地看）
slog（teeHandler）───┤
                     └─ otelslog → OTLP HTTP :34318 ─┐
otel/trace SDK（otelgin + GORM 插件自动埋点）────────┤
otel/metric SDK（otelgin RED + runtime.Start）───────┤
                                                    ▼
                                              Alloy :4317/:4318
                                                ├─ otlphttp → Loki       http://loki:3100/otlp/v1/logs
                                                ├─ otlp     → Tempo      :4317
                                                └─ prometheus exporter → prometheus.remote_write → Prometheus :9090/api/v1/write
                                                    ▼
                    Grafana :3002  Loki ⇄ Tempo ⇄ Prometheus（预置看板）
```

## 目录结构

```text
main.go                   # 7 个环境变量直接读；初始化 Logger + Tracer + Meter Provider；GORM 挂 OTel 插件；HTTP server；优雅退出
common/response.go        # 与 traces 相同的统一响应/分页结构与错误映射；handler 直接调用 Gin 的 c.ShouldBindJSON，路径/查询参数用 c.Param/c.Query 与 strconv
handler/{handler,customer,product,order}.go  # 同样的四表 CRUD 接口；用 middleware.LoggerFrom 写请求级日志
router/router.go          # gin.Recovery + otelgin.Middleware(..., 从 telemetry.Providers 取 Tracer / Meter) + middleware.AccessLog；全部 REST 路由
middleware/accesslog.go   # 从真实 span 取 trace_id/span_id，写 X-Trace-ID/X-Request-ID 与 http.access
model/*.gen.go            # GORM Gen 从 3310 库真实表生成的四实体（不要手改）
query/*.gen.go            # GORM Gen 生成的类型安全查询层（不要手改）
cmd/gen/main.go           # go run ./cmd/gen 重新生成；默认 DSN 指向 3310
telemetry/log.go          # teeHandler：stdout JSON + 官方 otelslog 桥（与 traces 相同）
telemetry/trace.go        # NewTracerProvider：OTLP HTTP exporter、BatchSpanProcessor、resource、AlwaysSample
telemetry/metric.go       # NewMeterProvider：OTLP HTTP exporter、PeriodicReader、CumulativeTemporality、resource、runtime.Start
telemetry/providers.go    # Providers 聚合结构：Tracer / Meter 两个 Provider 字段（装配方式 3 / 3）
initdb/01_schema.sql      # 四张表 customers/products/orders/order_items
initdb/02_seed.sql        # 3 个客户、5 个商品、2 个订单、3 条订单明细
loki-config.yaml          # 7 天保留期、allow_structured_metadata
tempo-config.yaml         # Tempo 3.1.1 单体，本地 WAL/blocks，OTLP 4317/4318，HTTP 3200
prometheus.yml            # Prometheus 自采配置（15s）
alloy-config.alloy        # otelcol.receiver.otlp → batch → 扇出 Loki / Tempo / Prometheus Remote Write
grafana-datasources.yaml  # Loki + Tempo + Prometheus 三条数据源，配 derivedFields 与 tracesToLogsV2
grafana-dashboards.yaml   # Grafana dashboard provider（folder: logstudy）
grafana-dashboard.json    # Order API · 三支柱总览（L+T+M）预置看板
docker-compose.yml        # MySQL + Loki + Tempo + Prometheus + Alloy + Grafana
```

module 路径为 `observability/metrics`。环境变量：`ADDR`（默认 `:8082`）、`OTEL_LOG_ENDPOINT` / `OTEL_TRACE_ENDPOINT` / `OTEL_METRIC_ENDPOINT`（默认都 `localhost:34318`）、`DB_ADDR`（默认 `127.0.0.1:3310`）、`DB_PASSWORD`（默认 `rootpass`）。资源属性（三个 Provider 共用）：`service.name=order-api`、`service.namespace=logstudy`、`deployment.environment.name=local`。

## 启动与重建

```bash
cd metrics
docker compose up -d      # MySQL 3310 + Loki 3102 + Tempo 3202 + Prometheus 9090 + Alloy 34317/34318 + Grafana 3002
go run .                  # 应用监听 :8082
```

首次启动（`mysql_data/` 为空）时 MySQL 自动执行 `initdb/01_schema.sql` 与 `02_seed.sql`。要重置本地示例库：

```bash
cd metrics
docker compose down
rm -rf mysql_data         # 确认当前目录是 metrics/ 再删；仅本地示例数据
docker compose up -d
```

表结构变化后在 metrics 目录重新生成查询层：

```bash
go run ./cmd/gen          # 默认连 127.0.0.1:3310/logstudy；可用 GEN_DSN 覆盖
```

## 接口与业务规则

业务代码与 [traces 阶段](../traces/README.md#接口与业务规则)完全相同：同一套四表 `customers`/`products`/`orders`/`order_items`，同一套 REST 路径与统一响应 `{code,message,data}`、分页、校验、订单金额快照/重算与状态机规则；区别只在端口（基地址 `http://127.0.0.1:8082`）、数据库端口（3310）和指标埋点。

## 指标说明（关键点）

1. `telemetry/metric.go` 用 `otlpmetrichttp.New(WithEndpoint, WithInsecure, WithTemporalitySelector(metric.CumulativeTemporalitySelector))` 导出到 Alloy，PeriodicReader 默认每 60s 推送一次；学习项目用 Cumulative（累计）语义，方便 Prometheus rate 计算。
2. `runtime.Start(runtime.WithMeterProvider(provider))` 自动注册 Go runtime 指标观测器，输出 `go.goroutine.count`、`go.memory.allocated`、`go.memory.used`、`go.gc.*` 等；这是 `go.opentelemetry.io/contrib/instrumentation/runtime` 提供的标准仪表，没有手写 gauge。
3. `otelgin` 在显式收到 MeterProvider 后自动产出 `http.server.request.duration`（直方图，等宽 bucket，秒）、`http.server.request.body.size` 与 `http.server.response.body.size`；标签含 `http.request.method`、`http.route`、`http.response.status_code`、`server.address`。
4. OTLP→Prometheus 转换（Alloy `otelcol.exporter.prometheus` + Prometheus Remote Write）把 `service.name` / `service.namespace` 映射成 `job="logstudy/order-api"`（附 `target_info`），**没有** `service_name` 标签；查询应用指标请用 `job="logstudy/order-api"`。Alloy 自身指标在 `job="integrations/self"`。
5. `otelgorm` 仍保持 `WithoutMetrics()`：本阶段只做 HTTP RED + Go runtime 指标，DB 指标可按需要再打开。

## 验证

```bash
python3 scripts/smoke_crud.py http://127.0.0.1:8082
# 通过时输出：OK http://127.0.0.1:8082: 407 checks passed
```

注：本机 macOS 系统代理可能会拦截 Python urllib 对 `localhost` 的请求返回 502，用 `127.0.0.1` 可绕过；`curl` 不受影响。

### 看指标是否入库

```bash
# 1) 应用所有指标名（约 17 个，另含 target_info）
curl -s -G "http://localhost:9090/api/v1/series" \
  --data-urlencode 'match[]={job="logstudy/order-api"}' | python3 -m json.tool

# 2) RED：请求速率（按路由与状态码）
curl -s -G "http://localhost:9090/api/v1/query" \
  --data-urlencode 'query=sum by (http_route, http_response_status_code) (rate(http_server_request_duration_seconds_count{job="logstudy/order-api"}[5m]))' | python3 -m json.tool

# 3) Duration P95
curl -s -G "http://localhost:9090/api/v1/query" \
  --data-urlencode 'query=histogram_quantile(0.95, sum by (le, http_route) (rate(http_server_request_duration_seconds_bucket{job="logstudy/order-api"}[5m])))' | python3 -m json.tool

# 4) Go runtime
curl -s -G "http://localhost:9090/api/v1/query" \
  --data-urlencode 'query=go_goroutine_count{job="logstudy/order-api"}' | python3 -m json.tool
```

本机实测（2026-12-24）：`job="logstudy/order-api"` 下 2606 个 series、17 个指标名（HTTP RED 三组 count/sum/bucket、`go_goroutine_count`、`go_memory_allocated_bytes_total`、`go_memory_used_bytes`、`go_config_gogc_percent` 等 + `target_info`）；`rate(http_server_request_duration_seconds_count{job="logstudy/order-api"}[5m])` 能查到真实请求速率，`go_memory_allocated_bytes_total` 等 runtime 指标同样有值；Alloy 自身指标 `job="integrations/self"` 也已入库。

### Grafana 看板

打开 http://localhost:3002（admin / admin）→ Dashboards → `logstudy` 目录 → `Order API · 三支柱总览（L+T+M）`：

- 上排：请求速率 Rate、5xx 错误率、P95 延迟（Prometheus / `job="logstudy/order-api"`）；
- 中排：Go Goroutines 与 Go 已分配内存；
- 下排：Loki 日志（展开 `trace_id` 跳 Tempo）与 Tempo 链路（点 `Logs for this span` 跳回 Loki）。

Explore 中同样可以按 `job="logstudy/order-api"` 查 RED 指标，或按 `X-Trace-ID` 在 Tempo 与 Loki 之间跳转（配置与 [traces 阶段](../traces/README.md#grafana-里怎么点)一致）。

## 当前边界

- Alloy 直接用 `otelcol.exporter.prometheus` + `prometheus.remote_write` 写本地 Prometheus，适合学习；生产多副本/长期存储通常改用 Prometheus 抓取 Alloy 的 `/metrics` 或写入 Mimir/Thanos。
- 没有配置告警规则与 SLO；指标联动靠 `http.route` / `job` 与日志/链路的 `service.name`，没有自定义 business metric。
- 三个子项目 `logs/`、`traces/`、`metrics/` 互不 import，各自独立运行。
