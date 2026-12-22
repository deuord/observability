# observability

可观测性三支柱（Logs / Traces / Metrics）学习仓库。

## 为什么放一个仓库

- 三个支柱共享同一套基础组件：Grafana、Alloy / OTel Collector、OTLP 接入、Docker 网络和端口规划；一个仓库能统一版本和文档，不用三份重复配置。
- 真正的价值在**跨支柱关联**：同一个请求的 `trace_id` 从日志跳到链路，再和 RED 指标对齐，放一起才好做端到端练习。
- 三个子项目各自独立运行、各自一份 `go.mod` 和 `docker-compose.yml`，不互相 import，避免耦合。

## 目录与进度

| 目录 | 内容 | 状态 |
| --- | --- | --- |
| [logs/](logs/README.md) | Go slog → stdout + OTLP → Alloy → Loki 原生 OTLP → Grafana | ✅ 已跑通 |
| [traces/](traces/README.md) | OTel Traces SDK → Alloy → Tempo → Grafana | ⏳ 尚未开始 |
| [metrics/](metrics/README.md) | OTel Metrics SDK → Alloy → Prometheus / Mimir → Grafana | ⏳ 尚未开始 |

## 端口规划（子项目按需单独启动，避免冲突）

| 组件 | 端口 | 说明 |
| --- | --- | --- |
| Go 应用 | 8080 | HTTP API |
| Loki | 3100 | 日志查询与原生 OTLP `/otlp/v1/logs` |
| Alloy（OTLP） | 14317 (gRPC) / 14318 (HTTP) | 宿主机端口，避开本机其他项目占用的 4317/4318 |
| Grafana | 3000 | 统一看板（admin / admin） |
| MySQL | 3308 | 示例订单库 |

> 注意：Grafana 和 Alloy 端口是全局唯一的，三个子项目同时启动时需各自改端口或只启一个。
