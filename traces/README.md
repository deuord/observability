# traces（L + T：日志 + 链路联动）

`traces/` 是 `logs/` 的演进版：**同一个 Go 应用、同一套日志栈**，在此基础上叠加 Traces——

- 日志里的 `trace_id` 不再是随机兜底 ID，而是来自真实的 OTel span context；同一条请求的 stdout JSON、Loki 日志、Tempo 链路三者 `trace_id` 完全一致。
- Alloy 一个入口同时收日志和链路，分别转给 Loki 和 Tempo。
- Grafana 里从一条日志点 `TraceID` 跳到 Tempo 链路；在 Trace 里点 `Logs for this span` 又跳回 Loki 里同一 `trace_id` 的日志。

## 相比 logs 阶段多了什么

| 层 | 变化 |
| --- | --- |
| SDK | 新增 `otlptracehttp` + `sdk/trace`；原来只有 logs SDK |
| 埋点 | 新增 `telemetry/trace.go`：`NewTracerProvider`（AlwaysSample）+ `TracingMiddleware`（建 root span、写 `X-Trace-ID`、把 `trace_id`/`span_id` 绑进 slog logger） |
| 中间件 | `router.New` 把 `TracingMiddleware` 套在 `AccessLogMiddleware` 外层；accesslog 删掉随机 `trace_id`，只保留 `request_id` |
| 业务 span | `service.GetOrder`、`db.FindByID` 各建一个子 span，失败 `RecordError`；HTTP 5xx 把 root span 标成 Error |
| 启动/退出 | `main.go` 同时初始化 LoggerProvider + TracerProvider；退出先停 HTTP，再按 LIFO 先 Shutdown Tracer 再 Shutdown Logger |
| Alloy | 原来只有 `otlphttp → Loki`；现在 `otlp` receiver 的 logs 给 Loki、traces 给 Tempo（共用 batch processor） |
| 栈 | compose 多了 Tempo、MySQL 独立数据目录和初始化脚本；Grafana 多一个 Tempo 数据源和双向跳转配置 |
| 端口 | 应用 8080→8081、Loki 3100→3101、MySQL 3308→3309、Grafana 3000→3001、Alloy 14317/14318→24317/24318；Tempo 3201 |

## 数据流

```text
                     ┌─ stdout JSON（本地看）
slog（teeHandler）───┤
                     └─ otelslog → OTLP HTTP :24318 ─┐
otel/trace SDK ────── OTLP HTTP :24318 ─────────────┤
                                                      ▼
                                                 Alloy :4317/:4318
                                                   ├─ otlphttp → Loki  http://loki:3100/otlp/v1/logs
                                                   └─ otlp     → Tempo :4317
                                                      ▼
                                      Grafana :3001  Loki ⇄ Tempo 双向跳转
```

## 目录结构

```text
main.go                 # 6 个环境变量直接读；初始化 Logger + Tracer Provider；HTTP server；优雅退出
model/order.go          # Order 实体 + ErrNotFound
dao/order.go            # SQL 查询 + db.FindByID span
service/order.go        # 业务规则（故障模拟）+ service.GetOrder span
handler/order.go        # HTTP 入口，参数解析 / 错误翻译 / JSON 响应
router/router.go        # 路由注册：TracingMiddleware(AccessLogMiddleware(mux))
middleware/accesslog.go # 访问日志 http.access（trace_id/span_id 来自 span，另带 request_id/...）
telemetry/log.go        # teeHandler：stdout JSON + 官方 otelslog 桥
telemetry/trace.go      # TracerProvider、TracingMiddleware、LoggerFrom/WithLogger
initdb/001_init.sql     # 首次启动建 orders 表并写入两条示例订单
loki-config.yaml        # 与 logs 阶段相同（7 天保留期、allow_structured_metadata）
tempo-config.yaml       # Tempo 3.1.1 单体，本地 WAL/blocks
alloy-config.alloy      # 一个 OTLP 入口，扇出到 Loki 和 Tempo
grafana-datasources.yaml# Loki derivedFields + Tempo tracesToLogsV2
docker-compose.yml      # MySQL + Loki + Tempo + Alloy + Grafana
```

module 路径为 `observability/traces`。环境变量：`ADDR`（默认 `:8081`）、`OTEL_LOG_ENDPOINT` / `OTEL_TRACE_ENDPOINT`（默认都 `localhost:24318`）、`DB_ADDR`（默认 `127.0.0.1:3309`）、`DB_PASSWORD`（默认 `rootpass`）。

## 启动

```bash
cd traces
docker compose up -d      # MySQL 3309 + Loki 3101 + Tempo 3201 + Alloy 24317/24318 + Grafana 3001
go run .                  # 应用监听 :8081
```

首次启动 MySQL 会自动执行 `initdb/001_init.sql`，建 `orders` 表并写入两条示例订单（数据落在 gitignore 的 `mysql_data/`）。

发请求：

```bash
curl -i 'http://localhost:8081/api/order?id=1'            # 200，3 个 span
curl -i 'http://localhost:8081/api/order?id=1&fail=1'     # 500 simulated: db timeout，root span 标 Error，2 个 span
curl -i 'http://localhost:8081/api/order?id=9999'         # 404，db.FindByID 和 service.GetOrder span 记 Error，3 个 span
```

响应头 `X-Trace-ID` 与控制台 JSON 日志里的 `trace_id`、Loki 里的 `trace_id`、Tempo 的 Trace ID 是同一个值。

## 验证

```bash
# 1) 从响应头拿 trace_id
curl -s -D - -o /dev/null 'http://localhost:8081/api/order?id=1' | grep -i x-trace-id

# 2) Tempo 查链路（宿主机 3201）
curl -s 'http://localhost:3201/api/traces/<trace_id>' | python3 -m json.tool

# 3) Loki 按 trace_id 查日志（Loki 里 trace_id 是 Structured Metadata，可直接当标签过滤）
curl -s -G 'http://localhost:3101/loki/api/v1/query_range' \
  --data-urlencode 'query={service_name="order-api"} | trace_id="<trace_id>"' | python3 -m json.tool
```

本机实测（2026-12-22）：正常请求 `GET /api/order` 的 trace 有 3 个嵌套 span `GET /api/order → service.GetOrder → db.FindByID`；Loki 按同一 trace_id 查到 `http.access` 和 `order query ok` 两条日志；`fail=1` 的 trace root span 状态 `STATUS_CODE_ERROR`，Loki 查到 `http.access` 和 `order query failed`（带 `err=simulated: db timeout`）。

## Grafana 里怎么点

打开 http://localhost:3001 （admin / admin）→ Explore：

1. **日志 → 链路**：数据源选 Loki，查 `{service_name="order-api"}`。展开日志行，`trace_id` 字段旁会出现 `TraceID` 链接（`derivedFields`，matcherType=label 匹配 Structured Metadata 里的 `trace_id`），点它直接打开 Tempo 里这条 Trace。
2. **链路 → 日志**：数据源选 Tempo → 搜 Trace ID（或按服务名搜）→ 打开 Trace → 点某个 span 详情里的 `Logs for this span`，跳回 Loki 并自动加上 `trace_id="..."` 过滤（`tracesToLogsV2.filterByTraceID`）。

为什么 `filterBySpanID: false`：一条请求只在 root span 上绑了 logger，日志里的 `span_id` 都是 root span 的 ID；子 span（service/dao）的 span_id 不同，按 span_id 过滤会查不到。按 `trace_id` 过滤才能把整条请求的日志都捞出来。

## 配置要点

- `alloy-config.alloy`：`otelcol.receiver.otlp` 的 output 同时给 logs 和 traces；`otelcol.exporter.otlp`（去 Tempo）默认开 TLS，连容器内明文 gRPC 必须写 `tls { insecure = true }`，否则报 `tls: first record does not look like a TLS handshake`。
- `tempo-config.yaml`：本地校验用 `docker run ... grafana/tempo:3.1.1 -config.file=... -config.verify=true`（`-config.verify` 带值，必须写 `=true`）。
- `grafana-datasources.yaml`：provisioning 里 `$` 要写成 `$$`，所以 `url: '$${__value.raw}'` 实际生效为 `${__value.raw}`；`tracesToLogsV2` 的 `tags` 把 span 的 `service.name` 映射到 Loki 标签 `service_name`。
- `tempo` 宿主机端口用 3201：本机已有 env-tempo-1 容器占用 3200（同时占用 4317/4318）。
- `loki-config.yaml`：与 logs 阶段一致，`allow_structured_metadata: true`；`retention_period: 168h` + compactor 7 天保留。

## 当前边界

- 这是 L + T 阶段；Metrics（RED 指标、告警）留给 `metrics/` 阶段继续叠加。
- `logs/` 作为第一阶段快照保持原样（随机 `trace_id`），用于对照；本目录不回写它。
- 追踪 `AlwaysSample` 全采，仅学习用；生产需按流量采样。
