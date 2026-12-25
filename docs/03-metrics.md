# 03 · 指标（L+T+M）：从零搭建与按需修改指南

> 前置：先按 [01-logs.md](01-logs.md) 与 [02-traces.md](02-traces.md) 把 L+T 跑通。本文只讲「在 L+T 上叠加什么、为什么、怎么验、怎么改」。
> 本仓库参考实现：[metrics/](../metrics/README.md)。核心原则：**HTTP RED 与 Go runtime 全部靠官方自动埋点，不手写指标封装**。

## 目录

1. [加上 M 后解决了什么问题](#1-加上-m-后解决了什么问题)
2. [整体链路与职责划分](#2-整体链路与职责划分)
3. [版本与依赖](#3-版本与依赖)
4. [从零叠加：按顺序做 6 步](#4-从零叠加按顺序做-6-步)
5. [配置逐项解释：为什么这么写、改哪里](#5-配置逐项解释为什么这么写改哪里)
6. [验收清单：确认 RED 与 runtime 指标真的入库](#6-验收清单确认-red-与-runtime-指标真的入库)
7. [按需修改：常见演进方向](#7-按需修改常见演进方向)
8. [常见坑与排查](#8-常见坑与排查)
9. [本仓库参考文件](#9-本仓库参考文件)

## 1. 加上 M 后解决了什么问题

日志能看单条请求，链路能看单次调用，但「过去 5 分钟有多少请求、错误率多少、P95 延迟多少、内存是不是在涨」需要时间聚合——这就是指标。
本阶段得到两类标准指标：

- **RED（Rate / Errors / Duration）**：`otelgin` 通过 `router.New` 收到的 `telemetry.Providers.Meter` 显式拿到 MeterProvider 后，自动产出 `http.server.request.duration`（直方图）、`http.server.request.body.size`、`http.server.response.body.size`；
- **Go runtime**：`go.opentelemetry.io/contrib/instrumentation/runtime` 的 `runtime.Start()` 自动产出 goroutine、内存、GC、调度等指标。

三支柱最终在同一个 Grafana 页面对照：指标发现「某路由 5xx 升高」→ 按 `service_name` 跳 Loki 日志找报错 → 按 `trace_id` 跳 Tempo 看具体 SQL/调用。

## 2. 整体链路与职责划分

```text
Go 应用
  ├─ slog（teeHandler）───────────────────────→ OTLP HTTP :34318 ─┐
  ├─ TracerProvider（otelgin / otelgorm）─────→ OTLP HTTP :34318 ┤
  └─ MeterProvider（otelgin RED + runtime）───→ OTLP HTTP :34318 ┤
                                                                 ▼
                                                       Alloy :4317/:4318
                                                         ├─ otlphttp → Loki :3100/otlp/v1/logs
                                                         ├─ otlp(gRPC) → Tempo :4317
                                                         └─ otelcol.exporter.prometheus
                                                              → prometheus.remote_write
                                                              → Prometheus :9090/api/v1/write
                                                                        ▼
                                                       Grafana :3002（三条数据源 + 总览看板）
```

| 组件 | 只负责什么 | 不负责什么 |
| --- | --- | --- |
| `telemetry/metric.go` + `telemetry/providers.go` | 建 MeterProvider（OTLP HTTP + PeriodicReader + Cumulative + resource），启动 runtime.Start；把 Tracer/Meter 打进 `telemetry.Providers` 结构体交给 router.New | 不定义任何 Counter/Histogram 封装 |
| `otelgin` | 使用显式传入的 MeterProvider 自动记录 HTTP RED 指标 | 不写业务指标 |
| `runtime.Start` | 自动注册 Go runtime 观测器 | 不替代 Prometheus node_exporter（主机指标另配） |
| Alloy | 一个 OTLP 入口收 logs/traces/metrics，分别转发；把 OTLP 指标转成 Prometheus 格式 | 不做指标聚合或告警 |
| Prometheus | 接收 Remote Write、存储时序数据、提供 PromQL | 不从应用直接抓取（本方案是推模式） |
| Grafana | 查 Prometheus / Loki / Tempo，预置看板 | 不参与数据写入 |

## 3. 版本与依赖

在 L+T 已有依赖上追加（逐条 go get，避免一次合并解析失败）：

```bash
go get go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp@v1.48.0
go get go.opentelemetry.io/otel/sdk/metric@v1.48.0
go get go.opentelemetry.io/contrib/instrumentation/runtime@v0.73.0
go mod tidy
```

后端镜像：`prom/prometheus:v3.5.0`；其余与 traces 阶段相同（Loki 3.7.9、Tempo 3.1.1、Alloy v1.23.0、Grafana 11.5.1）。
注意 Docker Hub 直连可能超时，配置镜像源后 `docker pull prom/prometheus:v3.5.0` 即可。

## 4. 从零叠加：按顺序做 6 步

### 第 1 步：加 Prometheus 容器与 `prometheus.yml`

`prometheus.yml` 最小配置（见 [metrics/prometheus.yml](../metrics/prometheus.yml)）：

```yaml
global:
  scrape_interval: 15s
  evaluation_interval: 15s
scrape_configs:
  - job_name: prometheus
    static_configs:
      - targets: ["localhost:9090"]
```

compose 中 Prometheus 服务的关键是启动参数 `--web.enable-remote-write-receiver`，否则 Alloy 推 `/api/v1/write` 会 404：

```yaml
prometheus:
  image: prom/prometheus:v3.5.0
  command:
    - --config.file=/etc/prometheus/prometheus.yml
    - --storage.tsdb.path=/prometheus
    - --web.enable-remote-write-receiver
  ports:
    - "9090:9090"
  volumes:
    - ./prometheus.yml:/etc/prometheus/prometheus.yml:ro
    - prometheus-data:/prometheus
```

### 第 2 步：Alloy 增加 metrics 输出与 Prometheus 导出

在 `otelcol.receiver.otlp` 与 `otelcol.processor.batch` 的 `output` 加 `metrics = [otelcol.exporter.prometheus.default.input]`，再新增：

```hcl
otelcol.exporter.prometheus "default" {
  forward_to = [prometheus.remote_write.default.receiver]
}

prometheus.remote_write "default" {
  endpoint {
    url = "http://prometheus:9090/api/v1/write"
  }
}

// 顺便采集 Alloy 自身指标
prometheus.exporter.self "alloy" { }

prometheus.scrape "alloy" {
  targets    = prometheus.exporter.self.alloy.targets
  forward_to = [prometheus.remote_write.default.receiver]
}
```

用 `docker exec -i <alloy容器> alloy fmt < alloy-config.alloy` 格式化（空块会被写成 `{ }`），再 `docker compose up -d --force-recreate alloy`。

### 第 3 步：应用侧加 `telemetry/metric.go`

见 [metrics/telemetry/metric.go](../metrics/telemetry/metric.go)：

```go
exporter, err := otlpmetrichttp.New(ctx,
    otlpmetrichttp.WithEndpoint(endpoint), // host:port，不含 http://
    otlpmetrichttp.WithInsecure(),
    otlpmetrichttp.WithTemporalitySelector(metric.CumulativeTemporalitySelector),
)
provider := metric.NewMeterProvider(
    metric.WithReader(metric.NewPeriodicReader(exporter)),
    metric.WithResource(resource.NewWithAttributes("",
        attribute.String("service.name", "order-api"),
        attribute.String("service.namespace", "logstudy"),
        attribute.String("deployment.environment.name", "local"),
    )),
)
// provider 放进 telemetry.Providers，由 main 传给 router.New → otelgin（不设全局）
if err := runtime.Start(runtime.WithMeterProvider(provider)); err != nil { ... }
```

**没有把 `telemetry.Providers.Meter` 传给 otelgin，`otelgin` 不会产出任何 HTTP 指标**——`router.New(q, providers)` 接收 `telemetry.Providers`，再通过 `otelgin.WithMeterProvider(providers.Meter)` 传给中间件（见 [metrics/router/router.go](../metrics/router/router.go)）。MeterProvider 必须在 router 构造之前初始化（见 [metrics/main.go](../metrics/main.go)）。本模块用的是**装配方式 3 / 3：`telemetry.Providers` 聚合结构**，对照见 [04 · Provider 装配的三种方式](04-provider-wiring.md)。

`resource` 属性仍与 `telemetry/log.go`、`telemetry/trace.go` 完全一致。

### 第 4 步：Grafana 加 Prometheus 数据源

在 [metrics/grafana-datasources.yaml](../metrics/grafana-datasources.yaml) 增加第三条：

```yaml
  - name: Prometheus
    uid: prometheus
    type: prometheus
    access: proxy
    url: http://prometheus:9090
    editable: true
```

compose 中 Grafana 与 Alloy 的 `depends_on` 都加上 `prometheus`。

### 第 5 步：Provisioning 一个三支柱看板

两个文件：

- [metrics/grafana-dashboards.yaml](../metrics/grafana-dashboards.yaml)：dashboard provider，指向 `/etc/grafana/provisioning/dashboards`，folder 设 `logstudy`；
- [metrics/grafana-dashboard.json](../metrics/grafana-dashboard.json)：7 个 panel（Rate / 5xx / P95 / Goroutines / 内存 / Loki 日志 / Tempo 链路）。

compose 里 Grafana 挂载这两个文件：

```yaml
      - ./grafana-dashboards.yaml:/etc/grafana/provisioning/dashboards/dashboards.yaml:ro
      - ./grafana-dashboard.json:/etc/grafana/provisioning/dashboards/order-api-overview.json:ro
```

每个 panel 用 `"datasource": {"type": "prometheus", "uid": "prometheus"}` 绑定数据源，PromQL 按 `job="logstudy/order-api"` 过滤（见下一节解释）。

Tempo 面板要注意 Grafana 11.5 的支持范围：看板里的 Tempo panel 只能用 `queryType: "traceId"` 按指定 trace ID 展示瀑布图，不支持 `search` / `traceqlSearch`（后端会报 `backend TraceQL search queries are not supported`）。所以这里配了一个 textbox 变量 `${trace_id}`，既可粘贴任意 Trace ID，也可从 Loki 日志面板的 `TraceID` derivedField 直接跳过来；想按条件搜索链路请去 Explore → 选 Tempo → Query type `Search`。

### 第 6 步：应用环境变量与端口错开

`main.go` 增加 `OTEL_METRIC_ENDPOINT`（默认 `localhost:34318`），`defer metricProvider.Shutdown(ctx)`。compose 端口全部错开：DB 3310、Loki 3102、Tempo 3202、Prometheus 9090、Alloy 34317/34318、Grafana 3002；应用基地址 `http://127.0.0.1:8082`。

## 5. 配置逐项解释：为什么这么写、改哪里

### 应用侧

| 参数 / 代码 | 含义 | 为什么这么写 / 怎么改 |
| --- | --- | --- |
| `otlpmetrichttp.WithEndpoint/WithInsecure` | OTLP HTTP 指标目标 | 宿主机跑应用写 `localhost:34318`；进 compose 改 `alloy:4318` |
| `WithTemporalitySelector(CumulativeTemporalitySelector)` | 累计时序（counter 不重置） | Prometheus 的 `rate()` 要求累计语义；Delta 语义会导致 rate 失真 |
| `metric.NewPeriodicReader(exporter)` | 周期推送 | 默认 60s 推一次；想更快看到指标可传 `metric.WithInterval(15*time.Second)` |
| `otelgin.WithMeterProvider(providers.Meter)` | 把 MeterProvider 显式交给 otelgin | 在 `router.New(q, providers)` 中从 `telemetry.Providers` 取出传给 `otelgin.Middleware(...)`；不用设全局 |
| `runtime.Start(runtime.WithMeterProvider(provider))` | 启动 Go runtime 观测器 | 自动产出 `go.goroutine.count`、`go.memory.allocated` 等；不需要手写 gauge |
| `defer metricProvider.Shutdown(ctx)` | 退出前 flush 最后一批 | 不写会丢最后一个周期内的指标 |
| `otelgorm.WithoutMetrics()` | DB 插件仍不开指标 | 本阶段只做 HTTP RED + runtime；要 DB 指标时删掉该选项 |

### Alloy / Prometheus

| 参数 | 含义 | 为什么这么写 / 怎么改 |
| --- | --- | --- |
| `otelcol.exporter.prometheus` | OTLP 指标 → Prometheus  exposition 格式 | 把 OTel 的 `service.name`/`service.namespace` 转成 `job="namespace/name"`，并生成 `target_info` |
| `prometheus.remote_write.default.endpoint.url` | Remote Write 接收地址 | 写 compose 服务名 `http://prometheus:9090/api/v1/write`；换 Mimir/Thanos 时改这里 |
| `--web.enable-remote-write-receiver` | 开启 Prometheus 接收端 | 不加则 Alloy 推送报 404 |
| `prometheus.exporter.self "alloy"` + `prometheus.scrape "alloy"` | 采集 Alloy 自身健康指标 | 落到 `job="integrations/self"`；不需要可删 |
| `prometheus.yml` 的 `scrape_interval` | Prometheus 自采周期 | 影响 `prometheus` 自身与 Alloy 抓取频率；OTLP 推送频率由 PeriodicReader 决定 |

### 指标名与标签（查询前必须知道）

OTLP 经 Alloy 转换后，应用指标**没有 `service_name` 标签**，服务标识在 `job` 里：

| OTel 原始指标 | Prometheus 指标名 | 标签 |
| --- | --- | --- |
| `http.server.request.duration` | `http_server_request_duration_seconds_{count,sum,bucket}` | `job="logstudy/order-api"`、`http_request_method`、`http_route`、`http_response_status_code`、`server_address` |
| `http.server.request.body.size` | `http_server_request_body_size_bytes_{count,sum,bucket}` | 同上 |
| `http.server.response.body.size` | `http_server_response_body_size_bytes_{count,sum,bucket}` | 同上 |
| `go.goroutine.count` | `go_goroutine_count` | `job="logstudy/order-api"` |
| `go.memory.allocated` | `go_memory_allocated_bytes_total` | 同上 |
| resource 属性 | `target_info{job="logstudy/order-api", deployment_environment_name="local"}` | 用于关联服务级元信息 |

**所以查应用指标一律用 `job="logstudy/order-api"`**（若改了 `service.namespace` / `service.name`，job 相应变成 `"新namespace/新name"`）。Alloy 自身指标在 `job="integrations/self"`。

## 6. 验收清单：确认 RED 与 runtime 指标真的入库

```bash
(cd metrics && docker compose up -d)            # 在仓库根执行
curl -s http://localhost:9090/-/ready            # 期望 Prometheus Server is Ready
curl -s http://localhost:3002/api/health         # 期望 database: ok
(cd metrics && go run .)                        # 监听 :8082（另一个终端）

# 1) 造真实请求（给指标产生数据）
python3 scripts/smoke_crud.py http://127.0.0.1:8082   # 407 checks passed

# 2) 等一个 PeriodicReader 周期（默认 60s），然后查指标名
curl -s -G "http://localhost:9090/api/v1/series" \
  --data-urlencode 'match[]={job="logstudy/order-api"}' > /tmp/prom-series.json
python3 -c "import json; d=json.load(open('/tmp/prom-series.json'))['data']; print(len(d), sorted({s['__name__'] for s in d}))"

# 3) RED：请求速率（按路由与状态码）
curl -s -G "http://localhost:9090/api/v1/query" \
  --data-urlencode 'query=sum by (http_route, http_response_status_code) (rate(http_server_request_duration_seconds_count{job="logstudy/order-api"}[5m]))' | python3 -m json.tool

# 4) Duration P95
curl -s -G "http://localhost:9090/api/v1/query" \
  --data-urlencode 'query=histogram_quantile(0.95, sum by (le, http_route) (rate(http_server_request_duration_seconds_bucket{job="logstudy/order-api"}[5m])))' | python3 -m json.tool

# 5) Go runtime
curl -s -G "http://localhost:9090/api/v1/query" \
  --data-urlencode 'query=go_goroutine_count{job="logstudy/order-api"}' | python3 -m json.tool
```

本机实测（2026-12-24）：`job="logstudy/order-api"` 下 17 个指标名、2606 个 series；RED rate 非零；`go_goroutine_count` 为 27；Alloy 自身指标 `job="integrations/self"` 也已入库。

Grafana 看板：http://localhost:3002/d/order-api-overview/ee97368（admin / admin）→ `logstudy` 目录 → `Order API · 三支柱总览（L+T+M）`。验证 provider 是否加载：

```bash
curl -s -u admin:admin http://localhost:3002/api/search | python3 -m json.tool
```

常用 PromQL 速查（把 `job` 换成自己的服务）：

```promql
# 请求速率（按路由）
sum by (http_route) (rate(http_server_request_duration_seconds_count{job="logstudy/order-api"}[5m]))
# 5xx 错误率
sum by (http_route) (rate(http_server_request_duration_seconds_count{job="logstudy/order-api",http_response_status_code=~"5.."}[5m]))
# P95 延迟
histogram_quantile(0.95, sum by (le, http_route) (rate(http_server_request_duration_seconds_bucket{job="logstudy/order-api"}[5m])))
# 平均延迟（sum / count）
sum by (http_route) (rate(http_server_request_duration_seconds_sum{job="logstudy/order-api"}[5m]))
  / sum by (http_route) (rate(http_server_request_duration_seconds_count{job="logstudy/order-api"}[5m]))
# 内存与 goroutine
go_memory_allocated_bytes_total{job="logstudy/order-api"}
go_goroutine_count{job="logstudy/order-api"}
```

## 7. 按需修改：常见演进方向

| 需求 | 改哪里 | 注意点 |
| --- | --- | --- |
| 换服务名 / 多服务 | `telemetry/{log,trace,metric}.go` 的 resource 属性、`otelgin.Middleware(...)` | 三个 Provider 一致；`job` 自动变成 `"namespace/name"`，看板 PromQL 同步改 |
| 指标更快可见 | `metric.NewPeriodicReader(exporter, metric.WithInterval(15*time.Second))` | 高频推送增加网络与存储，生产一般 30~60s |
| 加业务指标 | 把 `telemetry.Providers`（或其中的 `Meter`）传进业务组件，用 `providers.Meter.Meter("服务名")` 建 `Int64Counter`/`Float64Histogram` | 只在标准 RED 无法表达业务含义时加；标签基数要可控，**绝不要把 user_id / trace_id 当指标标签** |
| 打开 DB 指标 | 去掉 `otelgorm.WithoutMetrics()` | 会产生 DB client duration 等指标，注意基数与敏感 SQL |
| 配告警 | Prometheus `rule_files` + Alertmanager，`alerting.rule_files` / `alertmanagers` | 容器里写服务名（如 `http://alertmanager:9093`），别写 localhost；规则里用 `job` 过滤 |
| 配 SLO / 错误预算 | 基于上面 RED PromQL 写 recording rules | 按 `http_route` 分组时确认路由是模板（`/api/orders/:id`）而非具体 ID，否则基数爆炸 |
| 生产部署 | Alloy 用 `prometheus.scrape` 暴露 `/metrics` 让 Prometheus 拉取，或 Remote Write 到 Mimir/Thanos | 本仓库用 `otelcol.exporter.prometheus` + `prometheus.remote_write` 是推模式，适合学习/单机 |
| 多实例 / 长期存储 | Prometheus 换 Mimir/Cortex/Thanos，或挂外部对象存储 | 注意 Cumulative 时序与实例重启后的 counter reset，PromQL `rate()` 已能处理 |
| 主机指标 | 加 `node_exporter` 并在 `prometheus.yml` 增加 scrape job | runtime 指标只覆盖 Go 进程，不含 CPU/磁盘/网络 |
| 自定义看板 | 改 `grafana-dashboard.json` 或直接在 Grafana UI 编辑后导出 | Provisioning 文件可设 `allowUiUpdates: true`；想持久保留改动要同步回 JSON 文件 |

## 8. 常见坑与排查

| 现象 | 原因 | 解法 |
| --- | --- | --- |
| `go get` 一次装多个包报 `... found, but does not contain package ...` | Go module 解析顺序问题 | 逐条 `go get`，最后 `go mod tidy` |
| Prometheus 里没有任何 `http_server_*` 指标 | 没把 MeterProvider 放进 `telemetry.Providers` 传给 `router.New` / `otelgin.WithMeterProvider`；或 Alloy 没把 metrics 接到 prometheus exporter | 确保 `NewMeterProvider` 已先完成，并把 `providers.Meter` 传入（`telemetry.Providers{Tracer: tracerProvider, Meter: metricProvider}`）；核对 `alloy-config.alloy` 三处 output |
| Alloy 推指标 404 | Prometheus 没开 Remote Write 接收 | 启动参数加 `--web.enable-remote-write-receiver` |
| 用 `{service_name="order-api"}` 查指标为空 | OTLP→Prometheus 把 `service.name`/`namespace` 映射成 `job`，没有 `service_name` 标签 | 改用 `job="logstudy/order-api"`，或查 `target_info` |
| 刚跑完 smoke，`rate(...)` 全是 0 | PeriodicReader 默认 60s 才推一次 | 等 60~90s 再查，或把 `WithInterval` 调小 |
| Grafana 看板没出现 | dashboard provider 路径/挂载不对，或 JSON 格式错误 | 查容器日志 `docker logs metrics-grafana-1`，核对 `grafana-dashboards.yaml` 的 `path` |
| Tempo 面板空白 / 报 `unsupported query type: search` | Grafana 11.5 的 Tempo 后端插件不支持看板里的 `search` / `traceqlSearch` 查询 | 改用 `queryType: "traceId"` + textbox 变量 `${trace_id}`；按条件搜链路去 Explore 的 `Search` |
| `alloy fmt` 后容器找不到配置文件 | 原子写替换 bind mount 的 inode | `docker compose up -d --force-recreate alloy` |
| Python 脚本请求 `localhost:8082` 返回 502 空响应 | macOS 系统代理拦截 localhost | 用 `127.0.0.1:8082`，或把 `localhost` 加入 `NO_PROXY`；`curl` 不受影响 |
| 指标基数暴涨 | 把高基数值（user_id、trace_id、具体 URL）做成标签 | 只用 `http_route` 模板；自定义指标避免高基数标签 |

## 9. 本仓库参考文件

| 文件 | 作用 |
| --- | --- | ---
| [metrics/docker-compose.yml](../metrics/docker-compose.yml) | 六服务编排与端口错开 |
| [metrics/prometheus.yml](../metrics/prometheus.yml) | Prometheus 自采配置 |
| [metrics/alloy-config.alloy](../metrics/alloy-config.alloy) | OTLP 扇出 Loki / Tempo / Prometheus Remote Write |
| [metrics/telemetry/metric.go](../metrics/telemetry/metric.go) | MeterProvider + runtime.Start |
| [metrics/main.go](../metrics/main.go) | 三个 Provider 初始化顺序与退出 Shutdown |
| [metrics/grafana-datasources.yaml](../metrics/grafana-datasources.yaml) | Loki / Tempo / Prometheus 三条数据源 |
| [metrics/grafana-dashboards.yaml](../metrics/grafana-dashboards.yaml) | Dashboard provider |
| [metrics/grafana-dashboard.json](../metrics/grafana-dashboard.json) | 三支柱总览看板（7 面板） |
| [metrics/README.md](../metrics/README.md) | 本阶段仓库说明与实测记录 |

回到总览：[docs/README.md](README.md) · [根 README](../README.md)。
