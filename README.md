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
| [traces/](traces/README.md) | OTel Traces SDK → Alloy → Tempo → Grafana | ✅ 已跑通 |
| [metrics/](metrics/README.md) | OTel Metrics SDK → Alloy → Prometheus / Mimir → Grafana | ⏳ 尚未开始 |

## 端口规划（子项目按需单独启动，避免冲突）

| 组件 | 端口 | 说明 |
| --- | --- | --- |
| Go 应用 | 8080（logs）/ 8081（traces） | HTTP API |
| Loki | 3100 | 日志查询与原生 OTLP `/otlp/v1/logs` |
| Tempo | 3200 | 链路查询 |
| Alloy（OTLP） | 14317/14318（logs）/ 24317/24318（traces） | 宿主机端口，避开本机其他项目占用的 4317/4318 |
| Grafana | 3000（logs）/ 3001（traces） | 统一看板（admin / admin） |
| MySQL | 3308 | 示例订单库 |

> 端口已按子项目错开，logs 与 traces 可以同时启动；本机 4317/4318 被其他项目容器占用，故两个子项目的 Alloy 都映射到 14xxx / 24xxx。
