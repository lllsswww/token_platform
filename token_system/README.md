# 阶段 03：管理端鉴权与页面能力渲染

`token_system` 实现建设路径阶段 01–03。Control Plane 与 Data Plane **分进程**。管理端会话只保护配置 API 与运维 UI；网关转发仍只认 `sk-` Key。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 登录会话、能力码鉴权、渠道 / 映射 / 租户 / Token / IAM、配置快照 |
| API Gateway | `http://127.0.0.1:8080` | `POST /v1/chat/completions`、`GET /v1/models`；鉴权后无状态转发 |
| MySQL | `127.0.0.1:3307`（compose） | 阶段 01–03 表，含 `admin_user` 等 IAM 表 |
| Redis | `127.0.0.1:6379` | Token 缓存 `token:{hash}`；管理端会话 `admin:session:{id}` |
| 可选 fakeupstream | `http://127.0.0.1:18080` | 本地 OpenAI 兼容回声，只用于验收 |

网关环境变量只指向配置源（`SNAPSHOT_URL`、`CP_INTERNAL_URL`），**禁止**把上游 URL 写进环境变量后直接使用。Redis 不可用时网关回源 Control Plane；管理端会话回退到进程内存储。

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
```

不必手工建库：Control Plane 启动时会 `CREATE DATABASE IF NOT EXISTS`，并自动建表、写入能力码目录与预置角色。没有 Redis 时把 `REDIS_ADDR=off`。

必须在 `token_system` 目录下执行 `go run ./cmd/controlplane`，否则找不到 `configs/local.env`。

若 `go mod` 校验失败，可临时：`$env:GOPROXY='https://goproxy.cn,direct'; $env:GOSUMDB='off'`。

预置角色（数据初始化，不是代码写死）：`platform_admin`（全能力）、`ops_readonly`（所有 `.read` + 试调用）、`tenant_user`（本租户 Token 只读 + 试调用）、`tenant_admin`（本租户租户/Token 写 + 试调用，无 `channel.write` / `iam.*`）。

## 验收路径

1. 未登录访问任意运维页 → 跳到登录页。
2. 用 `admin` 登录，`GET /auth/me`（页面会自动拉）含 `roles`、`capabilities`、`data_scope.type=platform`。
3. 渠道：Base URL 填 `http://127.0.0.1:18080/v1`，密钥任意非空（例如 `sk-local`）。
4. 映射：`public_model=demo-model`，绑到该渠道，`upstream_model` 可写成 `inner-model`。
5. 租户：新建一个启用中的租户。
6. Token：签发一把 Key，**立刻复制明文**；列表只显示前缀。
7. 试调用填写该 Key，选 `demo-model`，应返回上游响应，页面展示 `X-Request-Id` 与耗时。
8. 不填 Key / 填错 Key → HTTP 401，`error.code = TOKEN_INVALID`。管理端 Cookie 不能代替网关 Key。
9. 吊销后再试调用 → HTTP 401，`error.code = TOKEN_REVOKED`。
10. 停用租户后再试调用 → HTTP 401，`error.code = TENANT_INACTIVE`。
11. 带合法 Key 访问 `GET /v1/models`，返回已启用的 `public_model`。
12. 试调用未配置模型仍得到 HTTP 404，`error.code = MODEL_NOT_FOUND`。
13. 建一个 `ops_readonly` 用户并登录：能看列表，看不到「新建」「吊销」；直接打开 `/users` 若无 `iam.read` 则进无权限页；用该会话 `POST /api/v1/channels` → HTTP 403。
14. 在「能力映射」给某角色增减码，该用户重新登录后菜单立即变化。

## 本阶段刻意不做

限流配额、资金、Kafka、计费、多渠道负载均衡、SSO、复杂 ABAC。中间件空槽仍按固定顺序：

`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

本阶段网关 Auth 仍只认 `sk-` Key；管理端鉴权不进入网关链。
