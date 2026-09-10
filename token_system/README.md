# 阶段 05：路由与多渠道

`token_system` 实现建设路径阶段 01–05。Control Plane 与 Data Plane **分进程**。管理端会话只保护配置 API 与运维 UI；网关转发仍只认 `sk-` Key。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 登录会话、能力码鉴权、渠道 / 映射 / 租户 / Token / IAM / 限流 / 配额 / 路由观察、配置快照 |
| API Gateway | `http://127.0.0.1:8080` | `POST /v1/chat/completions`、`GET /v1/models`；鉴权、限流、配额、按健康与权重选路后转发 |
| MySQL | `127.0.0.1:3307`（compose） | 阶段 01–05 表；`channel` / `model_route` 含探活与权重列 |
| Redis | `127.0.0.1:6379` | Token 缓存、会话、限流计数、渠道健康集、熔断状态 |
| 可选 fakeupstream | `http://127.0.0.1:18080` | 本地 OpenAI 兼容回声；`GET /healthz` 与 `GET /` 用于探活 |

网关环境变量只指向配置源（`SNAPSHOT_URL`、`CP_INTERNAL_URL`），**禁止**把上游 URL 写进环境变量后直接使用。健康集与熔断放 Redis，多实例选路一致。没有 Redis 时网关退化为进程内探活（实例之间不会共享）。

选路策略从配置读取，本阶段实现 **加权轮询**（`ROUTE_SELECTOR=weighted_rr`）。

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

运维 UI（开发）：

```powershell
cd web
npm install
npm run dev
```

浏览器打开 `http://127.0.0.1:5173`。首次启动若库中还没有管理员，会创建引导账号 **`admin` / `admin123`**（可用 `ADMIN_BOOTSTRAP_PASSWORD` 覆盖）。登录后按能力码渲染菜单与按钮。试调用打到 `http://127.0.0.1:8080`，必须填写 `sk-` Key，与管理端 Cookie 互不混用。

也可 `cd web && npm run build`，然后让 Control Plane 用 `WEB_DIST=web/dist` 托管静态页，访问 `http://127.0.0.1:8081`。

密钥加解密依赖 `LOCAL_SECRET_KEY`，控制面与网关必须一致。

**`MYSQL_DSN` 写在 `token_system/configs/local.env`（或同目录 `.env`）**。Control Plane 启动时会自动加载并建表。网关不连库。模板见 `configs/example.env`。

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

必须在 `token_system` 目录下执行 `go run ./cmd/controlplane`，否则找不到 `configs/local.env`。

若 `go mod` 校验失败，可临时：`$env:GOPROXY='https://goproxy.cn,direct'; $env:GOSUMDB='off'`。

预置角色（数据初始化，不是代码写死）：`platform_admin`（全能力）、`ops_readonly`（所有 `.read` + 试调用，含 `channel.health.read`）、`tenant_user` / `tenant_admin`（不含渠道写与路由观察）。

同一 `public_model` 可挂多条 `enabled` 渠道。网关先去掉不健康 / 熔断中的渠道，再按权重轮询。转发响应带 `X-Target-Channel`。无 enabled 映射仍是 404 `MODEL_NOT_FOUND`；有映射但过滤后为空是 503 `SERVICE_UNAVAILABLE`。

## 验收路径

1. 未登录访问任意运维页 → 跳到登录页。
2. 用 `admin` 登录，`GET /auth/me` 含 `roles`、`capabilities`、`data_scope.type=platform`，且包含 `channel.health.read`。
3. 渠道：Base URL 填 `http://127.0.0.1:18080/v1`，探活路径 `/healthz`，密钥任意非空。健康列应变绿。
4. 再建第二条渠道（可同样指向 fakeupstream，或另一地址）。
5. 映射：`public_model=demo-model` 勾选两条渠道，分别设权重（例如 3 与 1）。上游模型名可不同。
6. 租户 + Token：签发一把 Key，立刻复制明文。
7. 试调用填写该 Key，选 `demo-model`，应返回上游响应；页面展示 `X-Request-Id`、`X-Target-Channel` 与耗时。多次调用应能看到不同 `X-Target-Channel`（权重不为 0 时）。
8. 停用其中一条渠道，或把探活路径改成必定失败的地址并等待探活周期：该渠道不再被选中。两条都不可用时 → HTTP 503，`error.code = SERVICE_UNAVAILABLE`。
9. 打未配置模型仍得到 HTTP 404，`error.code = MODEL_NOT_FOUND`（不要变成 503）。
10. 「路由观察」显示最近探活时间；熔断中的渠道有标记。无 `channel.health.read` 的账号看不到该菜单。
11. 无 Key / 错 Key / 已吊销 / 租户停用的鉴权行为与阶段 02 相同。
12. 限流 / 配额验收与阶段 04 相同。

## 本阶段刻意不做

按租户专属渠道包、计量落库、Kafka、计费、成本路由、在 RoutePicker 里查余额、按模型 if-else 选渠道。中间件顺序不变：

`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

Freeze 仍为空槽。熔断计数在 Route 之后回写 Redis，不写进 Forward 函数内部。
