# logs（L：日志）

`logs/` 是可观测性学习仓库的第一阶段——**只有日志**。业务应用是一个 Gin + GORM Gen + MySQL 的四表 CRUD 服务，日志通过 OTel Go Logs SDK 发到 Alloy，再进 Loki 原生 OTLP 端点，Grafana 查询展示；同一条日志同时以 JSON 行打到 stdout。

链路：`Gin → GORM Gen / MySQL`；日志：`slog → teeHandler（stdout JSON + 官方 otelslog 桥）→ OTLP localhost:14318 → Alloy → Loki /otlp/v1/logs → Grafana`

**Provider 装配方式：全局注册（1 / 3）**——`main.go` 里 `otel.SetLoggerProvider(provider)`，`otelslog.NewHandler("logstudy")` 不传 `WithLoggerProvider`，走 `otel.GetLoggerProvider()`。三种方式对照见 [docs/04-provider-wiring.md](../docs/04-provider-wiring.md)。

## 目录结构

```text
main.go                   # 读环境变量、初始化 slog/OTLP/GORM、启动 Gin、优雅退出（先停 HTTP 再 flush OTel）
common/response.go        # 统一响应 {code,message,data}、分页结构与 HTTP 错误映射；handler 直接调用 Gin 的 c.ShouldBindJSON，路径/查询参数用 c.Param/c.Query 与 strconv
handler/
  handler.go              # Handler 持有 *query.Query；Health；统一错误日志 + 错误响应
  customer.go             # 客户接口（含邮箱唯一校验、被订单引用时禁止删除）
  product.go              # 商品接口（含被订单明细引用时禁止删除）
  order.go                # 订单 + 订单明细接口（事务、金额快照与重算、状态机）
router/router.go          # gin.New + Recovery + AccessLog；注册全部 REST 路由
middleware/accesslog.go   # 请求级 logger（随机 trace_id + request_id）、响应头与 http.access 日志
model/*.gen.go            # GORM Gen 根据真实表生成的四个实体（不要手改）
query/*.gen.go            # GORM Gen 生成的类型安全查询层（不要手改）
cmd/gen/main.go           # 运行 go run ./cmd/gen 重新生成 model/ 与 query/
telemetry/log.go          # NewLoggerProvider（exporter + BatchProcessor + resource）与 NewSlogHandler（teeHandler：stdout JSON + otelslog 桥，不传 WithLoggerProvider，走全局）
initdb/01_schema.sql      # 建 customers/products/orders/order_items 四张表（utf8mb4）
initdb/02_seed.sql        # 3 个客户、5 个商品、2 个订单、3 条订单明细
loki-config.yaml          # tsdb/v13、filesystem、7 天保留期、allow_structured_metadata
alloy-config.alloy        # otelcol.receiver.otlp → batch → otlphttp → Loki /otlp
grafana-datasources.yaml  # 仅 Loki 数据源
docker-compose.yml        # MySQL + Loki + Alloy + Grafana
```

module 路径为 `observability/logs`。请求调用链：`router → handler（参数绑定/校验）→ query（GORM Gen）→ model/MySQL`，handler 不写 SQL，也不再维护手写 dao/service 层。

## 启动与重建数据库

```bash
cd logs
docker compose up -d      # MySQL 3308 + Loki 3100 + Alloy 14317/14318(+12345) + Grafana 3000
go run .                  # 应用监听 :8080
```

`docker-compose.yml` 把 `./initdb` 挂到 MySQL 的 `/docker-entrypoint-initdb.d`：**只在本地 `mysql_data/` 为空、MySQL 首次初始化时执行**。所以要重建四表与种子数据（本地学习数据，会清空已有数据）：

```bash
cd logs
docker compose down
rm -rf mysql_data         # 确认当前目录是 logs/ 再删；仅本地示例数据
docker compose up -d      # 重新执行 initdb/01_schema.sql 和 02_seed.sql
```

如果只需要重置命名卷里的 Loki/Grafana 数据，可另行 `docker compose down -v`（注意它同时会删 Loki、Grafana 的命名卷，但不会删 bind mount 的 `mysql_data/`）。

### GORM Gen 生成查询层

表由 SQL 建好、库可连接后，在模块目录运行：

```bash
cd logs
go run ./cmd/gen          # 默认连 127.0.0.1:3308 的 logstudy，刷新 model/*.gen.go 与 query/*.gen.go
GEN_DSN='root:rootpass@tcp(127.0.0.1:3308)/logstudy?parseTime=true&charset=utf8mb4&loc=Local' go run ./cmd/gen
```

生成配置为 `WithDefaultQuery | WithQueryInterface`、`FieldWithIndexTag`、`FieldWithTypeTag`；生成文件随仓库提交，改了表结构才需要重新生成。

环境变量（均在 `main.go` 直接读）：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `ADDR` | `:8080` | HTTP 监听地址 |
| `OTEL_LOG_ENDPOINT` | `localhost:14318` | 宿主机 Alloy OTLP HTTP 端口（`host:port`，不带 http://） |
| `DB_ADDR` | `127.0.0.1:3308` | 宿主机 MySQL 地址 |
| `DB_PASSWORD` | `rootpass` | MySQL root 密码；库名固定 `logstudy`，用户固定 `root` |

Ctrl+C 会先 `srv.Shutdown` 再 `provider.Shutdown`，把 BatchProcessor 里未发的日志 flush 出去。

## 接口

统一响应 `{code,message,data}`：成功 HTTP 200/201 时 `code=0`，`message` 为 `ok`/`created`；失败时 `code` 等于 HTTP 状态码（400 参数/校验错误、404 不存在、409 业务冲突、500 内部错误），`message` 为错误说明，失败响应不带 `data`。创建资源返回 201，其余成功（包括删除、加明细等子操作）返回 200；删除成功返回 `{"id": <id>}`。响应头带 `X-Request-ID` 和 `X-Trace-ID`。

| 方法 | 路径 | 请求 / 查询参数 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/health` | — | 健康检查，不查库 |
| POST | `/api/customers` | JSON：`name` 必填≤64，`email` 必填/邮箱格式/≤128，`phone` 可选≤32 | 创建客户；邮箱唯一，重复 409 |
| GET | `/api/customers` | `page`(默认1)、`page_size`(默认20，最大100)、`keyword` 可选（模糊匹配 name 或 email） | 客户分页列表，按 id 倒序 |
| GET | `/api/customers/:id` | — | 客户详情 |
| PUT | `/api/customers/:id` | JSON：同创建（全量更新 name/email/phone） | 更新客户；邮箱重复 409 |
| DELETE | `/api/customers/:id` | — | 删除客户；存在订单时 409 |
| POST | `/api/products` | JSON：`name` 必填≤128，`price_cents` 必填>0，`stock` 可选≥0（缺省 0） | 创建商品 |
| GET | `/api/products` | `page`、`page_size`、`keyword` 可选（模糊匹配 name） | 商品分页列表，按 id 倒序 |
| GET | `/api/products/:id` | — | 商品详情 |
| PUT | `/api/products/:id` | JSON：同创建（全量更新 name/price_cents/stock） | 更新商品 |
| DELETE | `/api/products/:id` | — | 删除商品；被任何订单明细引用时 409 |
| POST | `/api/orders` | JSON：`customer_id` 必填>0，`remark` 可选≤255，`items` 必填非空数组，每项 `{product_id>0, quantity>0}` | 事务创建订单，返回订单详情（含 `items`）；客户/商品不存在 404 |
| GET | `/api/orders` | `page`、`page_size`、`status` 可选、`customer_id` 可选>0 | 订单分页列表（不含明细），按 id 倒序 |
| GET | `/api/orders/:id` | — | 订单详情（含 `items`） |
| PUT | `/api/orders/:id` | JSON：`status` 必填（CREATED/PAID/SHIPPED/CANCELLED），`remark` 可选≤255 | 更新状态和备注，返回订单详情；非法迁移 409 |
| DELETE | `/api/orders/:id` | — | 仅 CREATED 或 CANCELLED 可删，事务内先删明细再删订单，否则 409 |
| POST | `/api/orders/:id/items` | JSON：`product_id >0`、`quantity >0` | 仅 CREATED 可加明细；同一订单同一商品不可重复（409）；单价取当前商品价，返回订单详情 |
| PUT | `/api/orders/:id/items/:item_id` | JSON：`quantity >0` | 仅 CREATED 可改数量，保留原单价快照，重算订单总价，返回订单详情 |
| DELETE | `/api/orders/:id/items/:item_id` | — | 仅 CREATED 可删明细，重算订单总价，返回订单详情 |

分页响应 `data` 为 `{items,total,page,page_size}`，`items` 始终是数组（空为 `[]`）。字段采用 `snake_case`；金额和单价均以**分**为单位的整数存储（`*_cents`），避免浮点误差。时间字段为 `created_at` / `updated_at`，由 MySQL 生成，`DATETIME(3)` 毫秒精度，驱动 `loc=Local`，JSON 带 `+08:00` 时区偏移。

### 数据模型与业务规则

- `customers(id, name, email, phone, created_at, updated_at)`：`email` 唯一索引。
- `products(id, name, price_cents, stock, created_at, updated_at)`：`price_cents` 必须为正。
- `orders(id, customer_id, status, total_cents, remark, created_at, updated_at)`：`status` 默认 `CREATED`，`customer_id`、`status` 有普通索引。
- `order_items(id, order_id, product_id, quantity, unit_price_cents, created_at, updated_at)`：`(order_id, product_id)` 唯一，`product_id` 有索引；明细通过 `order_id` 关联订单，应用层先校验引用，不建数据库外键。
- 建单：校验客户存在；请求里的 `items` 不允许重复 `product_id`，逐个查商品并把当前 `price_cents` 快照到 `unit_price_cents`；`total_cents = Σ unit_price_cents × quantity`；建单、建明细、更新总价在同一事务，任一步失败回滚。
- 明细变更：仅订单状态为 `CREATED` 时可加、改、删明细；新增明细按当前商品价格快照，之后改数量不会刷新单价；每次变更在同一事务内重算 `total_cents`。
- 订单状态机：`CREATED → PAID → SHIPPED`，`CREATED → CANCELLED`；`PAID` 只能去 `SHIPPED`，`CANCELLED`/`SHIPPED` 无后继；相同状态更新视为幂等（允许且不报错）；其余迁移返回 409。PUT 订单时 `status` 必填，只传 `remark` 不允许。
- 删除：客户有订单不可删，商品被任何订单明细引用不可删（均 409）；订单仅 `CREATED`/`CANCELLED` 可删，明细随订单事务删除。
- 库存字段 `stock` 目前只做存储和校验，示例业务**没有扣减/回补库存**；订单也没有独立事件表或支付回调，这是学习可观测性的简化边界。

## 日志与查询

Grafana → Explore → 数据源选 Loki：

```logql
{service_name="order-api", service_namespace="logstudy", deployment_environment_name="local"}
{service_name="order-api"} | severity_text="ERROR"
{service_name="order-api"} | trace_id="<X-Trace-ID>"
```

业务日志名包括 `http.access`、`customer.created/updated/deleted`、`product.created/updated/deleted`、`order.created/fetched/updated/deleted`、`order.item_added/updated/removed`、`request failed`（配合 err）。每个请求开始时会生成随机 32 位 hex `trace_id` 和 12 位 hex `request_id`，写入 `X-Trace-ID`/`X-Request-ID` 响应头，并绑定到请求级 slog logger，供 handler 日志继承；这只是 logs 阶段没有 Traces SDK 的占位关联 ID，接入 traces 后会替换为真实 OTel span context，两者不是同一个值（每请求独立随机）。

原生 OTLP 端点下日志行（Body）是纯消息文本（如 `http.access`），`severity_text` / `trace_id` / `request_id` / `method` / `path` / `status` / `body_size` / `latency_ms` / `client_ip` 等字段在 Loki 返回的 stream 标签/Structured Metadata 中，点 `>` 展开即可，不需要 `| json` 解析。

## 配置要点

- `loki-config.yaml`：`limits_config.allow_structured_metadata: true`，7 天保留期（`limits_config.retention_period: 168h` + `compactor.retention_enabled: true` 两处一起生效）。
- `alloy-config.alloy`：`otelcol.receiver.otlp → otelcol.processor.batch → otelcol.exporter.otlphttp`，client.endpoint 填 `http://loki:3100/otlp`（otlphttp 自动拼 `/v1/logs`，不要另设 `logs_endpoint`）。
- 宿主机 OTLP 端口用 14317/14318，避开本机其他项目占用的 4317/4318。
- GORM 默认 logger 用标准库 log 写 stdout，绕过 slog/OTLP；这里用 `telemetry.NewGormLogger()` 的 slog 适配器（内部是 `gormlogger.NewSlogLogger`），只记 Warn 及以上的慢 SQL / SQL 错误，并从请求 ctx 取带 `trace_id`/`request_id` 的 slog logger，与业务日志走同一个 stdout JSON + OTLP Handler。

## 冒烟测试

仓库根有标准库脚本 `scripts/smoke_crud.py`，对真实 HTTP 接口做端到端断言：

```bash
python3 scripts/smoke_crud.py http://localhost:8080
# 通过时输出：OK http://localhost:8080: 407 checks passed
```

脚本覆盖统一响应、响应头、参数校验、分页过滤、客户/商品 CRUD 与引用删除、订单创建事务与金额快照、明细加改删及总价重算、状态机与非法迁移、订单删除限制等。每个客户/商品/订单都用时间戳后缀创建，多次运行不冲突，但会在库里留下测试数据（含 SHIPPED 订单及其商品/客户），不影响源码。

## 当前边界

logs 阶段只有日志：没有真实链路 span，`trace_id` 是随机兜底 ID；Tempo 与 Metrics/告警均未接入。下一步的演进版见 [traces/](../traces/README.md)。
