# token_system · 数据中心 Token 运营平台

面向大模型 API 经营的运营平台：鉴权网关、计量计费、租户与子账号、账单结算、限流风控，并带算力分配、OpenAI 兼容推理入口和 AI 平台（RAG / Agent）。

## 目录

- [1. 项目简介](#1-项目简介)
- [2. 特性](#2-特性)
- [3. 快速开始](#3-快速开始)
- [4. 配置说明](#4-配置说明)
- [5. 使用文档](#5-使用文档)
- [6. 目录结构](#6-目录结构)
- [7. 贡献指南](#7-贡献指南)
- [8. 开源许可证](#8-开源许可证)
- [9. 联系与致谢](#9-联系与致谢)

## 1. 项目简介

**定位。** 数据中心把 GPU 算力和大模型能力作为服务对外经营时，需要一套从"接入"到"收款"的完整运营底座。本平台就是这层底座：租户开户后签发 API Key（`sk-...`），调用经网关鉴权并转发到模型上游，用量经 Kafka 异步计量，再冻结、结算、出账和对账。

**解决的问题。**

- 对外售卖模型调用：统一鉴权、路由、限流、内容安全，兼容 OpenAI 协议，客户不用改 SDK。
- 精确计费：按模型和租户定价，请求前冻结、完成后按实际用量结算，账务有唯一键防重复扣费。
- 经营 GPU 等资源：库存由集群内采集器上报，订单触发集群内代理在租户 Namespace 里创建 vLLM。
- 多租户管理：租户、子账号、预算、账单、发票、对账，一个控制面管完。

**两个入口。** 同一套控制面提供管理控制台（渠道、路由、定价、审核、对账）和客户门户（选购、费用、资源、子账号）。页面刷新或新开标签会先退出登录，开发环境也一样，没有关闭开关。

**技术栈。** 后端 Go 1.22（Gin + MySQL + Redis + Kafka，进程间 HTTP），前端 Vue 3 + Vite。

**部署目标。** 目标环境是 Kubernetes 集群。GPU、存储和网络库存来自集群内采集器；GPU 工作负载由集群内运行的 `cmd/agent` 创建。把平台进程放进 Kubernetes 不会自动出现 GPU、网络或存储，平台也不保存 kubeconfig。

## 2. 特性

**调用与接入**

- OpenAI 兼容接口：对话、补全、向量、图像、视频，支持 SSE 流式。
- API Key 只存 SHA-256；支持 IP 白名单、吊销、冻结、过期。
- 上游路由：健康探测、熔断，按加权轮询、最少连接、最低延迟或成本选路；可选失败重试、粘滞路由、渠道多密钥。
- 可选精确响应缓存（默认关闭）和内部协议转换（`LITELLM_BASE_URL`）。

**计量与计费**

- 用量经 Kafka 异步入库，按请求去重；死信可在「管道」页重放。
- 单价按元 / 1K tokens，可分别给输入、输出、缓存、推理、工具调用计价；合同价优先于挂牌价。
- 请求前冻结预估费用，完成后按实际结算；失败默认不收费。
- 预付 / 后付、信用额度、宽限期、预算（`deny` / `warn`）。
- 充值、订单、对公转账、支付回调、红字调整、发票、对账工单。

**风控与观测**

- 按全局、租户、Key、模型限制频率、Token 量与并发；Redis 故障策略可选放行或拒绝。
- 输入输出内容安全检查，IP / Key 黑名单，登录失败锁定。
- 健康检查、Prometheus 指标、请求追踪、告警、审计。

**算力与 AI**

- GPU 库存按节点空闲卡计数，采集器读取 DCGM / Prometheus，可选查询 VAST、UFM。
- 集群内代理创建 / 删除 vLLM Deployment 和 Service，开通状态实时推送。
- 推理入口（OpenAI 兼容）、AI 平台（RAG、Agent、知识库）。

**账号与登录**

- 本地密码、OIDC、LDAP、手机验证码；主账号可邀请、启用、停用子账号。
- 服务器入口支持 legacy / split 两种形态，split 下门户、控制台、集群三个入口分域、分来源放行。

## 3. 快速开始

服务器部署以 [服务器部署.md](../服务器部署.md) 为准（含 Docker、Go、Node 的完整安装命令和对公网开放的逐步清单），本节给出主线步骤。本机步骤只用于开发，命令的工作目录默认是 `token_system`。

### 3.1 环境依赖

目标服务器系统为 Ubuntu 22.04。**`deploy/install.sh` 不会代为安装下表软件**，需先装好并确认版本。

| 软件 | 最低版本 | 用途 | 推荐来源 |
|------|----------|------|----------|
| Docker Engine + Compose 插件 | `docker compose version` 能运行（Compose v2） | MySQL / Redis / Kafka / 入口 Nginx | [Docker 官方 apt 源](https://docs.docker.com/engine/install/ubuntu/)，不用发行版 `docker.io` |
| Go | 1.22+ | 编译各业务二进制（`CGO_ENABLED=0`） | [go.dev 官方 tarball](https://go.dev/doc/install)；Ubuntu 22.04 自带 `golang-go` 通常低于 1.22 |
| Node.js（含 npm） | 18+（推荐 20.x LTS） | 仅构建前端 `web/`（Vite 6、Vue 3.5） | [NodeSource](https://github.com/nodesource/distributions) 或 Node 官方二进制 |
| `curl`、`openssl`、`ca-certificates` | 系统自带即可 | 健康检查、生成密钥 | `apt` |

由 `docker-compose.yml` 拉起的依赖：

| 依赖 | 版本与端口 | 用途与失败行为 |
|------|-----------|----------------|
| MySQL | 8.0，库 `token_gw`（utf8mb4），宿主 **3307**，只绑 `127.0.0.1` | 业务数据。控制面、计费、计量、算力、AI 平台连不上会退出；网关连不上仍启动，但视频任务状态不可用；推理入口不连库 |
| Redis | 7，宿主 **6379**，只绑 `127.0.0.1` | 限流、Key 缓存、会话、租约、快照通知。连不上时控制面会话退回进程内存，重启后登录失效，多副本控制面须配置 Redis |
| Kafka | 3.8（`apache/kafka:3.8.1`，KRaft），宿主 **9092** | 用量事件。`KAFKA_BROKERS` 设为 `off` 或空时计量进程退出，网关继续转发但不投递用量 |
| Nginx | `nginx:1.27-alpine`，host 网络 | 服务器统一入口，由 `install.sh` 生成配置。本机 `go run` 不需要 |
| MinIO | 可选，compose 中默认注释 | 仅当 `OBJECT_STORE=minio`。默认 `fs`，目录 `data/objects` |

目标集群里还需要 Kubernetes、DCGM / Prometheus，以及按需的 VAST、UFM，供采集器和 GPU 代理使用。这些在集群内运行，**不是** `install.sh` 安装的服务，平台进程也不保存 kubeconfig。本机调试不需要它们。

装完后确认：

```bash
docker --version && docker compose version
go version          # ≥ go1.22
node -v && npm -v   # ≥ v18
curl --version && openssl version
```

内网环境可能需要配置 Docker 镜像源和 Go 代理（例如 `go env -w GOPROXY=https://goproxy.cn,direct`），写法见 [服务器部署.md](../服务器部署.md) 的「准备」一节。

### 3.2 服务器部署

在 Linux 服务器上执行。MySQL、Redis、Kafka 用 Docker Compose，业务进程用 systemd，页面和调用接口共用一个入口端口。

**1）放置代码。** 建议 `git clone`，不要把开发机的 `data/` 和 `configs/local.env` 拷上去：

```bash
sudo mkdir -p /opt
sudo git clone https://github.com/lllsswww/token_platform.git /opt/token-ops
```

私有仓库先配置 SSH 或 token，并换成你有权限的地址。

**2）执行安装。**

```bash
cd /opt/token-ops/token_system
sudo bash deploy/install.sh
```

脚本依次完成：

1. 没有 `deploy/server.env` 时，按 `deploy/server.env.example` 生成，写入本机 IP 和随机管理员密码。选了 split 形态时先校验入口各项，缺项或不合法则在改动任何东西之前退出。
2. 生成 `configs/local.env`（再次执行时保留已有密钥，不重置已创建的管理员）。
3. 启动 MySQL、Redis、Kafka，并等待就绪。
4. 构建 `web/dist` 并编译 Go 程序。
5. 写入并启动 systemd 单元 `token-*.service`，推理会等算力端口打开后再启动。
6. 生成 `deploy/nginx.generated.conf`（`deploy/docker-compose.edge.yml`，host 网络）并启动入口。
7. 检查各服务健康和登录接口。

结束时终端打印控制台地址和管理员密码，**登录后请马上修改密码**。

**3）入口形态。** 由 `deploy/server.env` 里 `PORTAL_HOST` 和 `API_HOST` 是否都填写决定：

| 形态 | 条件 | 监听 | 用途 |
|------|------|------|------|
| legacy（默认） | 两项任一为空 | `EDGE_PORT`（默认 8088）一个监听：`/login`、`/portal/login`、`/api` 进控制面，`/v1` 进网关，`/internal/` 不对外 | 仅开发或内网，**不要对公网放行** |
| split | 两项都填，并填 `CONSOLE_HOST`、三组 `*_ALLOW` | 公网入口 `EDGE_PORT`（门户域名路径白名单 + API 域名只有 `/v1/`，其余与未知 Host 一律 404）；控制台入口 `CONSOLE_PORT`（默认 8089）；集群入口 `CLUSTER_PORT`（默认 8090，只开放 `/agent/v1` 和 `POST /v1/inventory`）。三个监听各自只允许对应来源 | 对公网开放 |

没有域名（legacy）时的访问地址：

| 入口 | 地址 |
|------|------|
| 控制台 | `http://<PUBLIC_HOST>:8088/login` |
| 客户门户 | `http://<PUBLIC_HOST>:8088/portal/login` |
| 调用接口 | `http://<PUBLIC_HOST>:8088/v1` |

业务端口（8080–8085、18090、3307、6379、9092 等）只监听本机，由入口转发；legacy 形态防火墙放行 `EDGE_PORT` 即可，但只限内网。

**4）升级、检查、停止。**

```bash
cd /opt/token-ops && sudo git pull && cd token_system
sudo bash deploy/install.sh upgrade   # 重新编译并重启，保留数据库和已有密钥
sudo bash deploy/install.sh check     # 健康检查和登录验证；split 下还会逐条核对入口规则
sudo bash deploy/install.sh stop      # 停止业务和容器，不删数据卷
journalctl -u token-gateway -f        # 查看日志
```

`upgrade` 与首次部署是同一流程。systemd 单元名：`token-gateway`、`token-controlplane`、`token-billing`、`token-metering`、`token-compute`、`token-inference`、`token-aiplatform`。没有 `token-collector`：采集器和 GPU 代理跑在集群里。

> 不要执行 `docker compose down -v`，会删掉 MySQL 数据卷。

### 3.3 对公网开放

默认部署是 legacy，**不能把 `EDGE_PORT` 直接对公网放行**。要让客户在公网打开门户，使用 split 形态，并在脚本之外准备域名、证书、负载均衡、WAF 和防火墙。公网只开放门户和 API 两个域名；控制台用内网域名，不进公网 DNS 和证书。

要点（完整十步与验收清单见 [服务器部署.md](../服务器部署.md)「对公网开放客户门户」，WAF 规则见 [docs/公网暴露落地方案.md](docs/公网暴露落地方案.md)）：

1. **首次安装前先手工写好 `server.env`。** 没有该文件时脚本会按样例生成并继续部署，三个域名为空，会装成 legacy。

   ```bash
   cp deploy/server.env.example deploy/server.env
   ```

   至少填写：

   ```text
   PUBLIC_SCHEME=https
   PORTAL_HOST=portal.example.com
   API_HOST=api.example.com
   CONSOLE_HOST=console.internal.example.com   # 三个域名互不相同

   EDGE_ALLOW=10.0.1.9              # 公网负载均衡的内网地址
   CONSOLE_ALLOW=10.0.2.0/24        # 办公网或 VPN
   CLUSTER_ALLOW=10.0.3.0/24        # 集群出口

   MYSQL_ROOT_PASSWORD=<强口令>      # 只许字母、数字和 _ . ~ -，须在首次部署前填好
   REDIS_PASSWORD=<强口令>
   REDIS_FAIL_POLICY=deny
   ADMIN_BOOTSTRAP_PASSWORD=         # 留空，由脚本生成随机密码
   PSP_SANDBOX=false
   ```

2. **执行安装与自检。** `sudo bash deploy/install.sh`，再 `sudo bash deploy/install.sh check`，出现 `DOWN` 先处理。
3. **公网负载均衡。** 终结 TLS，保留原始 Host 转发到 `EDGE_PORT`；**覆盖（不是追加）`X-Forwarded-For`**，网关按其最左侧地址校验 Key 的来源白名单；开通状态推送与流式调用不要缓冲响应，推送读超时不低于 1 小时；请求体上限不低于 `EDGE_UPLOAD_MAX` / `EDGE_API_BODY_MAX`。
4. **防火墙。** 平台机只放行：`EDGE_PORT` 仅公网负载均衡、`CONSOLE_PORT` 仅办公网或 VPN、`CLUSTER_PORT` 仅集群出口、22 仅堡垒机。其余端口不放行外部来源。
5. **集群侧。** 开通代理 `cmd/agent` 的 `platform_url` 与采集器 `cmd/collector` 的 `url` 改为走集群入口 `http://<CLUSTER_BIND>:<CLUSTER_PORT>`，采集器带 `INVENTORY_TOKEN`。
6. **三边验收后再切 DNS。** 在公网、办公网、集群分别验证：未知域名与直连 IP 为 404、门户上 `/login` `/internal/` `/agent/v1` `/metrics` 为 404、伪造 `X-Forwarded-For` 无法绕过 Key 白名单、支付回调验签、租户完整调用链路等。任何一条不满足不要上线。
7. **第三方回调**都落在门户域名上：支付 `https://<PORTAL_HOST>/api/v1/payments/callback`，人脸核验 `/api/v1/kyc/face/callback`，客户单点登录 `/api/v1/auth/sso/callback`。
8. **备份**（见 4.6）并在隔离环境演练恢复后再开放。

### 3.4 本机开发

确认 `go version`（1.22+）、`node -v`（18+）、`docker compose version`，Docker 已在运行。

**Windows（PowerShell）**

```powershell
copy configs\example.env configs\local.env
cd web
npm install
cd ..
.\start-all.ps1
```

脚本拉起依赖容器，等 3307、6379、9092 就绪后编译并启动 7 个后端和前端 dev server。端口被占用时加 `-Force`（不会结束 Docker 占用的端口）。Windows 的 Smart App Control 拦截未签名程序时，脚本改为在 Docker 里跑 Linux 二进制。预期输出 `Console: http://127.0.0.1:5173/login  (admin / admin123)` 和 `OK   8081`；出现 `DOWN` 时看 `bin\<name>.err.log`。

**Linux / macOS**

```bash
cp configs/example.env configs/local.env
docker compose up -d
```

后端每个进程单独开一个终端，上一个的 `/healthz` 返回 200 再开下一个：

```bash
go run ./cmd/controlplane
go run ./cmd/billing
go run ./cmd/metering
go run ./cmd/compute
go run ./cmd/inference
go run ./cmd/gateway
go run ./cmd/aiplatform
```

前端：`cd web && npm install && npm run dev`。计量在 Kafka 未就绪时会退出。

### 3.5 验证

- 控制面 `http://127.0.0.1:8081/healthz` 含 `"ok":true`，`/readyz` 含 `"ready":true`。
- 网关 `http://127.0.0.1:8080/readyz` 在快照载入后含 `"ready":true`，未载入时为 503。
- 浏览器打开 `http://127.0.0.1:5173/login`，用 `admin` / `admin123` 进入控制台；客户门户是 `/portal/login`。引导账号只在库里还没有用户时创建，密码是 `ADMIN_BOOTSTRAP_PASSWORD`。

全量测试：`go test ./...`；需要真实 MySQL 的测试加 `-tags live`。Windows 上用 `curl.exe`，避免 PowerShell 把 `curl` 换成 `Invoke-WebRequest`。

### 3.6 进程与端口

| 进程 | 默认地址 | 环境变量 | 职责 |
|------|----------|----------|------|
| controlplane | `127.0.0.1:8081` | `CP_HTTP_ADDR` | `/api/v1`、登录、配置快照、观测；托管 `web/dist` |
| gateway | `127.0.0.1:8080` | `GW_HTTP_ADDR` | 鉴权转发；`/healthz`、`/readyz`、`/metrics` |
| metering | `127.0.0.1:8082` | `METERING_HTTP_ADDR` | 消费 Kafka，清洗并聚合用量 |
| billing | `127.0.0.1:8083` | `BILLING_HTTP_ADDR` | 冻结、结算、出账、对账 |
| compute | `127.0.0.1:8084` | `COMPUTE_HTTP_ADDR` | GPU 分配与释放、库存上报入口 |
| aiplatform | `127.0.0.1:8085` | `AI_HTTP_ADDR` | RAG、Agent、知识库 |
| inference | `127.0.0.1:18090` | `INFERENCE_HTTP_ADDR` | OpenAI 兼容推理入口 |
| Nginx（服务器） | `:8088`（split 另有 `:8089`、`:8090`） | `EDGE_PORT`、`CONSOLE_PORT`、`CLUSTER_PORT` | 统一入口，由 `install.sh` 生成 |
| 前端 dev | `127.0.0.1:5173` | — | Vite，`/api` 与 `/internal` 代理到控制面 |

请求链路：

```text
客户端 ──(Bearer sk-...)──▶ Gateway :8080 ──▶ 模型上游
控制台/门户 ──▶ Control Plane :8081 ◀── 配置快照 / Key 查询 ── Gateway
用量 ──▶ Kafka ──▶ Metering :8082 ──▶ Billing :8083（扣费、出账、对账）
```

## 4. 配置说明

### 4.1 配置文件与加载规则

| 文件 | 场景 | 说明 |
|------|------|------|
| `configs/example.env` | 样例 | 全量变量与注释，以它为准 |
| `configs/local.env` | 本机调试 | 复制自 `example.env`，含密钥，不入库 |
| `deploy/server.env` | Linux 服务器 | 复制自 `deploy/server.env.example`，运维只改这一份 |
| `configs/local.env`（服务器） | Linux 服务器 | **由 `install.sh` 每次整文件重写**，不要手改，改动请写到 `server.env` |

进程读取顺序：进程里已设置的环境变量优先；文件只读第一个能打开的：`TOKEN_ENV_FILE`，否则 `./.env`，否则 `configs/local.env`，三份不叠加。控制面、计费、算力读同一份 `configs/local.env`，开关不用按进程再配一遍。

### 4.2 取值顺序与自动生成

服务器上 `install.sh` 与 `upgrade` 按下面规则生成 `configs/local.env`：

- **`server.env` 优先，其次沿用已有 `local.env`，最后是默认值。** 空字符串视为未设置，空的 `server.env` 不会盖掉已经填过的 `local.env`。适用：依赖口令、`REDIS_FAIL_POLICY`、库存与开通开关、协议转换、响应缓存、选路开关等。
- **只读 `server.env`、不沿用旧值：** `PSP_SANDBOX`、`AUTH_PUBLIC_BASE`、`AUTH_SSO_REDIRECT`、`PSP_NOTIFY_BASE`，因为它们跟随域名和部署形态（后三者留空则按本次对外地址生成）。`CP_ALLOWED_ORIGINS` 留空时按本次控制台和门户地址重写。
- **自动生成并保留：** `LOCAL_SECRET_KEY`、`AI_INTERNAL_KEY`、`PSP_HMAC_SECRET`、`INVENTORY_TOKEN` 首次生成，再次部署沿用，不会轮换。`ADMIN_BOOTSTRAP_PASSWORD` 留空时生成随机值并写回 `server.env`。
- 所有新增开关的默认值与加参数前的行为一致，未填写时不改变旧行为。

> 上线后不要修改 `LOCAL_SECRET_KEY`，否则已加密的渠道凭证无法解开。

### 4.3 服务器部署参数（`deploy/server.env`）

改访问地址、域名、口令或推理后端时，先编辑 `deploy/server.env`，再执行 `sudo bash deploy/install.sh upgrade`（前端会重新构建，不要手工 `npm run build`，否则页面里的调用地址是本机地址）。

**入口与访问地址**

| 变量 | 作用 |
|------|------|
| `PUBLIC_HOST` | 访问用的 IP 或主机名，留空自动探测 |
| `PUBLIC_SCHEME` | `http` 或 `https`。脚本只监听 HTTP，用 https 时在更前面终结 TLS；split 形态须为 `https` |
| `EDGE_PORT` | 入口监听端口，默认 8088（split 下是公网入口） |
| `PUBLIC_PORT` | 浏览器看到的端口。留空：split + https 为 443、http 为 80；legacy 等于 `EDGE_PORT` |
| `CONSOLE_HOST` / `PORTAL_HOST` / `API_HOST` | `PORTAL_HOST` 与 `API_HOST` 都填则进入 split，此时 `CONSOLE_HOST` 必填且三者互不相同。split 下控制面按 Host 限制登录入口：门户域名只接受门户登录，控制台域名只接受控制台登录 |
| `EDGE_ALLOW` / `CONSOLE_ALLOW` / `CLUSTER_ALLOW` | 仅 split，必填。各监听允许的来源（逗号分隔的 IP 或 CIDR） |
| `EDGE_BIND` / `CONSOLE_BIND` / `CLUSTER_BIND` | 仅 split。绑定的内网 IPv4，留空取本机 IP，不允许 `0.0.0.0` |
| `CONSOLE_PORT` / `CLUSTER_PORT` | 仅 split，默认 8089 / 8090 |
| `EDGE_UPLOAD_MAX` / `EDGE_API_BODY_MAX` | 门户上传和调用接口请求体上限，默认 `20m` |
| `CP_ALLOWED_ORIGINS` | 浏览器跨域写请求允许的来源，留空用本次控制台和门户地址 |
| `VITE_IDLE_TIMEOUT_MIN` | 构建页面时写入的空闲超时（分钟），`0`（默认）不限时。刷新或新开页面仍会退出登录 |

**依赖口令与安全**

| 变量 | 作用 |
|------|------|
| `MYSQL_ROOT_PASSWORD` / `REDIS_PASSWORD` | 留空沿用 `local.env`，再没有则 MySQL 为 `token`、Redis 无口令。MySQL 口令只在数据卷首次初始化时生效；已有数据卷换口令须先在库内 `ALTER USER 'root'@'%'` 与 `'root'@'localhost'`，再改此项并 `upgrade`，否则「用真实账号登录」检查会停下。口令只许字母、数字和 `_ . ~ -` |
| `REDIS_FAIL_POLICY` | `allow`（默认）Redis 不可用时放行限流和来源检查；`deny` 拒绝调用 |
| `PSP_SANDBOX` | 默认 `false`，明确写 `true` 才开启（会立即标成已付），公网开放支付前必须为 `false` |
| `ADMIN_BOOTSTRAP_PASSWORD` | 只在库里没有用户时创建 `admin`，留空由脚本生成 |
| `INVENTORY_ALLOW_UNAUTH` | 默认 `false`，生产不要开 |

**库存与开通**

| 变量 | 取值（均为默认，保持改动前行为） |
|------|------|
| `INVENTORY_SOURCE` | `legacy`：存储和网络按商品手填库存售卖；`report`：按集群上报计算（没有持续上报时新单被拒绝） |
| `GPU_ALLOCATION` | `node`：有上报时按节点空闲卡计数，一份实例的卡在同一节点，从未上报仍用手填容量；`pool`：始终用手填容量 |
| `PROVISION_EXECUTOR` | `local`：只在算力进程记账，不创建 Pod；`agent`：GPU、存储、网络的开通和释放入队，由集群代理领取。脚本不安装代理，随仓库的 `cmd/agent` 只执行 `gpu.deploy` / `gpu.release` |
| `PROVISION_TASK_WAIT` | 仅 `agent`，留空为 15 分钟 |
| `PROVISION_SSE_INTERVAL` | 开通页推送间隔，留空 1 秒；`0` 或 `off` 关闭，页面改为 8 秒轮询 |

`INVENTORY_TOKEN` 是算力进程 `POST /v1/inventory` 的 Bearer，集群采集器（`cmd/collector`，配置见 `configs/collector.example.yaml`）须带同一把令牌，GPU 可售卡由这份上报决定。采集器跑在集群内，不要与开发用的 `cmd/invsim` 对同一 `cluster_ref` 同时运行。

**推理与网关可选开关**

| 变量 | 说明 |
|------|------|
| `INFERENCE_BACKEND_URL` | 推理地址（OpenAI 兼容）。两边都没配时仍是 `127.0.0.1:18080`，该地址需自行提供服务 |
| `INFERENCE_MODELS` / `AI_CHAT_MODEL` | 模型名，默认 `demo-gpu` |
| `LITELLM_BASE_URL` / `LITELLM_TIMEOUT_MS` | 内部协议转换地址（须含 `/v1`）与超时。留空则关闭，已有渠道继续直连 |
| `RESPONSE_CACHE` / `RESPONSE_CACHE_TTL` / `RESPONSE_CACHE_EPOCH` | 精确响应缓存。`off`（默认）不读写 Redis；`exact` 才启用，其他取值网关启动失败。TTL 默认 `10m`（1s–24h）；EPOCH 默认 `1`，加 1 并重启网关后旧条目失效。开启前核对 Redis 备份、落盘加密 |
| `FAILOVER_MAX_ATTEMPTS` / `FAILOVER_TOTAL_BUDGET` | 同一请求最多试几个渠道，默认 `1`（不切换），可取 `1`/`2`/`3`；大于 1 时才按优先级切换，且只切换拨号失败、超时、408、429、502、503、504、529 |
| `STICKY_ROUTE` / `STICKY_ROUTE_TTL` | `off`（默认）；`user` 按请求里的 `user` 字段粘滞同一渠道。TTL 默认 `10m` |
| `CHANNEL_KEY_ROTATION` | `off`（默认）；`on` 时同一渠道内附加密钥轮换，遇 429 或 401 换下一把 |
| `PORTAL_AGREEMENT_VERSION` | 空（默认）注册不要求勾选协议；填版本号后注册请求必须带 `agree=true`，并写入 `user_agreement` |
| `PORTAL_AGREEMENT_URL` | 协议正文地址，只用于注册页上的链接 |

### 4.4 核心运行参数（`configs/example.env`）

| 分组 | 关键变量 | 说明 |
|------|----------|------|
| 基础 | `MYSQL_DSN`、`LOCAL_SECRET_KEY`、`WEB_DIST` | 库名 `token_gw`。未设置 `MYSQL_DSN` 时内置 `127.0.0.1:3306`，本机 compose 用 3307，须按 `example.env` 填写。未设置 `LOCAL_SECRET_KEY` 时使用开发占位密钥，上线前更换 |
| 控制面 | `CP_HTTP_ADDR`、`SESSION_TTL`、`AUTH_PUBLIC_BASE` | `SESSION_TTL` 默认 12 小时，与前端空闲超时相互独立。HTTPS 时 `AUTH_PUBLIC_BASE` 为 `https://` 公网地址，会话 Cookie 才带 `Secure` |
| 网关 | `GW_HTTP_ADDR`、`SNAPSHOT_URL`、`SNAPSHOT_POLL`、`REDIS_ADDR`、`CP_INTERNAL_URL` | 只指向配置源，不写上游 URL。快照默认每 2 秒拉取 |
| 路由与限流 | `ROUTE_SELECTOR`、`BREAKER_*` | 选路策略与熔断阈值 |
| Kafka | `KAFKA_BROKERS`、`KAFKA_TOPIC`、`KAFKA_SETTLED_TOPIC` | 未设置时 broker 为 `127.0.0.1:9092` |
| 计费 | `HOLD_TTL`、`BILL_JOB_INTERVAL`、`GRACE_DAYS`、`PSP_*` | `PSP_NOTIFY_BASE` 必须是支付方能回调到的公网地址 |
| 推理与 AI | `AI_INTERNAL_KEY`、`OBJECT_STORE` | 对象存储默认本地目录 `data/objects`，可选 `minio` |
| 前端构建 | `VITE_GATEWAY_URL` | 构建期生效 |

### 4.5 上线前核对

| 事项 | 要求 |
|------|------|
| 密钥 | 更换 `LOCAL_SECRET_KEY`、`AI_INTERNAL_KEY`、`PSP_HMAC_SECRET`、`ADMIN_BOOTSTRAP_PASSWORD`（服务器上由脚本生成）；管理员登录后改掉初始密码 |
| 开关 | `PSP_SANDBOX=false`、`ALLOW_TEST_TOPUP=false`、`INVENTORY_ALLOW_UNAUTH=false` |
| 重复扣费 | 用量和账务有唯一键；消费失败会删掉 Redis 去重键以便重试，不要手工清理 |
| 计费任务 | 后台任务用 Redis 租约保证单实例，Redis 故障时这些任务停跑 |
| 支付回调 | 全 body 验签，`PSP_NOTIFY_BASE` 公网可达并打在门户（或控制台）域名上 |
| 数据 | 不要 `docker compose down -v` |

### 4.6 备份与恢复

每天备份并传到另一套存储，不与平台机同盘：

- MySQL 库 `token_gw`：全量加 binlog，目标恢复点不超过 15 分钟。
- `data/objects`（实名证件、知识库文件）：与数据库同一时刻备份，目标恢复点不超过 24 小时。
- `configs/local.env`：含 `LOCAL_SECRET_KEY`，丢失后已加密的渠道凭证无法解开；备份存储要加密。

对外开放前在隔离环境用备份恢复一次（拉起 MySQL 与对象目录，执行 `deploy/install.sh check`，用备份里的管理员登录，抽查一条订单和一份对象文件），之后每季度演练一次。

## 5. 使用文档

### 5.1 调用示例

租户开户后签发 API Key。接口地址为网关 `/v1`（本机 `http://127.0.0.1:8080`，服务器见 3.2 的入口地址）。`model` 填 `GET /v1/models` 返回的名称。

```bash
# 模型列表
curl http://127.0.0.1:8080/v1/models \
  -H "Authorization: Bearer sk-xxxxxxxx"

# 对话（非流式）
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer sk-xxxxxxxx" \
  -H "Content-Type: application/json" \
  -d '{"model":"model-name","messages":[{"role":"user","content":"你好"}]}'

# 对话（流式，SSE）
curl -N http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer sk-xxxxxxxx" \
  -H "Content-Type: application/json" \
  -d '{"model":"model-name","messages":[{"role":"user","content":"你好"}],"stream":true}'
```

OpenAI SDK：

```python
from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:8080/v1", api_key="sk-xxxxxxxx")
resp = client.chat.completions.create(
    model="model-name",
    messages=[{"role": "user", "content": "你好"}],
)
print(resp.choices[0].message.content)
```

流式响应每行以 `data: ` 开头，增量在 `choices[0].delta.content`，以 `data: [DONE]` 结束。更多示例见 `examples/`（Python / PowerShell），也可在门户「调用指南」页按语言生成。

### 5.2 对外接口

| 接口 | 鉴权 | 说明 |
|------|------|------|
| 网关 `/v1/chat/completions`、`/v1/completions`、`/v1/embeddings`、`/v1/images/generations`、`/v1/videos` | `Authorization: Bearer sk-...` | OpenAI 兼容。向量接口不接受 `stream`；`POST /v1/audio/speech` 固定返回 501 `SPEECH_ADAPTER_UNAVAILABLE` |
| 网关 `GET /v1/models` | 同上 | 返回当前 Key 可见的模型 |
| 网关 `/healthz`、`/readyz`、`/metrics` | 无 | 探活与指标。`/readyz` 在配置快照载入后才为 200 |
| 控制面 `/api/v1` | 会话 Cookie | 登录、租户与密钥、渠道路由、价格订单账单、算力与开通、知识库与智能体、告警审计。列表带 `page` 时分页，否则返回全量 |
| 控制面 `POST /api/v1/payments/callback/{psp}` | 全 body 验签 | 支付方回调，公网入口，重复通知幂等确认 |
| 控制面 `GET /api/v1/provisioning/events` | 会话 Cookie | 开通状态推送 |
| `/internal/v1` | 内部 | 配置快照、按哈希查 Key；**不对公网开放** |
| `/agent/v1` | Bearer | 集群代理领取任务、回写结果，契约见 [docs/cluster-agent.md](docs/cluster-agent.md) |
| 算力 `POST /v1/inventory` | `Bearer <INVENTORY_TOKEN>` | 集群采集器上报 GPU / 存储 / 网络库存 |
| 计费 `Freeze` / `Release` / `EnsureAccount` | 内部 | 契约见 `proto/billing/v1/billing.proto` |

### 5.3 计费规则

- 价格按模型和租户匹配，合同价优先于挂牌价；单价为元 / 1K tokens，金额为十进制定点数，保留 8 位小数。
- 请求前冻结预估费用（默认 2 分钟，心跳续期），完成后按实际用量结算；失败默认不收费。
- 后付费只在信用额度大于 0 时可在额度内透支；额度为 0 时与预付一样，余额不足就拒绝冻结。
- 逾期经过宽限期仍未付清会停用租户并使其 Key 失效，还清后自动恢复。

### 5.4 集群资源上报

平台不扫描集群，由集群内组件主动上报：

- `cmd/collector` 读取 Prometheus 中的 DCGM 与 Node / Pod，配置了 `vast` / `ufm` 时再查询这两处，`POST /v1/inventory` 上报。上报超过 1 分钟视为过期，采集间隔必须更短。
- `cmd/agent` 领取 `gpu.deploy` / `gpu.release`，在租户 Namespace 创建或删除 vLLM 的 Deployment 和 Service。
- `cmd/invsim`、`cmd/agentmock` 仅用于开发，同一 `cluster_ref` 上不要与采集器同时运行。示例：`go run ./cmd/invsim --config configs/invsim.example.yaml --once`。

### 5.5 常见问题

| 现象 | 处理 |
|------|------|
| 网关 `/readyz` 一直 503 | 快照未载入。确认控制面存活，且 `SNAPSHOT_URL` 指向控制面的 `/internal/v1/config/snapshot` |
| 计量进程起不来 | 先看 MySQL 是否连上；`KAFKA_BROKERS` 为 `off` 或空时进程会退出 |
| 有用量但余额没扣 | 沿链路查：网关是否写出用量、计量是否消费（含死信，在「管道」页 `/pipeline` 重放）、计费是否结算 |
| 支付回调没到或重复 | 核对 `PSP_NOTIFY_BASE` 和验签密钥；重复回调会幂等确认 |
| 管理员密码忘了 | 引导密码只在库里没有用户时生效。可由其他有用户管理权限的管理员重置；登录失败 5 次会锁定 15 分钟 |
| 集群里看不到 GPU | 需要采集器持续上报，或在控制台手工上报；存储和网络在改为 `INVENTORY_SOURCE=report` 前仍按手填库存售卖 |

同一次调用的 `X-Request-Id` 可在控制台「请求排查」页检索。更多设计细节见 [docs/系统架构与功能实现方式清单.md](docs/系统架构与功能实现方式清单.md)。

## 6. 目录结构

```text
token_system/
├── cmd/                      # 每个子目录是一个进程
│   ├── controlplane/         # 控制面 :8081
│   ├── gateway/              # API 网关 :8080
│   ├── metering/             # 计量 :8082
│   ├── billing/              # 计费 :8083
│   ├── compute/              # 算力 :8084
│   ├── aiplatform/           # AI 平台 :8085
│   ├── inference/            # 推理入口 :18090
│   ├── collector/            # 集群内采集：DCGM / Node / Pod，可选 VAST、UFM
│   ├── agent/                # 集群内 GPU 代理：创建或删除 vLLM
│   ├── invsim/               # 开发用库存模拟上报
│   └── agentmock/            # 开发用任务回写，不连接 Kubernetes
├── internal/                 # 业务包（仅本模块可引用）
│   ├── gateway/ auth/ tokenstore/ tokenhash/ admission/ safety/ routing/   # 网关、鉴权、限流、安全、路由
│   ├── usage/ metering/ billing/ commerce/ catalog/                        # 用量、计量、计费、商务、商品
│   ├── controlplane/ store/ snapshot/ appconf/ secret/ ha/                 # 控制面、持久层、快照、配置、密钥、租约
│   ├── compute/ inventory/ collector/ clustertask/ gpuwork/ agentrun/      # 算力、库存、采集、任务队列、GPU 代理
│   ├── inference/ ai/ notify/ observe/ objectstore/                        # 推理、AI 平台、通知、观测、对象存储
│   └── invsim/ agentmock/ testdb/ httperr/ redact/                         # 开发模拟、测试库、错误响应、脱敏
├── proto/billing/v1/         # 计费契约（HTTP）
├── web/                      # Vue 3 + Vite 前端：src/pages（控制台、门户、登录）、src/components
├── configs/                  # example.env（全量变量样例）、local.env（本机实际配置，含密钥，不入库）
├── deploy/                   # install.sh 一键部署、server.env.example、入口 Nginx 编排、入口配置检查
├── docs/                     # cluster-agent.md（/agent/v1 契约）、架构与方案文档
├── examples/                 # OpenAI 兼容调用示例
├── data/objects/             # 本地对象存储（KYC、知识库，需备份）
├── docker-compose.yml        # MySQL(3307) / Redis(6379) / Kafka(9092)，MinIO 可选
├── start-all.ps1             # Windows 开发一键启动
├── TEST-PENDING.md           # 本机无法验证、待运营环境测试的项
└── bin/                      # 编译产物与 Windows 错误日志
```

## 7. 贡献指南

仓库暂无独立的 `CONTRIBUTING.md`，提交前请遵守以下约定。

1. **以集群为目标。** 本机是开发端，设计和验收都以完整集群环境为准。本机缺环境（Kubernetes、UFM 等）时照常实现，并在 [TEST-PENDING.md](TEST-PENDING.md) 逐条写明未测功能、原因和运营环境验证步骤；不得写成已通过，也不得用本机记账等空实现替代集群路径。详见 [AGENTS.md](AGENTS.md)。
2. **新增配置项。** 同一次改动里：在 `deploy/install.sh` 的 `write_local_env` 用 `pick` 输出该键，同步写入 `deploy/server.env.example`、`configs/example.env` 和 [服务器部署.md](../服务器部署.md) 的可选设置。未填写时行为必须与加参数前一致。
3. **新增门户接口。** 同步 `deploy/install.sh` 里的门户路径白名单，并运行 `go test ./deploy/test/`。
4. **刷新即登出** 的行为不得增加绕开开关。
5. **提交前。** 运行 `go test ./...` 与 `go vet ./...`；前端在 `web/` 下运行 `npm run test` 与 `npm run build`。

## 8. 开源许可证

本仓库目前没有 `LICENSE` 文件，尚未选定开源许可证。在维护方明确授权之前，请不要将代码用于仓库使用范围之外的再分发。确定许可证后，请在仓库根目录添加 `LICENSE` 并更新本节。

第三方依赖遵循各自的许可证（见 `go.mod`、`web/package.json`）。

## 9. 联系与致谢

**联系。** 问题与建议请通过仓库 Issues 提交；运维与部署问题请联系平台维护团队。（联系人与邮箱待补充。）

**致谢。** 感谢以下开源项目：

- 后端：[Gin](https://github.com/gin-gonic/gin)、[go-sql-driver/mysql](https://github.com/go-sql-driver/mysql)、[go-redis](https://github.com/redis/go-redis)、[kafka-go](https://github.com/segmentio/kafka-go)
- 前端：[Vue 3](https://vuejs.org/)、[Vite](https://vitejs.dev/)
- 基础设施：MySQL、Redis、Apache Kafka、Nginx、Docker、Kubernetes
- 集群与推理：NVIDIA DCGM、Prometheus、vLLM、LiteLLM
