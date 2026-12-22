# traces（已跑通）

Go 示例服务通过 OTel Go Traces SDK 把 span 发到 Alloy，Alloy 转给 Tempo，Grafana 查询展示；同一条控制台 JSON 日志里带真实 `trace_id` / `span_id`，和 Tempo 里的链路一一对应。

链路：`otel/sdk/trace` → OTLP HTTP `localhost:24318` → Alloy `otelcol.receiver.otlp → batch → exporter.otlp` → Tempo `:4317` → Grafana `:3001`

## 目录结构（按职责分目录，不套 internal/，不建 config 包）

```text
main.go             # 2 个环境变量直接读、init TracerProvider、HTTP server、优雅退出
telemetry/trace.go  # TracerProvider（AlwaysSample）+ TracingMiddleware（root span、trace_id 注入日志和响应头）
handler/order.go    # /api/health、/api/order：参数解析 / 错误翻译 / JSON 响应
service/order.go    # 业务层，产生 service.GetOrder → db.FindByID 两层子 span
model/order.go      # Order 实体 + ErrNotFound
```

module 路径为 `observability/traces`。不依赖 MySQL，内置两条静态订单数据，直接就能跑。

## 启动

```bash
cd traces
docker compose up -d      # Tempo 3200 + Alloy 24317/24318 + Grafana 3001
go run .                  # 应用监听 :8081
```

发个请求（`fail=1` 会在 span 上 `RecordError`，瀑布图里能看到错误标记）：

```bash
curl -i 'http://localhost:8081/api/order?id=1&fail=1'
curl -i 'http://localhost:8081/api/order?id=9999'
```

响应头 `X-Trace-ID` 和控制台日志里的 `trace_id` 一致。Ctrl+C 会先 `srv.Shutdown` 再 `provider.Shutdown`，把 BatchSpanProcessor 里未发的 span flush 到 Tempo。

## 验证

```bash
# 把 X-Trace-ID 换成响应头里的值
curl -s 'http://localhost:3200/api/traces/<trace_id>' | python3 -m json.tool
``]

Grafana 打开 http://localhost:3001 → Explore → 数据源选 Tempo → 搜 Trace ID，能看到 3 层嵌套 span：

```text
GET /api/order         (root span，TracingMiddleware 创建)
└── service.GetOrder   (带 order.id 属性)
    └── db.FindByID    (模拟 20ms 耗时；失败时 RecordError)
```

## 配置要点

- `tempo-config.yaml`：Tempo 3.1.1 单体模式（`stream_over_http_enabled: true` + `storage.trace.backend: local`），WAL 和 blocks 存在 `tempo-data` 卷；默认保留 336h（14 天）
- `alloy-config.alloy`:`otelcol.exporter.otlp` 默认开 TLS，连容器内明文 gRPC 必须写 `tls { insecure = true }`，否则报 `tls: first record does not look like a TLS handshake`
- 宿主机端口与 `logs/` 错开：Alloy 24317/24318、Grafana 3001、应用 8081；`OTEL_TRACE_ENDPOINT` 默认 `localhost:24318`

## 当前边界

这是独立的 Traces 练习，没有和 `logs/` 的 Loki 打通；`logs/` 里的 `trace_id` 仍是随机兜底 ID。跨支柱联动（从 Loki 日志跳到 Tempo）作为下一步再做。
