# 阶段 01：最小可用转发网关

`token_system` 实现建设路径阶段 01。Control Plane 与 Data Plane **分进程**：配置写入控制面，网关只拉快照并转发。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 渠道 / 映射 CRUD、配置快照、运维 UI |
| API Gateway | `http://127.0.0.1:8080` | `POST /v1/chat/completions`，无状态转发 |
| MySQL | `127.0.0.1:3307` | 仅 `channel`、`model_route` 两张表 |
| 可选 fakeupstream | `http://127.0.0.1:18080` | 本地 OpenAI 兼容回声，只用于验收，不是推理引擎 |

网关环境变量只指向配置源（`SNAPSHOT_URL`），**禁止**把上游 URL 写进环境变量后直接使用。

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

浏览器打开 `http://127.0.0.1:5173`。试调用默认打到 `http://127.0.0.1:8080`。

也可 `cd web && npm run build`，然后让 Control Plane 用 `WEB_DIST=web/dist` 托管静态页，访问 `http://127.0.0.1:8081`。

密钥加解密依赖 `LOCAL_SECRET_KEY`，控制面与网关必须一致。

**`MYSQL_DSN` 写在 `token_system/configs/local.env`（或同目录 `.env`）**，改这一行即可。Control Plane 启动时会自动加载；网关不连库，不用配 DSN。模板见 `configs/example.env`。

```env
MYSQL_DSN=root:你的密码@tcp(127.0.0.1:3306)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true
```

不必手工建库：Control Plane 启动时会 `CREATE DATABASE IF NOT EXISTS`，并自动建 `channel` / `model_route` 表。账号需要有建库权限（本地 root 一般可以）。

必须在 `token_system` 目录下执行 `go run ./cmd/controlplane`，否则找不到 `configs/local.env`。

若 `go mod` 校验失败，可临时：`$env:GOPROXY='https://goproxy.cn,direct'; $env:GOSUMDB='off'`。

## 验收路径

1. 渠道：Base URL 填 `http://127.0.0.1:18080/v1`，密钥任意非空（例如 `sk-local`）。
2. 映射：`public_model=demo-model`，绑到该渠道，`upstream_model` 可写成 `inner-model`。
3. 试调用选 `demo-model`，应返回上游响应，页面展示 `X-Request-Id` 与耗时。
4. 试调用改成未配置模型（如 `not-exist`），应得到 HTTP 404，`error.code = MODEL_NOT_FOUND`。
5. 重启网关后再试调用，同一套配置仍可转发。

## 本阶段刻意不做

Token 鉴权、限流配额、资金、Kafka、计费、多渠道负载均衡、自建推理、在网关写账户/用量表。中间件空槽已按固定顺序留好：

`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`
