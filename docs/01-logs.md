# 01 · 日志（L）：从零搭建与按需修改指南

> 目标：以后写任何 Go/Gin 项目，都能照这份文档独立把「应用日志 → OTLP → Alloy → Loki → Grafana」搭起来，并知道每个参数为什么这么写、要改的时候改哪里。
> 本仓库参考实现：[logs/](../logs/README.md)。本文描述的是**可复用的搭建方法**，端口与目录以本仓库为例，移植到新项目时按「[第 7 节改造清单](#7-移植到新项目的改造清单)」替换。

## 目录

1. [什么时候只用 L](#1-什么时候只用-l)
2. [整体链路与职责划分](#2-整体链路与职责划分)
3. [版本与依赖](#3-版本与依赖)
4. [从零搭建：按顺序做 6 步](#4-从零搭建按顺序做-6-步)
5. [配置逐项解释：为什么这么写、改哪里](#5-配置逐项解释为什么这么写改哪里)
6. [验收清单：怎么确认真的通了](#6-验收清单怎么确认真的通了)
7. [移植到新项目的改造清单](#7-移植到新项目的改造清单)
8. [常见坑与排查](#8-常见坑与排查)
9. [本仓库参考文件](#9-本仓库参考文件)

## 1. 什么时候只用 L

只需要「出错时能搜到上下文、能按请求维度过滤」时，L 阶段就够了：单机/小规模服务、内部工具、或可观测性的第一步。
它**不提供**跨服务调用链，也没有指标聚合；需要时按 [02-traces.md](02-traces.md) 和 [03-metrics.md](03-metrics.md) 往上叠加，应用业务代码不用推倒重来。

L 阶段的 `trace_id` 是中间件随机生成的 32 位十六进制数，只用于把同一个 HTTP 请求的几条日志串起来；接入 Traces 后这一段会替换成 OTel 的真实 span context。

## 2. 整体链路与职责划分

```text
Go 应用（slog）
   ├─ slog.NewJSONHandler(os.Stdout) ──→ 本地 docker logs / 终端直接看
   └─ otelslog.NewHandler（OTLP HTTP）──→ Alloy :4318（宿主机 14318）
                                              │ otelcol.receiver.otlp
                                              │ otelcol.processor.batch
                                              └─ otelcol.exporter.otlphttp → Loki :3100/otlp/v1/logs
                                                                                  │
                                                                       Grafana :3000（数据源 Loki）
```

**职责边界（很重要，别让组件干不该干的活）：**

| 组件 | 只负责什么 | 不负责什么 |
| --- | --- | --- |
| 应用 | 用标准库 `log/slog` 打日志；用官方 `otelslog` 桥把 `slog.Record` 转成 OTLP LogRecord；三个 Provider 共用同一组 resource 属性 | 不手写 Loki HTTP 客户端、不拼标签字符串、不自己实现批量重传 |
| Alloy | 统一 OTLP 入口、批处理、转发到后端 | 不做日志解析正则、不做采样决策（L 阶段） |
| Loki | 存储与查询日志；原生 OTLP 入口把 OTel Body 当日志行、属性当 Structured Metadata | 不替代应用做格式化 |
| Grafana | 查询展示、Provisioning 数据源 | 不参与数据写入 |

## 3. 版本与依赖

本仓库验证过的组合（2026-12-24）：

| 组件 | 版本 | 备注 |
| --- | --- | --- |
| MySQL | `mysql:8.4.2` | 示例业务库，和日志链路无关 |
| Loki | `grafana/loki:3.7.9` | 3.0+ 才有原生 OTLP `/otlp/v1/logs` 与 Structured Metadata |
| Alloy | `grafana/alloy:v1.23.0` | 替代已 EOL 的 Promtail |
| Grafana | `grafana/grafana:11.5.1` | 锁定版本避免 provisionings 字段变化 |
| Go | 1.27.0 | `go.mod` 中 `go 1.27.0` |
| Gin | `github.com/gin-gonic/gin v1.12.0` | |
| OTel | `go.opentelemetry.io/otel v1.48.0`、`sdk/log v1.48.0`、`otlploghttp v0.24.0`、`bridges/otelslog v0.21.1` | 注意 exporter 与 bridge 的版本号和 core 不同，按官方兼容矩阵 go get |

安装命令（新项目里逐条执行，避免一次合并 go get 解析失败）：

```bash
go get go.opentelemetry.io/otel@v1.48.0
go get go.opentelemetry.io/otel/sdk@v1.48.0
go get go.opentelemetry.io/otel/sdk/log@v1.48.0
go get go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp@v0.24.0
go get go.opentelemetry.io/contrib/bridges/otelslog@v0.21.1
go mod tidy
```

## 4. 从零搭建：按顺序做 6 步

### 第 1 步：写 `docker-compose.yml`

四个服务：MySQL（可选，为业务示例）、Loki、Alloy、Grafana。关键点：

- Loki 命令 `-config.file=/etc/loki/local-config.yaml`，挂载 `./loki-config.yaml` 与命名卷 `loki-data:/loki`。
- Alloy 命令 `run /etc/alloy/config.alloy`，挂载 `./alloy-config.alloy`；宿主机端口映射到 `14317:4317`、`14318:4318`（容器内永远是 4317/4318，宿主机端口只是为了避开本机其他进程）。
- Grafana 挂载 `./grafana-datasources.yaml:/etc/grafana/provisioning/datasources/datasources.yaml:ro`，`depends_on` 按需列出 Loki。
- 用 `GF_SECURITY_ADMIN_USER/PASSWORD` 设管理员，`GF_USERS_ALLOW_SIGN_UP: "false"`。

### 第 2 步：写 `loki-config.yaml`

最小可用配置（单机、文件系统、7 天保留）：

```yaml
auth_enabled: false
server:
  http_listen_port: 3100
common:
  instance_addr: 127.0.0.1
  path_prefix: /loki
  storage:
    filesystem:
      chunks_directory: /loki/chunks
      rules_directory: /loki/rules
  replication_factor: 1
  ring:
    kvstore:
      store: inmemory
schema_config:
  configs:
    - from: 2024-01-01
      store: tsdb
      object_store: filesystem
      schema: v13
      index:
        prefix: index_
        period: 24h
compactor:
  working_directory: /loki/compactor
  retention_enabled: true
  delete_request_store: filesystem
limits_config:
  allow_structured_metadata: true
  retention_period: 168h
```

**保留期两处必须同时配**：`compactor.retention_enabled: true` 决定是否启用删除任务，`limits_config.retention_period` 决定保留多久，少一个都不会删。默认不配 = 永久保留。

### 第 3 步：写 `alloy-config.alloy`

```hcl
logging { level = "info" }

otelcol.receiver.otlp "default" {
  grpc { endpoint = "0.0.0.0:4317" }
  http { endpoint = "0.0.0.0:4318" }
  output { logs = [otelcol.processor.batch.default.input] }
}

otelcol.processor.batch "default" {
  timeout         = "5s"
  send_batch_size = 100
  output { logs = [otelcol.exporter.otlphttp.default.input] }
}

otelcol.exporter.otlphttp "default" {
  client { endpoint = "http://loki:3100/otlp" }
}
```

`otlphttp` 会自动在 endpoint 后追加 `/v1/logs`，所以这里写 `http://loki:3100/otlp`，**不要**写成 `/otlp/v1/logs`（会变成 `/otlp/v1/logs/v1/logs`）。
用 `docker exec -i <alloy容器> alloy fmt < alloy-config.alloy` 格式化，保证语法与风格正确。

### 第 4 步：写 `grafana-datasources.yaml`

```yaml
apiVersion: 1
datasources:
  - name: Loki
    uid: loki
    type: loki
    access: proxy
    url: http://loki:3100
    isDefault: true
    editable: true
    jsonData:
      maxLines: 1000
```

注意 `url` 写 **compose 服务名** `http://loki:3100`，不是 `localhost`（Grafana 在容器里，`localhost` 是它自己）。

### 第 5 步：应用侧接 slog + OTLP

只需要一个文件 `telemetry/log.go`（见 [logs/telemetry/log.go](../logs/telemetry/log.go)）：

- `otlploghttp.New(ctx, WithEndpoint(endpoint), WithInsecure())`：`endpoint` 写 `host:port`（如 `localhost:14318`），**不含** `http://`；`WithInsecure` 表示明文 HTTP，容器内/本地用。
- `sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter)), sdklog.WithResource(...))`：BatchProcessor 异步批量发送，避免每条日志阻塞请求。
- `teeHandler` 把同一条 `slog.Record` 同时交给 `slog.NewJSONHandler(os.Stdout, ...)` 和 `otelslog.NewHandler(...)`；前者给本地排障，后者给 Loki。
- `resource` 属性：`service.name`、`service.namespace`、`deployment.environment.name`，这三个属性会成为 Loki 的标签，**后面加 Traces/Metrics 时三个 Provider 必须写完全相同的值**。

`main.go` 里初始化、注册为默认 logger、退出时 flush：

这一版特意拆成 `NewLoggerProvider`（建 provider）和 `NewSlogHandler`（建 handler）两个函数：main 先 `otel.SetLoggerProvider(logProvider)` 注册全局默认，`otelslog.NewHandler("logstudy")` **不传** `WithLoggerProvider`，otelslog 内部会调 `otel.GetLoggerProvider()` 取到它。这就是**装配方式 1 / 3：全局注册**；三种方式的对照和取舍见 [04 · Provider 装配的三种方式](04-provider-wiring.md)。

```go
logProvider, err := telemetry.NewLoggerProvider(context.Background(), "localhost:14318")
if err != nil { /* 记错误并退出 */ }
otel.SetLoggerProvider(logProvider) // 装配方式 1 / 3：全局注册
slog.SetDefault(slog.New(telemetry.NewSlogHandler()))
defer func() {
    ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()
    _ = logProvider.Shutdown(ctx)
}()

**不能漏 `Shutdown`**：BatchProcessor 队列里没发出去的日志会在进程退出时丢掉。

### 第 6 步：请求级日志中间件

见 [logs/middleware/accesslog.go](../logs/middleware/accesslog.go)：每个请求生成 `trace_id`（16 字节随机 → 32 hex）和 `request_id`（6 字节 → 12 hex），用 `slog.Default().With(...)` 建请求级 logger 放进 `context`，同时写响应头 `X-Trace-ID` / `X-Request-ID`；`c.Next()` 之后打一条 `http.access`（method、path、status、body_size、latency_ms、client_ip）。

handler 里用 `middleware.LoggerFrom(c.Request.Context())` 拿同一个 logger 打业务事件（如 `customer.created`），这样一条请求的所有日志都有相同 `trace_id`。
注册顺序：`gin.New()` → `r.Use(gin.Recovery(), middleware.AccessLog())`。

## 5. 配置逐项解释：为什么这么写、改哪里

### `loki-config.yaml`

| 参数 | 含义 | 为什么这么写 / 怎么改 |
| --- | --- | --- |
| `auth_enabled` | 多租户鉴权开关 | 单机学习设 `false`；生产多租户要设 `true` 并在 OTLP 请求里带 `X-Scope-OrgID` |
| `server.http_listen_port` | Loki HTTP 端口 | 容器内 3100；宿主机端口在 compose 里映射，改宿主机端口不用改这里 |
| `common.path_prefix` | 本地元数据/boltdb 根目录 | 必须挂在持久化卷 `/loki` 下，容器重建不丢索引 |
| `common.storage.filesystem.chunks_directory` | 日志块目录 | 单机文件存储；生产改 `s3` 等对象存储并配 `object_store` |
| `common.replication_factor` | 副本数 | 单体必须 1；多副本部署要同步改 ring 与成员发现 |
| `common.ring.kvstore.store` | 环状态存储 | 单体 `inmemory`；多副本用 `memberlist` 或 Consul 等 |
| `schema_config.configs[].from` | 该 schema 生效起始日期 | **一旦有数据就不能原地改**，要改就新增一条 `from` 为未来日期的配置做迁移 |
| `schema_config.configs[].store` / `object_store` / `schema` | 索引与存储格式 | 新版本用 `tsdb` + `v13`；老教程里的 `boltdb-shipper` / `v11` 已过时 |
| `schema_config.configs[].index.period` | 索引周期 | 保留期必须是它的整数倍，用 `24h` 最灵活 |
| `query_range.results_cache...embedded_cache` | 查询结果缓存 | 单机内存缓存 100MB，可按需调大或删掉 |
| `compactor.retention_enabled` | 启用保留清理 | 删日志的总开关；不设默认 `false`（永久保留） |
| `compactor.working_directory` / `delete_request_store` | 清理任务工作目录 / 删除请求存储 | 文件系统单机都填 `filesystem`；用对象存储时 `delete_request_store` 也要对应 |
| `limits_config.retention_period` | 保留时长 | `168h` = 7 天；必须是 `index.period` 的整数倍；改完只影响新日志，不追溯历史 |
| `limits_config.allow_structured_metadata` | 允许结构化元数据 | Loki 3.0+ 默认开；原生 OTLP 入口依赖它存非索引属性，建议显式写 true |
| `limits_config.ingestion_rate_mb` / `ingestion_burst_size_mb` | 单租户摄入速率/突发 | 默认 4 MB/s、6 MB；日志量大时调高，避免 429 |
| `limits_config.max_line_size` | 单行最大长度 | 默认 256KB；超长堆栈被截断时调大 |
| `limits_config.reject_old_samples_max_age` | 拒绝过旧日志 | 默认 1 周；导入历史日志时要放宽 |

### `alloy-config.alloy`

| 块 / 参数 | 含义 | 怎么改 |
| --- | --- | --- |
| `otelcol.receiver.otlp` 的 `grpc` / `http` | 接收 OTel gRPC(4317) / HTTP(4318) | 容器内端口一般不动，改 compose 的宿主机映射即可 |
| `output.logs` | 把收到的 logs 送往下一组件 | 加 Traces/Metrics 时在这里增加 `traces`/`metrics` 输出 |
| `otelcol.processor.batch` 的 `timeout` / `send_batch_size` | 攒批时间 / 条数 | 流量小可把 `timeout` 降到 `1s` 让日志更快可见；吞吐大调大 `send_batch_size` |
| `otelcol.exporter.otlphttp.client.endpoint` | Loki 原生 OTLP 地址 | 写 `http://loki:3100/otlp`；跨命名空间写完整服务 FQDN |

### `grafana-datasources.yaml`

| 参数 | 含义 | 怎么改 |
| --- | --- | --- |
| `uid` | 数据源稳定 ID，其他面板/跳转引用它 | 一旦定了别随便改，否则看板引用会断 |
| `url` | Grafana 容器内访问 Loki 的地址 | 用 compose 服务名；Grafana 在宿主机跑时才写 `http://localhost:3100` |
| `isDefault` | 默认数据源 | Explore 默认选中 |
| `jsonData.maxLines` | 单次查询最大返回行 | 日志太多被截断时调大 |

### 应用侧参数

| 参数 | 含义 | 怎么改 |
| --- | --- | --- |
| `OTEL_LOG_ENDPOINT` | OTLP HTTP 目标 `host:port` | 宿主机跑应用写 `localhost:14318`；应用也放进 compose 时写 `alloy:4318` |
| `WithInsecure()` | 明文 HTTP（非 TLS） | 接公网/带 TLS 的 Collector 时去掉并配置 TLS |
| `resource` 的 `service.name` | 服务名 = Loki 的 `service_name` 标签 | 改成自己的服务名；**三个 Provider 必须一致** |
| `slog.HandlerOptions.Level` | stdout 最低级别 | 想让 OTLP 也只收 Info 以上，在 `teeHandler.Enabled` 统一判断 |
| `Shutdown(ctx)` | 退出前 flush 批量队列 | 必须保留，超时 5s 足够 |

## 6. 验收清单：怎么确认真的通了

按顺序执行，每步都有明确预期：

```bash
# 1) 容器与后端就绪
(cd logs && docker compose up -d)           # 在仓库根执行，保持当前目录不变
curl -s http://localhost:3100/ready          # 期望 ready
curl -s http://localhost:3000/api/health     # 期望 database: ok

# 2) 启动应用（宿主机运行，另一个终端 cd logs 后执行）
(cd logs && go run .)                        # 监听 :8080
curl -s http://localhost:8080/api/health

# 3) 造一条请求，拿响应头里的 trace_id
curl -i http://localhost:8080/api/customers | head -20

# 4) 在 Loki 按 service_name 查最近 15 分钟日志
curl -s -G "http://localhost:3100/loki/api/v1/query_range" \
  --data-urlencode 'query={service_name="order-api"}' \
  --data-urlencode 'start='$(date -u -d '15 minutes ago' +%s) \
  --data-urlencode 'end='$(date -u +%s) | python3 -m json.tool

# 5) 按 trace_id 过滤同一条请求的所有日志
curl -s -G "http://localhost:3100/loki/api/v1/query_range" \
  --data-urlencode 'query={service_name="order-api"} | trace_id="<上一步的 X-Trace-ID>"' \
  --data-urlencode 'start='$(date -u -d '15 minutes ago' +%s) \
  --data-urlencode 'end='$(date -u +%s) | python3 -m json.tool
```

**Loki 返回结构注意**：`data.result[i]` 每项形如 `{stream: {...}, values: [[ns, "日志行"], ...]}`。`trace_id`、`span_id`、`method`、`status`、`latency_ms` 等都在 `stream` 字段，日志行本体只是 `http.access` 这类纯消息文本；不要去 `data.result[i].trace_id` 找。

再加一条自动化冒烟（本项目已有）：

```bash
python3 scripts/smoke_crud.py http://127.0.0.1:8080   # 407 checks passed
```

## 7. 移植到新项目的改造清单

把 [logs/](../logs/) 作为模板复制到新项目后，按这张表逐项改，不要漏：

| 序号 | 改什么 | 在哪里改 | 说明 |
| --- | --- | --- | --- |
| 1 | Go module 路径 | `go.mod` 及所有 `import "observability/logs/..."` | `go mod edit -module=你的模块名` 后全局替换 import |
| 2 | 宿主机端口 | `docker-compose.yml` | 3308/3100/14317/14318/3000 全部避开本机已占用端口；容器内端口不动 |
| 3 | 数据库名与 DSN | `compose` 的 `MYSQL_DATABASE`、`main.go` 的 DSN、`cmd/gen/main.go` | 业务库名和 Loki 无关，但三处要一致 |
| 4 | 服务名与资源属性 | `telemetry/log.go` 的 `service.name` / `service.namespace` / `deployment.environment.name` | 改成你的服务；以后加 Traces/Metrics 时复制同一组值 |
| 5 | OTLP 地址 | `main.go` 的 `OTEL_LOG_ENDPOINT` 默认值 | 与 compose 里 Alloy 的宿主机端口对应；应用进容器后改成 `alloy:4318` |
| 6 | 保留期 | `loki-config.yaml` 的 `retention_period` | 两处（compactor + limits）一起改，且为 24h 整数倍 |
| 7 | 容器名 | `docker-compose.yml` 的 `container_name` | 多项目同机运行会冲突，删掉或加项目前缀 |
| 8 | 业务代码 | `handler/`、`router/`、`initdb/`、`model/`、`query/` | 用你自己的业务；日志接入部分（telemetry + middleware + main）不动 |
| 9 | 凭据 | `.env` 的 `MYSQL_ROOT_PASSWORD` | `.env` 已在 `.gitignore`，不要提交真实密码 |

**Application 进容器时唯一需要改动的地方**：`OTEL_LOG_ENDPOINT` 从 `localhost:14318` 改成 `alloy:4318`，并把应用服务加入同一个 Docker 网络（compose 默认同网络）。

## 8. 常见坑与排查

| 现象 | 原因 | 解法 |
| --- | --- | --- |
| Loki `/ready` 一直报 `Ingester not ready: waiting for 15s after being ready` | 刚启动时的正常等待期 | 等 15~30 秒再查 |
| 应用日志在 stdout 有、Loki 里没有 | OTLP 端口不通、`WithEndpoint` 带了 `http://`、或 Alloy output 未连到 exporter | 检查 `curl -i http://localhost:14318` 是否返回 404（通）；核对 endpoint 格式与 Alloy 组件连线 |
| 报 `404` / `no such endpoint` 从 Loki 返回 | `otlphttp.client.endpoint` 多写了 `/v1/logs` | 只写 `http://loki:3100/otlp` |
| 日志超过 7 天不删 | 只配了 `limits_config.retention_period`，没开 `compactor.retention_enabled` | 两处同时配，且 `period` 为 24h 整数倍 |
| 改了 schema 后 Loki 起不来 | 原地改了 `schema_config.configs[].from`/`store`/`schema` | 恢复原条目，新增一条 `from` 为未来日期的新配置 |
| 容器重建后 Alloy 找不到配置文件 | `alloy fmt` 原子写替换了 bind mount 的 inode | `docker compose up -d --force-recreate alloy` |
| Grafana 里选 Loki 查不到数据 | 数据源 `url` 写了 `localhost` | 写 compose 服务名 `http://loki:3100` |
| Python 脚本请求 `localhost` 返回 502 空响应 | macOS 系统代理（如 127.0.0.1:7890）拦截 | 用 `127.0.0.1`，或给 `NO_PROXY` 加 `localhost`；`curl` 不受影响 |
| 进程退出时最后几条日志丢失 | 没调 `logProvider.Shutdown(ctx)` | defer 中调用并留 5s 超时 |

## 9. 本仓库参考文件

| 文件 | 作用 |
| --- | --- |
| [logs/docker-compose.yml](../logs/docker-compose.yml) | 四服务编排与端口映射 |
| [logs/loki-config.yaml](../logs/loki-config.yaml) | Loki 3.7.9 单机配置 + 7 天保留 |
| [logs/alloy-config.alloy](../logs/alloy-config.alloy) | OTLP receiver → batch → Loki 原生 OTLP |
| [logs/grafana-datasources.yaml](../logs/grafana-datasources.yaml) | Loki 数据源 Provisioning |
| [logs/telemetry/log.go](../logs/telemetry/log.go) | slog teeHandler + otelslog 桥 |
| [logs/middleware/accesslog.go](../logs/middleware/accesslog.go) | 请求级 logger、随机 trace_id、http.access |
| [logs/main.go](../logs/main.go) | Provider 初始化与优雅退出 |
| [logs/README.md](../logs/README.md) | 本阶段仓库说明与实测记录 |

下一步：要跨请求串调用链，继续看 [02 · 链路（L+T）](02-traces.md)。
