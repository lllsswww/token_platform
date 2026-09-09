# 阶段 02：Token 鉴权准入

`token_system` 实现建设路径阶段 01 + 02。Control Plane 与 Data Plane **分进程**：配置与 Key 写在控制面，网关只拉快照、校验身份并转发。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 渠道 / 映射 / 租户 / Token CRUD、配置快照、运维 UI |
| API Gateway | `http://127.0.0.1:8080` | `POST /v1/chat/completions`、`GET /v1/models`；鉴权后无状态转发 |
| MySQL | `127.0.0.1:3307`（compose） | `channel`、`model_route`、`tenant`、`token` |
| Redis | `127.0.0.1:6379` | Token 元数据缓存 `token:{hash}`；吊销黑名单 `token:revoked:{hash}` |
| 可选 fakeupstream | `http://127.0.0.1:18080` | 本地 OpenAI 兼容回声，只用于验收 |

网关环境变量只指向配置源（`SNAPSHOT_URL`、`CP_INTERNAL_URL`），**禁止**把上游 URL 写进环境变量后直接使用。Redis 不可用时网关回源 Control Plane，吊销仍以 DB 为准。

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

浏览器打开 `http://127.0.0.1:5173`。试调用默认打到 `http://127.0.0.1:8080`，必须填写 `sk-` Key。

也可 `cd web && npm run build`，然后让 Control Plane 用 `WEB_DIST=web/dist` 托管静态页，访问 `http://127.0.0.1:8081`。

密钥加解密依赖 `LOCAL_SECRET_KEY`，控制面与网关必须一致。

**`MYSQL_DSN` 写在 `token_system/configs/local.env`（或同目录 `.env`）**。Control Plane 启动时会自动加载并建表。网关不连库。模板见 `configs/example.env`。

```env
MYSQL_DSN=root:你的密码@tcp(127.0.0.1:3306)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true
REDIS_ADDR=127.0.0.1:6379
```

不必手工建库：Control Plane 启动时会 `CREATE DATABASE IF NOT EXISTS`，并自动建表。没有 Redis 时把 `REDIS_ADDR=off`，或忽略启动日志里的回源提示。

必须在 `token_system` 目录下执行 `go run ./cmd/controlplane`，否则找不到 `configs/local.env`。

若 `go mod` 校验失败，可临时：`$env:GOPROXY='https://goproxy.cn,direct'; $env:GOSUMDB='off'`。

## 验收路径

1. 渠道：Base URL 填 `http://127.0.0.1:18080/v1`，密钥任意非空（例如 `sk-local`）。
2. 映射：`public_model=demo-model`，绑到该渠道，`upstream_model` 可写成 `inner-model`。
3. 租户：新建一个启用中的租户。
4. Token：签发一把 Key，**立刻复制明文**；列表只显示前缀。
5. 试调用填写该 Key，选 `demo-model`，应返回上游响应，页面展示 `X-Request-Id` 与耗时。
6. 不填 Key / 填错 Key → HTTP 401，`error.code = TOKEN_INVALID`。
7. 吊销后再试调用 → HTTP 401，`error.code = TOKEN_REVOKED`。
8. 停用租户后再试调用 → HTTP 401，`error.code = TENANT_INACTIVE`。
9. 带合法 Key 访问 `GET /v1/models`，返回已启用的 `public_model`。
10. 试调用未配置模型仍得到 HTTP 404，`error.code = MODEL_NOT_FOUND`。

## 本阶段刻意不做

限流配额、资金、Kafka、计费、多渠道负载均衡、SSO、管理端登录。中间件空槽仍按固定顺序：

`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

本阶段已填 Auth；其余空槽 no-op。
