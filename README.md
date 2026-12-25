# observability

可观测性三支柱（Logs / Traces / Metrics）学习仓库，按**累积演进**的方式组织：

- `logs/`：只有日志（L）——同一个 Gin + GORM Gen + MySQL 四表 CRUD 服务，slog → stdout JSON + OTLP → Alloy → Loki → Grafana
- `traces/`：日志 + 链路（L + T）——在 `logs/` 的业务应用和日志栈上叠加 OTel Traces SDK、otelgin、GORM OTel 插件和 Tempo；HTTP/DB span 自动产生，日志的 `trace_id` 换成真实 span context，Grafana 里日志 ⇄ 链路双向跳转
- `metrics/`：日志 + 链路 + 指标（L + T + M）——在 `traces/` 上继续叠加 OTel Metrics SDK（otelgin RED + Go runtime 自动指标）、Alloy → Prometheus Remote Write，Grafana 预置三支柱总览看板

每个阶段都是一份可独立运行的完整快照，后一阶段以它为基线往上加，这样能直观看到每加一个支柱到底多了什么、解决了什么问题。

> **以后自己写项目怎么搭？** 看 [docs/README.md](docs/README.md)：按 L → L+T → L+T+M 各有一份「从零搭建 + 配置逐项解释 + 验收清单 + 按需修改」的可复用指南。

> **Provider 到底该显式传还是设全局？** 看 [docs/04-provider-wiring.md](docs/04-provider-wiring.md)：OTel 规范对三个信号一视同仁，本仓库用 logs / traces / metrics 三个模块并排演示三种装配方式。

## 为什么放一个仓库

- 三个阶段共享同一套基础组件：Grafana、Alloy / OTel Collector、OTLP 接入、Docker 网络和端口规划；一个仓库能统一版本和文档。
- 真正的价值在**跨支柱关联**：同一个请求的 `trace_id` 从日志跳到链路，再和 RED 指标对齐。
- 各子项目之间不互相 import：`traces/` 是把 `logs/` 的应用复制过来再演进，`metrics/` 再复制 `traces/` 演进，保持三份快照各自可运行。

## 目录与进度

| 目录 | 演进阶段 | 内容 | 状态 |
| --- | --- | --- | --- |
| [logs/](logs/README.md) | L | Gin + GORM Gen 四表 CRUD → slog → Alloy → Loki 原生 OTLP → Grafana | ✅ 已跑通 |
| [traces/](traces/README.md) | L + T | 同一份 CRUD 应用 + otelgin / GORM OTel 自动埋点 → Alloy 扇出 → Loki + Tempo → Grafana 日志⇄链路跳转 | ✅ 已跑通 |
| [metrics/](metrics/README.md) | L + T + M | 在 traces 之上加 OTel Metrics SDK → Alloy → Prometheus + Grafana 三支柱看板 | ✅ 已跑通 |

## 端口规划（三个阶段端口全部错开，可同时启动对照）

| 组件 | logs 阶段 | traces 阶段 | metrics 阶段 | 说明 |
| --- | --- | --- | --- | --- |
| Go 应用 | 8080 | 8081 | 8082 | Gin HTTP CRUD API |
| Loki | 3100 | 3101 | 3102 | 日志查询与原生 OTLP `/otlp/v1/logs`（容器内都是 3100） |
| Tempo | — | 3201 | 3202 | 链路查询（容器内 3200；宿主机 3200 被本机 env-tempo-1 占用） |
| Prometheus | — | — | 9090 | 指标查询与 Remote Write 接收（`--web.enable-remote-write-receiver`） |
| Alloy（OTLP） | 14317 / 14318 | 24317 / 24318 | 34317 / 34318 | 宿主机端口，避开本机其他项目占用的 4317/4318 |
| Grafana | 3000 | 3001 | 3002 | 看板（admin / admin） |
| MySQL | 3308 | 3309 | 3310 | 示例业务库 `logstudy`（4 张表，initdb 建表并写入种子数据） |

## 快速验证

三套 compose 栈启动后，分别运行 Go 应用（见各目录 README），再用仓库根的冒烟脚本检查真实 HTTP CRUD：

```bash
python3 scripts/smoke_crud.py http://127.0.0.1:8080   # logs，407 项断言
python3 scripts/smoke_crud.py http://127.0.0.1:8081   # traces，407 项断言
python3 scripts/smoke_crud.py http://127.0.0.1:8082   # metrics，407 项断言
```

脚本覆盖客户/商品/订单/订单明细的增删改查、统一响应与分页、唯一邮箱、引用删除冲突、金额快照、明细加改删后重算、订单状态机和非法迁移等；每次使用带时间戳的测试数据，可重复运行但会留下少量测试记录。

注：本机 macOS 系统代理对 Python urllib 请求 `localhost` 可能返回 502，用 `127.0.0.1` 可绕过；`curl` 不受影响。

三支柱指标验证见 [metrics/README.md 的验证章节](metrics/README.md#验证)。
