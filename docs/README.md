# 可观测性搭建指南（可复用）

这三份文档按**累积演进**写成，目标不是只解释本仓库，而是让你以后写任何 Go/Gin 项目时，能照着从零把可观测性部分独立搭好，并清楚每个参数该怎么按自己需求改。

| 文档 | 阶段 | 对应本仓库快照 | 核心内容 |
| --- | --- | --- | --- |
| [01 · 日志（L）](01-logs.md) | L | [logs/](../logs/README.md) | slog → OTLP → Alloy → Loki → Grafana；保留期、Structured Metadata、请求级日志 |
| [02 · 链路（L+T）](02-traces.md) | L + T | [traces/](../traces/README.md) | OTel Traces + otelgin + GORM OTel + Tempo；日志⇄链路双向跳转与四个一致性等式 |
| [03 · 指标（L+T+M）](03-metrics.md) | L + T + M | [metrics/](../metrics/README.md) | OTel Metrics + runtime + Prometheus Remote Write；RED 查询与三支柱看板 |
| [04 · Provider 装配的三种方式](04-provider-wiring.md) | 跨阶段 | 三个模块 | TracerProvider / MeterProvider / LoggerProvider 的装配：全局注册、构造器逐参、Providers 聚合结构；澄清「按信号分工」的误传 |

## 三份阶段文档统一的阅读结构（04 是跨阶段专题）

每份文档都按同一套骨架组织，方便按需查：

1. **解决什么问题 / 链路与职责划分**：先弄清每个组件只干什么，避免把逻辑塞错地方。
2. **版本与依赖**：验证过的镜像与 Go 依赖版本，以及逐条 `go get` 命令。
3. **从零搭建：按顺序做 6 步**：可直接照抄的命令与最小配置。
4. **配置逐项解释**：每个参数「含义 / 为什么这么写 / 改哪里」的对照表。
5. **验收清单**：curl / PromQL 命令 + 明确预期，能自证真的通了。
6. **按需修改与常见坑**：移植改造清单、演进方向（采样、存储、告警、多服务…）与排错表。

## 怎么用（推荐流程）

1. **选阶段**：只要日志看 [01](01-logs.md)；要跨调用排障看 [02](02-traces.md)；要 RED 与告警看 [03](03-metrics.md)。也可以直接按 L → L+T → L+T+M 顺序演进。
2. **复制快照**：把对应的 `logs/`、`traces/` 或 `metrics/` 目录复制到新项目，按文档里的「移植到新项目的改造清单」逐项替换 module、端口、服务名、数据库与保留期。
3. **先跑通验收清单再改业务**：确认 curl / Grafana 有数据后再动业务代码，避免排查时分不清是业务问题还是链路问题。
4. **想弄清 Provider 怎么传**：看 [04 · Provider 装配的三种方式](04-provider-wiring.md)。
5. **扩展时守住边界**：HTTP/DB 埋点、RED、runtime 都用官方自动埋点；只在标准埋点确实表达不了业务需求时才加少量自定义指标或 span，不要另造封装层。

## 贯穿三个阶段的不变量

- **单一 OTLP 入口**：应用只认 Alloy 的 `host:4318`（HTTP），由 Alloy 扇出到 Loki / Tempo / Prometheus；应用不直接对接任何后端。
- **一组 resource 属性**：`service.name`、`service.namespace`、`deployment.environment.name` 在 LoggerProvider / TracerProvider / MeterProvider 中完全一致。
- **容器内外端口分离**：容器内固定 4317/4318、Loki 3100、Tempo 3200、Grafana 3000；宿主机端口在 compose 中错开，应用侧只跟宿主机映射（或同网络服务名）对齐。
- **唯一标识贯穿三支柱**：响应头 `X-Trace-ID` == Loki 日志 `trace_id` == Tempo traceId；指标用 `job="<namespace>/<name>"` 与服务名对齐，再用 `http.route` 和 `service_name` 在 Grafana 里互相跳转。
- **退出必须 Shutdown Provider**：否则批量队列里最后一批日志 / span / 指标会丢。
