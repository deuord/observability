# observability

可观测性三支柱（Logs / Traces / Metrics）学习仓库，按**累积演进**的方式组织：

- `logs/`：只有日志（L）——Go slog → stdout + OTLP → Alloy → Loki → Grafana
- `traces/`：日志 + 链路（L + T）——在 `logs/` 的整套应用和日志栈上叠加 OTel Traces SDK、Tempo，日志的 `trace_id` 换成真实 span context，Grafana 里日志 ⇄ 链路双向跳转
- `metrics/`：日志 + 链路 + 指标（L + T + M）——在 `traces/` 上继续叠加 OTel Metrics SDK 和 Prometheus / Mimir，尚未开始

每个阶段都是一份可独立运行的完整快照，后一阶段以它为基线往上加，这样能直观看到每加一个支柱到底多了什么、解决了什么问题。

## 为什么放一个仓库

- 三个阶段共享同一套基础组件：Grafana、Alloy / OTel Collector、OTLP 接入、Docker 网络和端口规划；一个仓库能统一版本和文档。
- 真正的价值在**跨支柱关联**：同一个请求的 `trace_id` 从日志跳到链路，再和 RED 指标对齐。
- 各子项目之间不互相 import：`traces/` 是把 `logs/` 的应用复制过来再演进，保持两份快照各自可运行。

## 目录与进度

| 目录 | 演进阶段 | 内容 | 状态 |
| --- | --- | --- | --- |
| [logs/](logs/README.md) | L | Go slog → stdout + OTLP → Alloy → Loki 原生 OTLP → Grafana | ✅ 已跑通 |
| [traces/](traces/README.md) | L + T | 同一应用加 OTel Traces SDK → Alloy 扇出 → Loki + Tempo → Grafana 日志⇄链路跳转 | ✅ 已跑通 |
| [metrics/](metrics/README.md) | L + T + M | 在 traces 之上加 OTel Metrics SDK → Alloy → Prometheus / Mimir | ⏳ 尚未开始 |

## 端口规划（两个阶段端口全部错开，可同时启动对照）

| 组件 | logs 阶段 | traces 阶段 | 说明 |
| --- | --- | --- | --- |
| Go 应用 | 8080 | 8081 | HTTP API |
| Loki | 3100 | 3101 | 日志查询与原生 OTLP `/otlp/v1/logs`（容器内都是 3100） |
| Tempo | — | 3201 | 链路查询（容器内 3200；宿主机 3200 被本机 env-tempo-1 占用） |
| Alloy（OTLP） | 14317 / 14318 | 24317 / 24318 | 宿主机端口，避开本机其他项目占用的 4317/4318 |
| Grafana | 3000 | 3001 | 看板（admin / admin） |
| MySQL | 3308 | 3309 | 示例订单库 `logstudy` |
