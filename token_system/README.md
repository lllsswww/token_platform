# 阶段 06：计量采集（不计费）

`token_system` 实现建设路径阶段 01–06。Control Plane 与 Data Plane **分进程**。管理端会话只保护配置 API 与运维 UI；网关转发仍只认 `sk-` Key。

成功请求会留下一条 `usage_event`：**谁、哪把 Key、哪个模型、哪条渠道、多少 tokens、耗时、request_id**。平台有「数」，还没有「钱」。任何页面和接口都没有扣费金额。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 登录会话、能力码鉴权、配置、只读用量查询、建表 |
| API Gateway | `http://127.0.0.1:8080` | 转发；响应完成后 Collector 采集 usage，经 `UsageEmitter` 写入 `usage_event` |
| MySQL | `127.0.0.1:3307`（compose）或本机 3306 | 阶段 01–06 表，含 `usage_event` |
| Redis | `127.0.0.1:6379` | Token 缓存、会话、限流计数、渠道健康；可选 `usage:seen:{request_id}` |
| 可选 fakeupstream | `http://127.0.0.1:18080` | 本地 OpenAI 兼容回声，响应带 `usage`；SSE 在结束帧给出最终 usage |

网关环境变量只指向配置源（`SNAPSHOT_URL`、`CP_INTERNAL_URL`），**禁止**把上游 URL 写进环境变量后直接使用。本阶段网关额外使用 `MYSQL_DSN` 写用量表（开发闭环）；阶段 07 换成 Kafka 后必须关掉 MySQL Emitter，禁止双写。

Collector 挂在 Forward 的 `OnComplete`，不把 JSON 解析写进转发函数。写库走有界内存队列，满则丢弃并打日志；写表失败不得改写客户端已返回的成功语义。`request_id` 唯一，重复写入忽略。

配额仍按请求次数预扣（阶段 04）。TPM 在采集到真实 `total_tokens` 后做一次多退少补，与资金无关。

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
go run ./cmd/fakeupstream
```

先启动 Control Plane，以便建好 `usage_event`。运维 UI（开发）：

```powershell
cd web
npm install
npm run dev
```

浏览器打开 `http://127.0.0.1:5173`。首次启动若库中还没有管理员，会创建引导账号 **`admin` / `admin123`**（可用 `ADMIN_BOOTSTRAP_PASSWORD` 覆盖）。登录后按能力码渲染菜单与按钮。试调用打到 `http://127.0.0.1:8080`，必须填写 `sk-` Key，与管理端 Cookie 互不混用。

也可 `cd web && npm run build`，然后让 Control Plane 用 `WEB_DIST=web/dist` 托管静态页，访问 `http://127.0.0.1:8081`。

密钥加解密依赖 `LOCAL_SECRET_KEY`，控制面与网关必须一致。

**`MYSQL_DSN` 写在 `token_system/configs/local.env`（或同目录 `.env`）**。Control Plane 启动时会自动加载并建表。模板见 `configs/example.env`。

```env
MYSQL_DSN=root:你的密码@tcp(127.0.0.1:3306)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true
REDIS_ADDR=127.0.0.1:6379
ADMIN_BOOTSTRAP_PASSWORD=admin123
REDIS_FAIL_POLICY=allow
LIMIT_COMBINE=inherit
ROUTE_SELECTOR=weighted_rr
HEALTH_PROBE_INTERVAL=10s
HEALTH_PROBE_TIMEOUT=2s
HEALTH_FAIL_THRESHOLD=3
BREAKER_FAIL_RATE=0.5
BREAKER_OPEN=30s
```

不必手工建库：Control Plane 启动时会 `CREATE DATABASE IF NOT EXISTS`，并自动建表、增量加列、写入能力码目录与预置角色。没有 Redis 时把 `REDIS_ADDR=off`。

必须在 `token_system` 目录下执行 `go run ./cmd/controlplane` 与 `go run ./cmd/gateway`，否则找不到 `configs/local.env`。

若 `go mod` 校验失败，可临时：`$env:GOPROXY='https://goproxy.cn,direct'; $env:GOSUMDB='off'`。

预置角色（数据初始化，不是代码写死）：`platform_admin`（全能力）、`ops_readonly`（所有 `.read` + 试调用，含 `usage.read`）、`tenant_user` / `tenant_admin`（含 `usage.read`，只能看自己租户的用量）。

用量菜单与查询 API 都要求 `usage.read`。无此码不出现菜单，调用量接口返回 403。

## 验收路径

1. 未登录访问任意运维页 → 跳到登录页。
2. 用 `admin` 登录，`GET /auth/me` 含 `usage.read`。
3. 渠道：Base URL 填 `http://127.0.0.1:18080/v1`，探活路径 `/healthz`，密钥任意非空。
4. 映射：`public_model=demo-model` 指向该渠道。
5. 租户 + Token：签发一把 Key，立刻复制明文。
6. 试调用填写该 Key，选 `demo-model`，应返回上游响应，并展示本次 prompt / completion / total tokens。HTTP 200 时「已写入列表」。
7. 打开「用量」：能按租户 / 模型 / 渠道 / 时间筛选；同一 `request_id` 只有一行；没有费用、余额、账单列。
8. 从试调用点「在用量中查看」，列表能对上同一条 `request_id` 与 tokens。
9. 打未配置模型仍是 404 `MODEL_NOT_FOUND`，用量列表不新增行。上游失败（5xx）不记用量。
10. SSE 勾选后仍透传；结束帧带 usage 时列表 tokens 非零。缺失 `usage` 字段则 tokens=0 且标记「不完整」，不会编造数字。
11. 无 `usage.read` 的账号看不到用量菜单，`GET /api/v1/usage` 返回 403。
12. 限流 / 配额 / 路由验收与阶段 04–05 相同。

## 本阶段刻意不做

Kafka、定价、账单、账户、freeze/charge、小时聚合 `usage_record`、`cost_amount`、按需求表 38 再做一套 JSON 主列、按渠道分表、在 Collector 里乘单价。

中间件顺序不变：

`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

Freeze 仍为空槽。采集发生在 Forward 完成之后，失败不回写客户端状态。
