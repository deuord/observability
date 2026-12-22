# logs（已跑通）

Go 示例服务通过 OTel Go Logs 稳定版 SDK 发送日志到 Alloy，Alloy 转给 Loki 原生 OTLP 端点，Grafana 查询展示；同一条日志同时以 JSON 行打到 stdout。

链路：`slog` → `teeHandler`（stdout JSON + 官方 `otelslog` 桥）→ OTLP `localhost:14318` → Alloy → Loki `/otlp/v1/logs` → Grafana

## 目录结构（按职责分目录，不套 internal/，不建 config 包）

```text
main.go                 # 4 个环境变量直接读、组装、优雅退出（先停 HTTP 再 flush OTel）
model/order.go          # Order 实体 + ErrNotFound
dao/order.go            # SQL 查询，ErrNoRows -> ErrNotFound
service/order.go        # 业务规则（故障模拟）
handler/order.go        # HTTP 入口，参数解析 / 错误翻译 / JSON 响应
router/router.go        # 路由注册 + 套中间件
middleware/accesslog.go # 访问日志 http.access（trace_id/request_id/method/path/status/body_size/latency_ms/client_ip）
telemetry/log.go        # teeHandler：stdout JSON + 官方 otelslog 桥，约 50 行
```

调用链：`main → router.New(db) → handler.Order(db) → service.GetOrder → dao.FindByID → model.Order`。
module 路径为 `observability/logs`，4 个环境变量（`ADDR` / `OTEL_LOG_ENDPOINT` / `DB_ADDR` / `DB_PASSWORD`）在 `main.go` 里直接读。

## 启动

```bash
cd logs
docker compose up -d      # MySQL 3308 + Loki 3100 + Alloy 14317/14318 + Grafana 3000
go run .
```

另一个终端发请求（`initdb/001_init.sql` 已删，库的初始化视本地情况而定；`/api/health` 不查库）：

```bash
curl -i 'http://localhost:8080/api/health'
curl -i 'http://localhost:8080/api/order?id=1&fail=1'
```

Ctrl+C 会先 `srv.Shutdown` 再 `provider.Shutdown`，把 BatchProcessor 里未发的日志 flush 出去。

## 查询

Grafana → Explore → 数据源选 Loki：

```logql
{service_name="order-api", service_namespace="logstudy", deployment_environment_name="local"}
{service_name="order-api"} | severity_text="ERROR"
```

原生 OTLP 端点下日志行（Body）就是 `msg`（如 `http.access`、`order query failed`），`severity_text` / `trace_id` / `method` / `status` / `body_size` / `latency_ms` / `client_ip` 等字段在 Structured Metadata 里，点 `>` 展开即可，不需要 `| json` 解析。

## 配置要点

- `loki-config.yaml`:`limits_config.allow_structured_metadata: true`，7 天保留期（`retention_period: 168h` + `compactor`）
- `alloy-config.alloy`:`otelcol.receiver.otlp → otelcol.processor.batch → otelcol.exporter.otlphttp`，client.endpoint 填 `http://loki:3100/otlp`（otlphttp 自动拼 `/v1/logs`，不要另设 `logs_endpoint`）
- 宿主机 OTLP 端口用 14317/14318，避开本机其他项目占用的 4317/4318

## 当前边界

`trace_id` 还是 `newID(16)` 随机生成的兜底 ID，接 Traces 后换成真实 span context；Metrics 和告警尚未接入。
