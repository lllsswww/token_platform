# token_system · 数据中心 Token 运营平台

面向大模型 API 经营的平台：鉴权网关、计量计费、租户与子账号、账单结算、限流风控，并带算力分配、OpenAI 兼容推理入口和 AI 平台（RAG / Agent）。后端 Go 1.22（Gin + MySQL + Redis + Kafka，进程间 HTTP），前端 Vue 3 + Vite。

库存来自集群内采集器上报，GPU 工作负载由集群内代理创建。把进程放进 Kubernetes 不会自动出现 GPU、网络或存储，平台也不保存 kubeconfig。

**怎么读**

- 要跑起来：第 3–5 节。装 Docker / Go / Node 的命令在 [服务器部署.md](../服务器部署.md)。
- 要改代码：第 2、6、7 节。环境变量的完整注释在 `configs/example.env`。

## 目录

- [1. 项目简介](#1-项目简介)
- [2. 目录结构](#2-目录结构)
- [3. 环境依赖](#3-环境依赖)
- [4. 部署](#4-部署)
- [5. 配置说明](#5-配置说明)
- [6. 架构](#6-架构)
- [7. 核心模块](#7-核心模块)
- [8. 接口与计费](#8-接口与计费)
- [9. 运维](#9-运维)

## 1. 项目简介

租户开户后签发 API Key（`sk-...`）。调用经网关鉴权并转发到模型上游，用量经 Kafka 异步计量，再冻结、结算、出账和对账。

同一套控制面有两个入口：管理控制台（渠道、路由、定价、审核、对账）和客户门户（选购、费用、资源、子账号）。页面刷新或新开标签会先退出登录，开发环境也一样，没有关闭开关。

## 2. 目录结构

`cmd/` 下每个子目录是一个进程，端口见 [6.1](#61-进程与端口)。`internal/` 是这些进程共用的包。

```text
token_system/
├── go.mod / go.sum                  # Go 模块与依赖
├── docker-compose.yml               # MySQL(3307) / Redis(6379) / Kafka(9092)，MinIO 可选
├── start-all.ps1                    # Windows 开发一键启动
├── configs/
│   ├── example.env                  # 环境变量样例（全量分组与注释）
│   └── local.env                    # 本机实际配置（含密钥，不入库）
├── deploy/                          # 服务器部署
│   ├── install.sh                   # Linux 一键部署：编译 + systemd + 健康自检
│   ├── server.env.example           # 对外地址、端口、管理员密码（复制为 server.env）
│   ├── docker-compose.edge.yml      # install.sh 使用的入口（host 网络）
│   ├── docker-compose.lb.yml        # 可选：多副本网关 + 按域名分流
│   └── nginx.conf                   # 仅给 docker-compose.lb.yml 使用
├── proto/billing/v1/billing.proto   # 计费契约：Freeze / Release / EnsureAccount（HTTP）
├── cmd/
│   ├── controlplane/                # 控制面 :8081
│   ├── gateway/                     # API 网关 :8080
│   ├── metering/                    # 计量 :8082
│   ├── billing/                     # 计费 :8083
│   ├── compute/                     # 算力 :8084
│   ├── inference/                   # 推理入口 :18090
│   ├── aiplatform/                  # AI 平台 :8085
│   ├── collector/                   # 集群内采集：DCGM / Node / Pod，可选 VAST、UFM
│   ├── agent/                       # 集群内 GPU 代理：创建或删除 vLLM
│   ├── invsim/                      # 开发用库存模拟上报
│   └── agentmock/                   # 开发用任务回写，不连接 Kubernetes
├── internal/                        # 业务包（仅本模块可引用）
│   ├── gateway/                     # 中间件链、鉴权、转发、配置加载
│   ├── auth/                        # 登录会话：密码 / OIDC / LDAP / 手机验证码
│   ├── tokenstore/                  # API Key 缓存与吊销
│   ├── tokenhash/                   # API Key 哈希与前缀脱敏
│   ├── admission/                   # 限流与配额
│   ├── safety/                      # 内容安全
│   ├── routing/                     # 上游选择、健康探测、熔断
│   ├── usage/                       # 用量事件与 Kafka 投递
│   ├── metering/                    # 用量校验、去重、聚合
│   ├── billing/                     # 钱包、定价、冻结与结算
│   ├── commerce/                    # 充值、订单、账单、发票、对账
│   ├── catalog/                     # 商品目录与开通交付
│   ├── store/                       # MySQL 持久层
│   ├── controlplane/                # 控制面 API
│   ├── compute/                     # 算力分配与空闲回收
│   ├── inventory/                   # 库存与资源选择
│   ├── invsim/                      # 库存模拟上报
│   ├── collector/                   # GPU 采集；VAST / UFM 可选
│   ├── clustertask/                 # 集群任务队列
│   ├── gpuwork/                     # 租户 Namespace 中的 vLLM
│   ├── agentrun/                    # 集群内 GPU 开通代理
│   ├── agentmock/                   # 模拟代理
│   ├── inference/                   # 推理入口
│   ├── ai/                          # RAG、Agent、知识库
│   ├── notify/                      # 站内通知
│   ├── observe/                     # 指标、追踪、告警、审计
│   ├── objectstore/                 # 本地目录或 S3
│   ├── appconf/                     # 环境变量与 env 文件加载
│   ├── secret/                      # 上游凭据加解密
│   ├── ha/                          # 后台任务租约，避免双跑
│   ├── httperr/                     # 统一 HTTP 错误响应
│   ├── redact/                      # 去掉租户响应中的集群名、节点名
│   └── testdb/                      # 集成测试用的独立库
├── docs/cluster-agent.md            # /agent/v1 契约
├── web/                             # Vue 3 + Vite
│   ├── src/pages/                   # 管理控制台、客户门户、登录
│   ├── src/components/              # 通用组件
│   ├── vite.config.js               # dev 代理：/api、/internal → :8081
│   └── dist/                        # 构建产物，由控制面托管
├── examples/                        # OpenAI 兼容调用示例
├── data/objects/                    # 本地对象存储（KYC、知识库，需备份）
└── bin/                             # 编译产物与 Windows 错误日志
```

## 3. 环境依赖

版本来自 `go.mod`、`docker-compose.yml`、`web/package.json`。仓库未写最小 CPU、内存或磁盘。

| 项 | 要求 | 用途 |
|----|------|------|
| 操作系统 | 服务器：Linux（`install.sh` 只在 Linux 上继续）。开发：Windows 或能跑 Docker 与 Go 的系统 | 跑进程 |
| Go | 1.22+。`install.sh` 编译时 `CGO_ENABLED=0` | 后端 |
| Node.js | 18+（构建页面）。前端为 Vite 6、Vue 3.5 | `web/` |
| Docker Compose v2 | 命令是 `docker compose` | MySQL、Redis、Kafka、入口 Nginx |
| MySQL 8.0 | 库 `token_gw`，utf8mb4，compose 中 root 密码 `token`，宿主端口 **3307** | 业务数据。控制面、计费、计量、算力、AI 平台连不上会退出 |
| Redis 7 | 宿主 **6379** | 限流、Key 缓存、会话、租约、快照通知。连不上时控制面会话退回本进程内存 |
| Kafka 3.8 | KRaft，宿主 **9092** | 用量事件。没配 `KAFKA_BROKERS` 时计量进程拒绝启动；网关可设 `KAFKA_BROKERS=off` 继续转发 |
| Nginx | 可选，镜像 `nginx:1.27-alpine` | 统一入口。本机 `go run` 不需要 |
| MinIO | 可选，compose 中默认注释 | 仅当 `OBJECT_STORE=minio`。默认 `fs`，目录 `data/objects` |
| 配置文件 | `configs/example.env` 复制为 `configs/local.env` | `MYSQL_DSN`、`LOCAL_SECRET_KEY` 为空时网关或控制面退出 |
| Kubernetes、DCGM/Prometheus、VAST、UFM | 跑在目标集群里，本机调试不需要 | 采集器读监控并可选查询 VAST/UFM；GPU 代理创建 vLLM。平台进程不保存 kubeconfig |

本机调试端口绑在 `127.0.0.1`：3307、6379、9092、8080–8085、18090、5173。

服务器对公网只放行 `deploy/server.env` 的 `EDGE_PORT`（默认 8088）。业务进程仍听本机。入口拒绝 `/internal/`。支付回调打控制面的 `/api/v1/payments/callback`，不要打到只转发网关的 API 域名。

## 4. 部署

服务器以 [服务器部署.md](../服务器部署.md) 为准（含 Docker、Go、Node 的安装）。下面是同一条路径的操作摘要。本机步骤只用于开发。命令的工作目录都是 `token_system`，除非写了 `web`。

### 4.1 Linux 服务器

目标系统 Ubuntu 22.04。先装好 Docker Engine 与 Compose 插件、Go 1.22+、Node.js 18+、`curl`、`openssl`，再放置代码（建议 `git clone`，不要把开发机的 `data/` 和 `configs/local.env` 拷上去）。

```bash
cd /opt/token-ops/token_system
sudo bash deploy/install.sh
```

脚本依次：按 `deploy/server.env.example` 生成 `deploy/server.env`（本机 IP 和随机管理员密码）、生成 `configs/local.env`（再次执行保留已有密钥）、启动 MySQL / Redis / Kafka、构建 `web/dist` 并编译服务、注册 systemd 单元 `token-*.service`、在 `EDGE_PORT` 启动 Nginx、检查健康和登录。结束时打印控制台地址和管理员密码，登录后马上修改。

```bash
sudo bash deploy/install.sh upgrade   # 重新编译并重启，保留数据库和密钥
sudo bash deploy/install.sh check     # 健康检查和登录验证
sudo bash deploy/install.sh stop       # 停止业务和容器，不删数据卷
```

没有域名时：

- 控制台 `http://<PUBLIC_HOST>:8088/login`
- 门户 `http://<PUBLIC_HOST>:8088/portal/login`
- 调用 `http://<PUBLIC_HOST>:8088/v1`

改地址、域名或模型前编辑 `deploy/server.env`，再执行同一条安装命令。字段见第 5 节和 `deploy/server.env.example`。

入口由脚本写成 `deploy/nginx.generated.conf`（`deploy/docker-compose.edge.yml`，host 网络）：`/v1`、`/healthz`、`/readyz`、`/metrics` 进网关，其余进控制面，`/internal/` 返回 404。填写 `API_HOST` 后，该域名整站进网关。

日志：`journalctl -u token-gateway -f`。单元名还有 `token-controlplane`、`token-billing`、`token-metering`、`token-compute`、`token-inference`、`token-aiplatform`。采集器和 GPU 代理不在这台机器的 systemd 里，它们跑在集群内。

不要执行 `docker compose down -v`，会删掉 MySQL 数据卷。

### 4.2 本机调试

确认 `go version`（1.22+）、`node -v`（18+）、`docker compose version`，并且 Docker 已在运行。

**Windows（PowerShell）**

```powershell
copy configs\example.env configs\local.env
cd web
npm install
cd ..
.\start-all.ps1
```

脚本拉起依赖容器，等到 3307、6379、9092 在听，再编译并启动 7 个后端和 `web` 的 `npm run dev`。端口被占用时加 `-Force`（不结束 Docker 占用的端口）。

预期出现 `Console: http://127.0.0.1:5173/login  (admin / admin123)`，以及 `OK   8081`。出现 `DOWN` 时看 `bin\<name>.err.log`。引导账号只在库里还没有用户时创建，密码是 `ADMIN_BOOTSTRAP_PASSWORD`。

**Linux / macOS**

每条 `go run` 占住当前终端，单独开一个终端，上一个进程的 `/healthz` 返回 200 再开下一个。

```bash
cp configs/example.env configs/local.env
docker compose up -d
```

下面每条单独一个终端，不要粘进同一个窗口：

```bash
go run ./cmd/controlplane
go run ./cmd/billing
go run ./cmd/metering
go run ./cmd/compute
go run ./cmd/inference
go run ./cmd/gateway
go run ./cmd/aiplatform
```

前端再开一个终端：`cd web && npm install && npm run dev`。预期控制面日志含 `listening on 127.0.0.1:8081`，Vite 打印 `http://127.0.0.1:5173/`。计量在 Kafka 未就绪时会退出。

**怎样算成功**

- 控制面 `http://127.0.0.1:8081/healthz` 含 `"ok":true`，`/readyz` 含 `"ready":true`。
- 网关 `http://127.0.0.1:8080/readyz` 在快照载入后含 `"ready":true`，未载入时是 503。
- 浏览器打开 `http://127.0.0.1:5173/login`，用 `admin` / `admin123` 进入控制台。客户门户是 `/portal/login`。

Windows 上用 `curl.exe`，避免 PowerShell 把 `curl` 换成 `Invoke-WebRequest`。全量测试：`go test ./...`。需要真实 MySQL 的测试加 `-tags live`。

要看上报的 GPU / 存储 / 网络，等算力进程听 8084 后另开终端：

```bash
go run ./cmd/invsim --config configs/invsim.example.yaml --once
```

### 4.3 多副本入口与登录

本机再挂一份按域名分流的入口（先按 4.2 起好 `127.0.0.1:8080`，可选第二份网关 `127.0.0.1:18088`）：

```bash
docker compose -f deploy/docker-compose.lb.yml up -d
```

容器 80 映射到宿主 8088，使用 `deploy/nginx.conf`，按 `server_name` 把 API 域名送进网关、把控制台和门户域名送进控制面。`install.sh` 不用这个文件。

控制面会话在 Redis 可用时多副本共享；Redis 连不上时退回进程内存，重启后登录失效。`GET /healthz` 的 `session_store` 为 `redis` 或 `memory`。多副本控制面要配置 Redis。

HTTPS 时把 `AUTH_PUBLIC_BASE` 设成 `https://` 公网地址，会话 Cookie 才会带 `Secure`。反向代理改写了 `Host` 时，把前端来源写入 `CP_ALLOWED_ORIGINS`，否则带 `Origin` 的写请求会 403。

空闲超时在构建前端时设置 `VITE_IDLE_TIMEOUT_MIN`（分钟，`0` 表示不限时）。它和 `SESSION_TTL`（默认 12 小时）相互独立：前者看多久没操作，后者到点后下一次请求返回 401。

## 5. 配置说明

进程里已经设置的环境变量优先。文件只读第一个能打开的：`TOKEN_ENV_FILE`，否则 `./.env`，否则 `configs/local.env`。三份文件不会叠在一起。

| 场景 | 改哪个文件 |
|------|------------|
| 本机调试 | 复制 `configs/example.env` 为 `configs/local.env` |
| Linux 服务器 | 编辑 `deploy/server.env`（样例 `deploy/server.env.example`）。脚本把它同步进 `configs/local.env` |

`MYSQL_DSN` 与 `LOCAL_SECRET_KEY` 为空时相关进程退出。上线前更换 `LOCAL_SECRET_KEY`、`AI_INTERNAL_KEY`、`PSP_HMAC_SECRET`、`ADMIN_BOOTSTRAP_PASSWORD`。上线后不要再改 `LOCAL_SECRET_KEY`，已加密的渠道凭证会解不开。服务器上这几项（以及 `INVENTORY_TOKEN`）由脚本生成，再次部署会保留。

| 分组 | 关键变量 | 说明 |
|------|----------|------|
| 基础 | `MYSQL_DSN`、`LOCAL_SECRET_KEY`、`WEB_DIST` | 库名 `token_gw`。密钥用于会话和上游凭据 |
| 控制面 | `CP_HTTP_ADDR`、`ADMIN_BOOTSTRAP_PASSWORD`、`SESSION_TTL`、`CP_ALLOWED_ORIGINS`、`AUTH_PUBLIC_BASE` | 引导密码只在库中无用户时创建 admin。`CP_ALLOWED_ORIGINS` 是跨域白名单 |
| 网关 | `GW_HTTP_ADDR`、`SNAPSHOT_URL`、`SNAPSHOT_POLL`、`REDIS_ADDR`、`CP_INTERNAL_URL`、`LITELLM_BASE_URL`、`RESPONSE_CACHE`、`RESPONSE_CACHE_TTL`、`RESPONSE_CACHE_EPOCH` | 只指向配置源，不写上游 URL。`LITELLM_BASE_URL` 为空时不启用内部协议转换。`RESPONSE_CACHE` 为空或 `off` 时不缓存响应；只有 `exact` 启用。TTL 默认 `10m`，epoch 默认 `1` |
| 限流与路由 | `REDIS_FAIL_POLICY`、`ROUTE_SELECTOR`、`BREAKER_*` | 默认 `allow`：Redis 故障时放行并告警；`deny` 为拒绝 |
| Kafka | `KAFKA_BROKERS`、`KAFKA_TOPIC`、`KAFKA_SETTLED_TOPIC` | 计量必填。`off` 表示网关不投递用量 |
| 计费 | `BILLING_HTTP_ADDR`、`HOLD_TTL`、`BILL_JOB_INTERVAL`、`PSP_*`、`GRACE_DAYS` | `PSP_NOTIFY_BASE` 必须是支付方能回调到的公网地址。`PSP_SANDBOX=true` 会立即标成已付，只用于联调 |
| 库存与开通 | `INVENTORY_TOKEN`、`INVENTORY_SOURCE`、`GPU_ALLOCATION`、`PROVISION_EXECUTOR` | 见下面几条。控制面、billing、compute 读同一份配置，取值要一致 |
| 推理与 AI | `INFERENCE_BACKEND_URL`、`INFERENCE_MODELS`、`AI_INTERNAL_KEY`、`OBJECT_STORE` | 后端须是 OpenAI 兼容地址。未配置时仍指向 `:18080`，该端口没有随平台启动的进程。对象存储默认本地目录 |
| 服务器入口 | `PUBLIC_HOST`、`PUBLIC_SCHEME`、`EDGE_PORT`、`CONSOLE_HOST`、`PORTAL_HOST`、`API_HOST` | 只在 `deploy/server.env`。脚本本身只监听 HTTP，HTTPS 在入口前终结 TLS |
| 前端构建 | `VITE_GATEWAY_URL`、`VITE_IDLE_TIMEOUT_MIN` | 构建期生效。空闲超时默认 0 |

库存和开通只记默认行为，细项以 `configs/example.env` 为准：

- `INVENTORY_SOURCE=legacy`：存储和网络按商品手填库存售卖。`report` 按集群上报计算；没有持续上报时新单会被拒绝。
- `GPU_ALLOCATION=node`：该池有上报时按节点空闲卡计数，一份实例的卡在同一节点；该池从未上报时仍用手填容量。`pool` 始终用手填容量。
- `PROVISION_EXECUTOR=local`：在本机分配，不连 Kubernetes。`agent` 把 GPU、存储、网络交给集群代理，默认等待 15 分钟；脚本不安装代理。
- `INVENTORY_ALLOW_UNAUTH` 生产保持 `false`。令牌为空时才可能放行匿名上报。

## 6. 架构

### 6.1 进程与端口

| 进程 | 默认地址 | 环境变量 | 职责 |
|------|----------|----------|------|
| Control Plane | `127.0.0.1:8081` | `CP_HTTP_ADDR` | `/api/v1`、登录、配置快照、观测；托管 `web/dist` |
| API Gateway | `127.0.0.1:8080` | `GW_HTTP_ADDR` | 鉴权转发；`/healthz`、`/readyz`、`/metrics` |
| Metering | `127.0.0.1:8082` | `METERING_HTTP_ADDR` | 消费 Kafka，清洗并聚合用量 |
| Billing | `127.0.0.1:8083` | `BILLING_HTTP_ADDR` | 冻结、结算、出账、对账 |
| Compute | `127.0.0.1:8084` | `COMPUTE_HTTP_ADDR` | GPU 分配与释放、时长计量 |
| AI Platform | `127.0.0.1:8085` | `AI_HTTP_ADDR` | RAG、Agent、知识库 |
| Inference | `127.0.0.1:18090` | `INFERENCE_HTTP_ADDR` | OpenAI 兼容推理入口，转发到 `INFERENCE_BACKEND_URL` |
| Nginx | `:8088` | `EDGE_PORT` | 可选统一入口 |
| 前端 dev | `127.0.0.1:5173` | — | Vite，`/api` 与 `/internal` 代理到控制面 |

### 6.2 请求链路

```text
客户端 ──(Bearer sk-...)──▶ Nginx :8088(可选) ──▶ Gateway :8080 ──▶ 模型上游
控制台/门户 ──▶ Control Plane :8081 ◀── 配置快照 / Token 查询 ── Gateway
用量 ──▶ Kafka ──▶ Metering :8082 ──▶ Billing :8083（扣费、出账、对账）
```

网关中间件顺序：`RequestID → Auth → RateLimit → Quota → Validate → ContentInput → Route → Freeze → ContentOutput → Forward`。

网关热路径不查 MySQL。控制面或计费短时不可用时，仍按已加载的快照转发。

### 6.3 配置快照

控制面从 MySQL 拼出路由、限流、配额、校验和安全规则，写入 Redis 并发布 `config:snapshot`。网关默认每 2 秒拉取，同时订阅该频道。快照未加载时 `/readyz` 返回 503。上游凭据加密下发，网关在内存中解密，不把明文落盘。

### 6.4 集群资源

平台不扫描本机或集群。一次上报描述一个 `cluster_ref` 下的 GPU、存储目标和网络目标，只在有人成功提交时写入。分配时超过 1 分钟的上报视为过期，所以采集间隔必须更短。

- 集群内 `cmd/collector` 读取 Prometheus 中的 DCGM 与 Node/Pod。配置了 `vast` / `ufm` 时再查询这两处；某一类失败就省略该类，不推空数组。示例配置只采集 GPU。
- `cmd/agent` 领取 `gpu.deploy` / `gpu.release`，在租户 Namespace 创建或删除 vLLM 的 Deployment 和 Service。默认执行器是 `local`，不跑这个进程就不会创建工作负载。
- 上报地址是算力进程的 `POST /v1/inventory`，请求头 `Authorization: Bearer <INVENTORY_TOKEN>`。控制台「资源库存」走登录会话，不使用这把令牌。
- `cmd/invsim` 和 `cmd/agentmock` 只用于开发。同一 `cluster_ref` 上，采集器和模拟器不要同时跑。契约见 `docs/cluster-agent.md`。

## 7. 核心模块

### 7.1 鉴权网关

`cmd/gateway`、`internal/gateway`、`internal/tokenstore`、`internal/auth`

API Key 只存 SHA-256，对外显示 12 位前缀。网关先查 Redis，未命中再向控制面核对是否吊销、冻结、过期，以及租户状态和 IP 限制。控制台登录是另一套会话（本地密码、OIDC、LDAP 或手机验证码），与 `sk-` 调用分开。

### 7.2 计量计费

`internal/usage`、`internal/metering`、`internal/billing`

网关在响应完成后把用量写入 Kafka。计量进程按请求去重并落库，再交给计费进程：有冻结额的结算实扣或退回，GPU 等资源按单价直接扣费。无法处理的事件进入死信，可在页面重放。

### 7.3 租户与子账号

`internal/store`、`internal/controlplane`

租户区分预付/后付和企业/个人，欠费后会进入宽限期直至停用。主账号可邀请、启用和停用子账号。平台账号不能代客充值或签发 Key；租户不能改渠道、价格和安全策略。

### 7.4 账单结算

`internal/commerce`、`internal/billing`

收款来自充值、订单、对公转账和支付回调。计费任务只对已关账期出账，并支持核销、红字调整和发票。逾期经过宽限期仍未付清会停用租户并使其 Key 失效；还清后自动恢复。预算超限可以拒绝请求，也可以只告警。

### 7.5 限流与风控

`internal/admission`、`internal/safety`

按全局、租户、Key、模型等范围限制调用频率、Token 量和并发。内容安全在转发前检查输入、转发后检查输出。另有 IP 黑名单、Key 黑名单和登录失败锁定。Redis 不可用时按 `REDIS_FAIL_POLICY` 放行或拒绝。

### 7.6 上游路由

`internal/routing`

对上游做健康探测和熔断，再按加权轮询、最少连接、最低延迟或成本选择通道。熔断状态经 Redis 在多实例间共享。

## 8. 接口与计费

### 8.1 对外接口

- 网关 `:8080` 的 `/v1/*`：OpenAI 兼容，`Authorization: Bearer sk-...`。另有 `/healthz`、`/readyz`、`/metrics`。
- 控制面 `:8081` 的 `/api/v1`：会话 Cookie。覆盖登录、租户与密钥、渠道路由、价格订单账单、算力与开通、知识库与智能体、告警审计。列表多数在不带 `page` 时返回全量，带 `page` 时分页。
- `/internal/v1`：配置快照和按哈希查 Key，不对公网开放。支付回调 `POST /api/v1/payments/callback/{psp}` 是给支付方的公网入口。
- 计费进程提供 `Freeze`、`Release`、`EnsureAccount`（契约见 `proto/billing/v1/billing.proto`）。实扣由计费进程自己的 Worker 完成。
- `/agent/v1`：集群代理用 Bearer 领取任务并回写。默认 `PROVISION_EXECUTOR=local` 时订单不进这个队列。见 `docs/cluster-agent.md`。

开通页通过 `GET /api/v1/provisioning/events` 接收状态推送。关闭推送后，页面改用约 8 秒轮询。

### 8.2 计费规则

- 价格按模型和租户匹配，合同价优先于挂牌价。
- 单价是元 / 1K tokens。可分别给输入、输出以及缓存、推理、工具调用计价；没配细项时按输入价和输出价计算。
- 金额用十进制定点数，保留 8 位小数。实扣会乘汇率。
- 请求前冻结预估费用（默认 2 分钟，心跳续期）；完成后按实际用量结算。失败默认不收费，也可只收输入。
- 后付费可在信用额度内透支。预付费不可以。

## 9. 运维

### 9.1 健康、日志与告警

`/healthz` 表示进程存活。`/readyz`：网关表示快照已加载，控制面表示 MySQL 可连通。日志走 stdout：服务器用 `journalctl -u token-*`，本机脚本落在 `bin\*.err.log`。同一次调用的 `X-Request-Id` 可在「请求排查」页检索。

告警页包含配额接近用尽、对账不符、Kafka 积压、熔断和 Redis 故障，以及开通卡住、GPU 池接近占满、库存上报过期、待审核实名。租户会话看不到资源侧告警。Kafka 未配置时不算故障。

### 9.2 上线前核对

| 事项 | 怎么处理 |
|------|----------|
| 重复扣费 | 用量和账务有唯一键。消费失败会删掉 Redis 去重键以便重试，不要手工清理这些键 |
| 计费任务双跑 | 后台任务用 Redis 租约保证单实例。Redis 故障时这些任务停跑 |
| 支付回调 | 全 body 验签，重复通知按幂等确认。`PSP_NOTIFY_BASE` 必须公网可达，并打在控制台或门户域名上 |
| 对账差异 | 金额、Token 或资金不符会开对账工单。处理完账务后重新对账才能关单 |
| 密钥 | 更换第 5 节列出的四项。`ALLOW_TEST_TOPUP` 保持 false，生产不要开沙箱支付 |
| 数据 | 不要 `docker compose down -v`。把 `data/objects` 纳入备份 |

依赖故障时的默认行为：Redis 限流失败则放行并告警，Kafka 投递失败不改变这次调用对客户端的成功结果，网关热路径不查库。观测或计费重启不影响已在转发的流量。

### 9.3 常见问题

**网关 `/readyz` 一直是 503。** 快照还没载入。确认控制面存活，且 `SNAPSHOT_URL` 指向控制面的 `/internal/v1/config/snapshot`。

**计量进程起不来。** `KAFKA_BROKERS` 必填。先确认 9092 已就绪。

**有用量但余额没扣。** 沿链路看：网关是否写出用量、计量是否消费（含死信）、计费是否结算。死信可在「计量记录」页重放。

**支付回调没到，或重复收到。** 核对 `PSP_NOTIFY_BASE` 和验签密钥。重复回调会幂等确认；结算失败的订单由定时任务向支付方查单。

**管理员密码忘了。** 引导密码只在库里没有用户时生效。可由其他具备用户管理权限的管理员重置。登录失败 5 次会在 15 分钟内临时锁定。

**部署进集群后看不到 GPU。** 需要采集器持续 `POST /v1/inventory`，或在控制台手工上报。存储和网络在改为 `INVENTORY_SOURCE=report` 之前仍按商品手填库存售卖。见 [6.4](#64-集群资源)。
