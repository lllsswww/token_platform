# 阶段 07：异步计量链路（Kafka）

`token_system` 实现建设路径阶段 01–07。Control Plane 与 Data Plane **分进程**。计量服务是第三条进程：只消费 Kafka，独占写入 `usage_event` / `usage_record`。

网关 Collector 仍在 Forward 完成后组装用量事件，但 **只 Produce**。生产路径禁止再用 MySQL Emitter，禁止与消费者双写。热路径在投递成功（或有界重试失败并丢弃）后结束，不回滚已经返回给客户端的推理结果。

本阶段仍然**不算钱**。小时聚合给报表，请求级事件给以后的结算。界面没有余额、账单、扣费。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 登录会话、能力码、配置、用量查询、计量流水、管道状态、死信重放、建表 |
| API Gateway | `http://127.0.0.1:8080` | 转发；Collector → Kafka `usage-event`（分区键 `tenant_id`） |
| Metering | `http://127.0.0.1:8082` | 消费 `usage-event`，去重、清洗、写 `usage_event`（`status=collected`）和小时 `usage_record`，失败进死信 |
| MySQL | `127.0.0.1:3307`（compose）或本机 3306 | 阶段 01–07 表 |
| Redis | `127.0.0.1:6379` | Token 缓存、会话、限流；计量去重 `metering:processed:{request_id}` |
| Kafka | `127.0.0.1:9092` | topic `usage-event` / `usage-event-dlt` |
| 可选 fakeupstream | `http://127.0.0.1:18080` | 本地 OpenAI 兼容回声 |

网关环境变量只指向配置源（`SNAPSHOT_URL`、`CP_INTERNAL_URL`），**禁止**把上游 URL 写进环境变量后直接使用。网关 **不要**再用 `MYSQL_DSN` 写用量。

Consumer Group 固定为 `metering`。以后计费 Worker 必须用另一个 group，禁止抢这一个。

## 启动

在 `token_system` 目录：

```powershell
docker compose up -d
go test ./...
go run ./cmd/controlplane
```

另开终端：

```powershell
go run ./cmd/gateway
go run ./cmd/metering
go run ./cmd/fakeupstream
```

先启动 Control Plane（建表），再启动计量服务。运维 UI（开发）：

```powershell
cd web
npm install
npm run dev
```

浏览器打开 `http://127.0.0.1:5173`。首次启动若库中还没有管理员，会创建引导账号 **`admin` / `admin123`**（可用 `ADMIN_BOOTSTRAP_PASSWORD` 覆盖）。登录后按能力码渲染菜单与按钮。试调用打到 `http://127.0.0.1:8080`，必须填写 `sk-` Key。

也可 `cd web && npm run build`，然后让 Control Plane 用 `WEB_DIST=web/dist` 托管静态页，访问 `http://127.0.0.1:8081`。

密钥加解密依赖 `LOCAL_SECRET_KEY`，控制面与网关必须一致。

**`MYSQL_DSN` 与 `KAFKA_BROKERS` 写在 `token_system/configs/local.env`（或同目录 `.env`）**。模板见 `configs/example.env`。没有 Kafka 时把 `KAFKA_BROKERS=off`：网关仍转发，用量被丢弃。停掉计量进程时网关转发必须仍成功，管道页积压会增加。

```env
MYSQL_DSN=root:你的密码@tcp(127.0.0.1:3306)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true
REDIS_ADDR=127.0.0.1:6379
KAFKA_BROKERS=127.0.0.1:9092
KAFKA_TOPIC=usage-event
KAFKA_DLT_TOPIC=usage-event-dlt
KAFKA_GROUP=metering
ADMIN_BOOTSTRAP_PASSWORD=admin123
REDIS_FAIL_POLICY=allow
LIMIT_COMBINE=inherit
ROUTE_SELECTOR=weighted_rr
```

必须在 `token_system` 目录下执行 `go run`，否则找不到 `configs/local.env`。

若 `go mod` 校验失败，可临时：`$env:GOPROXY='https://goproxy.cn,direct'; $env:GOSUMDB='off'`。

预置角色：`platform_admin`（全能力，含 `metering.replay`）、`ops_readonly`（所有 `.read` + 试调用，含 `metering.read`）、`tenant_user` / `tenant_admin`（含 `usage.read`，不含计量管道）。

用量菜单要 `usage.read`。计量流水 / 管道要 `metering.read`。重放按钮只绑 `metering.replay`。

## 验收路径

1. 未登录访问任意运维页 → 跳到登录页。
2. 用 `admin` 登录，`GET /auth/me` 含 `metering.read` 与 `metering.replay`。
3. 渠道：Base URL 填 `http://127.0.0.1:18080/v1`，探活路径 `/healthz`，密钥任意非空。
4. 映射：`public_model=demo-model` 指向该渠道。
5. 租户 + Token：签发一把 Key，立刻复制明文。
6. 试调用填写该 Key，选 `demo-model`，应返回上游响应。网关日志出现 Kafka produce，而不是 MySQL insert。
7. 打开「用量」：同一 `request_id` 只有一行，`status=collected`，没有费用列。
8. 打开「计量流水」：对应小时桶 `request_count` / `total_tokens` 增加；点开能下钻到同一 `request_id`。
9. 打开「管道」：能看到积压、最近消费时间、死信条数。停掉 `cmd/metering` 后再打请求，转发仍 200，积压上升；重新启动消费者后明细补上且不重复。
10. 同一 `request_id` 重放或重复投递，`usage_event` 仍一行，小时桶不双计。
11. 无 `metering.read` 看不到计量菜单，管道接口 403。无 `metering.replay` 看不到重放按钮，重放接口 403。
12. 打未配置模型仍是 404 `MODEL_NOT_FOUND`，不产生用量。上游失败不记用量。

## 本阶段刻意不做

accounts / holds / ledger、Freeze / Charge、正式账单、在 Kafka 消息里放扣款金额、计量服务 UPDATE 账户、再建带 `request_id` 唯一的 `usage_record`、给小时表加 `cost_amount`。

MySQL Emitter 仅留作单测 / 离线替身。

中间件顺序不变：

`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

Freeze 仍为空槽。采集发生在 Forward 完成之后，失败不回写客户端状态。
