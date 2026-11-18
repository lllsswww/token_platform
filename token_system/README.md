# token_system · 数据中心 Token 运营平台

面向大模型 API 经营的一体化平台：**鉴权网关、计量计费、租户与子账号、账单结算、限流风控**，附带算力分配（GPU Allocate/Release）、OpenAI 兼容推理入口与 AI 平台（RAG/Agent）。后端 Go 1.22（`go.mod`；Gin + MySQL + Redis + Kafka，进程间 HTTP，仓库依赖里没有 gRPC），前端 Vue 3 + Vite。把进程放进 Kubernetes 集群**不会**自动发现 GPU、网络或存储，见 [3.4](#34-集群资源发现)。

## 目录

- [1. 项目简介](#1-项目简介)
- [2. 项目目录结构](#2-项目目录结构)
- [3. 整体架构](#3-整体架构)
  - [3.1 进程与端口](#31-进程与端口)
  - [3.2 请求与数据链路](#32-请求与数据链路)
  - [3.3 配置快照下发](#33-配置快照下发)
  - [3.4 集群资源发现](#34-集群资源发现)
- [4. 核心模块](#4-核心模块)
  - [4.1 鉴权网关](#41-鉴权网关)
  - [4.2 计量计费](#42-计量计费)
  - [4.3 租户与子账号](#43-租户与子账号)
  - [4.4 账单结算](#44-账单结算)
  - [4.5 限流与风控](#45-限流与风控)
  - [4.6 上游路由选择](#46-上游路由选择)
- [5. 环境依赖](#5-环境依赖)
- [6. 部署](#6-部署)
  - [6.1 本地调试](#61-本地调试)
  - [6.2 Linux 服务器一键部署（Ubuntu/systemd）](#62-linux-服务器一键部署ubuntusystemd)
  - [6.3 Windows 一键启动](#63-windows-一键启动)
  - [6.4 网关多副本与统一入口](#64-网关多副本与统一入口)
- [7. 配置说明](#7-配置说明)
- [8. 接口简述](#8-接口简述)
- [9. 计费规则](#9-计费规则)
- [10. 健康检查、日志与告警](#10-健康检查日志与告警)
- [11. 重要风险点（必读）](#11-重要风险点必读)
- [12. 常见问题 FAQ](#12-常见问题-faq)

## 1. 项目简介

- 平台闭环：租户开户 → 签发 API Key（`sk-...`）→ 网关鉴权并转发模型上游 → 用量经 Kafka 异步计量 → 计费冻结/结算 → 出账、收款、对账。
- 两类门户，同一控制面：管理控制台（运营：渠道、路由、定价、审核、对账）与客户门户（租户：选购、费用、资源、子账号）。
- 站内通知在 `internal/notify`（含开通强制释放通知）。邮件是否作为独立产品能力交付：{{待确认：邮件中心范围}}。多地域容灾：{{待确认：是否支持}}。

## 2. 项目目录结构

`cmd/` 下每个子目录对应一个可运行进程（见 [3.1 进程与端口](#31-进程与端口)）。`internal/` 是这些进程共用的包；第 4 节只展开其中一组，其余包的职责写在下面的目录树里。

```text
token_system/
├── go.mod / go.sum                  # Go 模块定义与依赖清单（Gin/Redis/Kafka/decimal）
├── .gitignore                       # Git 忽略规则（bin/、data/、local.env 等不入库）
├── controlplane.exe                 # 本地编译产物（Windows 二进制，勿提交）
├── docker-compose.yml               # 依赖编排：MySQL(3307) / Redis(6379) / Kafka(9092)，MinIO 可选
├── start-all.ps1                    # Windows 一键启动（依赖容器 + 8 个后端 + 前端 dev）
├── configs/
│   ├── example.env                  # 环境变量样例：全量配置分组、默认值与注释
│   └── local.env                    # 本地实际配置（自动加载，含密钥，不入库）
├── deploy/                          # 服务器部署
│   ├── install.sh                   # Linux/Ubuntu 一键部署：编译 + systemd + 健康自检
│   ├── server.env.example           # 对外地址/端口/管理员密码样例（复制为 server.env）
│   ├── docker-compose.lb.yml        # 多副本网关 + Nginx 统一入口（按域名分流）
│   ├── docker-compose.edge.yml      # install.sh 使用的入口容器编排（host 网络）
│   └── nginx.conf                   # deploy/docker-compose.lb.yml 挂载的入口；按 server_name 分流，不是按路径 /v1 分流
├── proto/
│   └── billing/v1/billing.proto     # 计费域 RPC 契约：Freeze / Release / EnsureAccount
├── cmd/                             # 进程入口（每个子目录一个 main.go）
│   ├── controlplane/                # 控制面 :8081：管理 API、门户、配置快照、观测
│   ├── gateway/                     # API 网关 :8080：中间件链 + OpenAI 兼容转发
│   ├── metering/                    # 计量 :8082：Kafka 用量消费、清洗、聚合
│   ├── billing/                     # 计费 :8083：冻结/结算/出账/对账 Worker
│   ├── compute/                     # 算力 :8084：GPU Allocate/Release、时长计量
│   ├── inference/                   # 推理入口 :18090：OpenAI 兼容 GPU 服务
│   ├── aiplatform/                  # AI 平台 :8085：RAG / Agent / 知识库
│   ├── invsim/                      # 库存上报模拟器：读 YAML，周期向算力 :8084 推送 GPU/存储/网络库存
│   ├── agentmock/                   # 集群任务模拟代理：向控制面领取一条任务并回写结果，不连接 Kubernetes
│   └── fakeupstream/                # 开发假模型 :18080：OpenAI 兼容联调后端
├── internal/                        # 业务实现包（仅本模块可引用）
│   ├── gateway/                     # 网关：中间件链、鉴权、转发、校验、内容安全闸、配置加载
│   ├── auth/                        # 登录会话：本地密码 / OIDC SSO / LDAP / 手机验证码
│   ├── tokenstore/                  # API Key 缓存与吊销失效（Redis + 回源控制面）
│   ├── tokenhash/                   # API Key SHA-256 哈希与 12 位前缀脱敏
│   ├── admission/                   # 限流与配额：固定/滑动/令牌桶（Redis Lua）、告警
│   ├── safety/                      # 内容安全：敏感词 AC 自动机、正则、模型复核
│   ├── routing/                     # 上游路由：健康探测、熔断、EWMA、四种选择器
│   ├── usage/                       # 用量事件组装、解析、Kafka 投递
│   ├── metering/                    # 计量：用量校验、request_id 去重、聚合
│   ├── billing/                     # 计费域：钱包、定价、冻结 sweeper、预算、信用
│   ├── commerce/                    # 商务域：充值/订单/账单/发票/支付/欠费/对账
│   ├── catalog/                     # 商品目录：SKU、组合、价格发布、开通交付
│   ├── store/                       # MySQL 持久层（租户/密钥/IAM/用量/账单/黑名单等）
│   ├── controlplane/                # 控制面 API 实现（/api/v1、/internal/v1、支付回调）
│   ├── compute/                     # 算力分配、实例上报、空闲回收
│   ├── inventory/                   # 算力库存与资源选择
│   ├── invsim/                      # 库存上报模拟器的配置解析、报文构造与推送
│   ├── clustertask/                 # 集群任务队列（内存与 MySQL）：领取、回写、超时、重复领取
│   ├── agentmock/                   # 模拟代理的领取与回写循环
│   ├── inference/                   # 推理入口服务实现
│   ├── ai/                          # AI 平台：RAG、Agent、知识库、试炼场
│   ├── notify/                      # 站内通知、订阅投递、飞书 webhook
│   ├── observe/                     # 可观测：metrics、trace、告警、访问日志、快照通知
│   ├── objectstore/                 # 对象存储适配：本地 fs / S3(MinIO)
│   ├── appconf/                     # 配置加载：进程环境变量优先，再读第一个能打开的 env 文件
│   ├── secret/                      # 上游凭据 AES 加解密（快照下发不落盘明文）
│   ├── ha/                          # 多实例 Redis 租约：后台任务防双跑
│   ├── httperr/                     # 统一 HTTP 错误码响应
│   ├── redact/                      # 按会话去掉租户响应里的集群名、节点名
│   └── testdb/                      # 带 -tags live 的测试：每个用例单独建库
├── docs/
│   └── cluster-agent.md             # /agent/v1 契约；模拟代理不连接 Kubernetes
├── web/                             # 前端（Vue 3 + Vite）
│   ├── src/pages/                   # 页面：管理控制台、客户门户、登录
│   ├── src/components/              # 通用组件（图表、能力码守卫等）
│   ├── vite.config.js               # dev 代理：/api、/internal → 控制面 :8081
│   └── dist/                        # 构建产物（部署时生成，控制面托管）
├── examples/                        # 调用示例：OpenAI 兼容接口的 Python / PowerShell 脚本
├── data/objects/                    # 本地对象存储根目录（KYC 附件、知识库文件，需备份）
└── bin/                             # 构建产物：服务二进制、运行时 Dockerfile、Windows 错误日志
```

## 3. 整体架构

### 3.1 进程与端口

| 进程 | 默认地址 | 环境变量 | 职责 |
|------|----------|----------|------|
| Control Plane | `127.0.0.1:8081` | `CP_HTTP_ADDR` | 管理控制台 + 客户门户同一套 `/api/v1`；登录、能力码、配置快照、健康/追踪/告警/审计；托管 `web/dist` |
| API Gateway | `127.0.0.1:8080` | `GW_HTTP_ADDR` | 无状态转发；`/healthz`、`/readyz`、`/metrics` |
| Metering | `127.0.0.1:8082` | `METERING_HTTP_ADDR` | 用量清洗（主体为 Kafka 消费循环，HTTP 仅健康与内部上报） |
| Billing | `127.0.0.1:8083` | `BILLING_HTTP_ADDR` | 资金域：Freeze/Release RPC、Charge、sweeper、出账、对账 |
| Compute | `127.0.0.1:8084` | `COMPUTE_HTTP_ADDR` | GPU 资源池 Allocate/Release、实例级时长计量 |
| AI Platform | `127.0.0.1:8085` | `AI_HTTP_ADDR` | RAG / Agent / 知识库 |
| Inference | `127.0.0.1:18090` | `INFERENCE_HTTP_ADDR` | OpenAI 兼容 GPU 推理入口 |
| fakeupstream | `127.0.0.1:18080` | `FAKE_UPSTREAM_ADDR` | 开发用假模型后端 |
| Nginx 入口（可选） | `:8088` | `EDGE_PORT` | 无域名时统一入口；`/v1` 进网关，其余进控制面；无会话粘滞 |
| 前端 dev | `127.0.0.1:5173` | — | Vite dev server，`/api`、`/internal` 代理到控制面 |

### 3.2 请求与数据链路

```text
客户端 ──(Bearer sk-...)──▶ Nginx :8088(可选) ──▶ Gateway :8080 ──中间件链──▶ 模型上游
                                   │                                  │
控制台/门户 ──▶ Control Plane :8081 ◀── 配置快照/Token 查询 ───────────┘
                                   │
                   usage-event → Kafka → Metering :8082 → usage-settled → Billing :8083（扣费/出账/对账）
```

网关中间件链（`internal/gateway/engine.go`）：

```text
RequestID → Auth → RateLimit → Quota → Validate → ContentInput → Route → Freeze → ContentOutput → Forward
```

观测链路故障不影响转发：网关热路径不查 MySQL，控制面/计费不可用时仍按快照转发。

### 3.3 配置快照下发

控制面从 MySQL 拼装路由/限流/配额/校验/安全规则生成快照，版本号取各配置表 `MAX(updated_at)` 毫秒 + 行数；写入 Redis 键并 `PUBLISH config:snapshot`。网关默认 2s 短轮询（`SNAPSHOT_POLL`）+ 订阅频道触发加载，`/readyz` 在快照加载完成前返回 503；上游凭据以 AES 加密下发、网关本地解密使用，不落盘明文。

### 3.4 集群资源发现

平台**不会**扫描所在机器或 Kubernetes 集群。没有定时探测，也不查询 device plugin、VAST 或 UFM。`cmd/agentmock` 只向 `/agent/v1` 领任务并回写假结果，不读取节点资源。订单开通仍是控制面里的同步调用，不会因为进程部署在集群里就创建 Pod 或 PVC。

**发现什么。** 一次上报描述一个 `cluster_ref` 下的三类对象：GPU 卡（节点、型号、idle/allocated/unhealthy/draining）、存储目标（容量、协议、网络）、网络目标（fabric、带宽、是否健康）。空库首次启动时，`SeedCompute` 会插入算力池 `local-gpu`（集群 `local`、型号 `sim-A100`、容量 4）。这是种子数据，不是发现结果。

**何时发现。** 只在有人成功 POST 一份库存报文时写入。服务端为这次写入打时间。分配时把超过 `inventory.DefaultMaxAge`（1 分钟）的上报当作过期。平台自己没有采集周期。`cmd/invsim` 的默认推送间隔是配置里的 `interval`（示例 15s），并且必须短于 1 分钟，否则一推上来就是过期数据。某集群从未有过上报行时，资源告警不会因为「没上报」而响；已有上报超过 `INVENTORY_STALE_ALERT`（默认 2 分钟）没更新才会告警。

**主路径：采集器注册上报。** 算力进程 `POST` 或 `GET /v1/inventory`（`COMPUTE_HTTP_ADDR`，默认 `127.0.0.1:8084`）。请求头 `Authorization: Bearer <INVENTORY_TOKEN>`。令牌在算力进程的环境或 `configs/local.env`。没配置令牌时拒绝全部请求（401，`INVENTORY_UNAUTHORIZED`）。只有令牌为空且显式 `INVENTORY_ALLOW_UNAUTH=true` 才放行匿名，生产必须保持关闭。报文里某一类为 JSON `null` 表示这次没采集到，平台保留该类已有数据；采集器不要用 `[]` 表示失败。开发期用模拟器代替真实采集器（工作目录 `token_system`）：

```bash
go run ./cmd/invsim --config configs/invsim.example.yaml --once
```

预期：日志 `invsim: pushed once to http://127.0.0.1:8084/v1/inventory`。算力进程必须已经在听 8084，且模拟器带的令牌与算力进程的 `INVENTORY_TOKEN` 相同（`appconf` 会从 `configs/local.env` 读取，也可用 `--token`）。

**备选路径：控制台手工上报。** `POST /api/v1/compute/inventory`，要登录会话和能力码 `compute.pool.write`，且是平台账号。不使用 `INVENTORY_TOKEN`。页面在「资源库存」。

**配置在哪。**

| 变量 | 谁读取 | 作用 |
|------|--------|------|
| `INVENTORY_TOKEN` | 算力进程；`cmd/invsim` 的 `--token` 默认值 | `/v1/inventory` 的 bearer |
| `INVENTORY_ALLOW_UNAUTH` | 算力进程 | 默认 false。仅当令牌为空时，true 才允许匿名 |
| `INVENTORY_SOURCE` | 控制面、billing，必须相同 | `legacy`（默认）：存储/网络按商品 `spec.stock`。`report`：按上报算可售份数 |
| `GPU_ALLOCATION` | 控制面、billing、compute，必须相同 | `pool`（默认）：GPU 按算力池手填 `capacity`。`node`：该池所在集群+型号有上报时按节点空闲卡计数 |
| `INVENTORY_STALE_ALERT` | 控制面 | 已有上报多久没更新就告警，默认 2m |

示例采集文件是 `configs/invsim.example.yaml`（`cluster_ref: local`，型号 `sim-A100`，与种子池一致）。

**失败时怎样。**

- 令牌缺失或错误：`/v1/inventory` 返回 401，库不变。
- 某类这次是 `null`：保留该类上次的数据。
- 上报超过 1 分钟：不当作售罄。`INVENTORY_SOURCE=report` 时下单得到 `INVENTORY_STALE` 或 `INVENTORY_UNREPORTED`（从未匹配到目标）。`GPU_ALLOCATION=node` 时过期节点不可售；该池没有任何上报时仍按手填 `capacity`。
- 两个开关都保持默认（`legacy` + `pool`）：没有上报也能按手填库存和池容量售卖。有上报也不会改存储/网络的 `spec.stock`。
- 任一开关离开默认值后，下单会做联合集群检查；没有同时满足的集群时返回 `NO_JOINT_CLUSTER`。

集群规模上限、真实采集器的推送周期：{{待确认：集群数量与采集周期}}。

## 4. 核心模块

### 4.1 鉴权网关

`cmd/gateway`、`internal/gateway`、`internal/tokenstore`、`internal/auth`

- API Key 以 SHA-256 哈希存储（`internal/tokenhash`），数据库不存明文，对外仅展示 12 位前缀；鉴权依次校验：token 黑名单 → 吊销/冻结/过期/轮换 → 租户状态 → 全局 IP 黑名单 → Key 级 CIDR 白名单。
- `internal/tokenstore`：Redis 缓存（`token:`、`token:revoked:`、`token:blacklist:` 前缀，TTL 默认 24h），未命中回源控制面 `/internal/v1/tokens/by-hash/`；吊销/冻结由控制面写库后主动失效缓存。
- 内部链路用 `X-Internal-Key` 直通（`AI_INTERNAL_KEY`），不走 sk- 校验。
- 控制台/门户会话：统一 session（Redis 或内存，默认 12h，httpOnly Cookie），密码 bcrypt；支持 OIDC SSO（含 state 防 CSRF）、LDAP bind、手机验证码登录。

### 4.2 计量计费

`internal/usage`、`internal/metering`、`internal/billing`

- 链路：网关响应完成后组装用量事件（解析 JSON/SSE usage，含缓存/推理 token）→ Kafka `usage-event`（按 tenant_id 分区）→ Metering 校验、按 `request_id` 唯一键去重、聚合落 `usage_event`/`usage_record`，坏事件进 `usage-event-dlt` → `usage-settled` → Billing Worker 结算。
- 结算按失败计费策略执行：`Charge`（实扣+解冻）或 `Release`（退冻结）；无冻结额度的 GPU 资源量按 SKU 单价 `DirectCharge`。

### 4.3 租户与子账号

`internal/store/tenant.go`、`invite.go`、`internal/controlplane/members.go`

- 租户模型：状态 `active / grace_period / suspended`；计费模式 `prepaid / postpay`；类型 `enterprise / personal`；KYC 状态；失败计费策略 `waive / input_only`；出账周期（月/周/季/年/日）与计量窗口（小时/分钟）、结算币种。
- 子账号：`tenant_admin` 主账号可创建子账号、按手机号邀请成员（接受/拒绝/撤销）、启用/停用成员（停用同步失效其 API Key 缓存）、企业邮箱域名绑定与验证；关键操作写 `admin_audit` 审计。
- 越权约束：平台账号不能代客充值/下单/签发 Key；租户账号不能改渠道、价格、配额与内容安全策略。

### 4.4 账单结算

`internal/commerce`、`internal/billing`

- 收款：充值（recharge）、订单（order）、对公转账、支付回调；沙箱支付（`PSP_SANDBOX`）立即标记已付，仅供联调。
- 出账：Billing Job 定时（`BILL_JOB_INTERVAL`）仅对已关账期出账；账单支持收款、核销、调整（红字累计不超账单额，退款先现金钱包后赠品钱包）、发票申请与开具。
- 欠费：逾期 → `overdue` → 宽限期 `grace_period`（`GRACE_DAYS`）→ 仍逾期 `suspended` 并踢令牌；还款/红字清零自动恢复。
- 预算与信用：`spend_budget`（租户/令牌/成员、月度）超限 `deny` 直接 402 拒绝、`warn` 仅告警；postpay 按 `credit_limit` 允许透支，prepaid 不可。

### 4.5 限流与风控

`internal/admission`、`internal/safety`、`internal/controlplane/blacklist.go`、`ip_blacklist.go`、`login_limit.go`

- 限流：Redis Lua 实现固定窗口/滑动窗口/令牌桶三算法，按规则逐条执行 `rpm / tpm / concurrency / qps`，作用域支持 global/tenant/token/model 等；动作 `deny / queue / degrade`（超额可降级到备用模型）；配额用量 80%/90% 推送告警。
- Redis 故障按 `REDIS_FAIL_POLICY` 兜底：`allow` 放行告警 / `deny` 拒绝。
- 内容安全：敏感词 AC 自动机 + 正则词表（动作 `block / replace / alert`），`model_review` 规则回调上游模型复核；网关在 Validate 后查输入、Freeze 后查输出（SSE 流式可截断/改写），命中记录可查。
- 风控：IP 黑名单（MySQL + 网关每 5s 拉取 CIDR 匹配）、token 黑名单、登录失败 5 次/15 分钟锁定。

### 4.6 上游路由选择

`internal/routing`

健康探测 + 熔断（状态经 Redis 多实例共享）、EWMA 延迟平滑；选择器：`weighted_rr / least_conn / lowest_latency / cost`，`least_conn` 通过预占并发槽实现。熔断参数见 `BREAKER_*` 配置。

## 5. 环境依赖

下列版本都来自仓库里的 `go.mod`、`docker-compose.yml`、`web/package.json` 与 `web/package-lock.json`。仓库没有写最小 CPU、内存或磁盘。{{待确认：最小资源规格}}

| 项 | 必需 / 可选 | 要求 | 用途 |
|----|-------------|------|------|
| 操作系统 | 必需 | `deploy/install.sh` 只在 `uname` 为 Linux 时继续。本机调试可以用 Windows（`start-all.ps1`）或能跑 Docker 与 Go 的环境。非 amd64 是否在生产验证过：{{待确认：非 amd64}} | 跑进程 |
| Go | 必需 | `go.mod` 为 `go 1.22`。`install.sh` 编译时 `CGO_ENABLED=0` | 后端 |
| Node.js | 必需（要开页面时） | `web/package-lock.json` 中 eslint 的 engines 为 `^18.18.0 \|\| ^20.9.0 \|\| >=21.1.0`。仓库没有 `.nvmrc` | `web/` 的 Vite 6、Vue `^3.5.13` |
| Docker Engine + Compose v2 插件 | 必需 | 命令是 `docker compose`，不是 `docker-compose` | MySQL、Redis、Kafka；Linux 入口 Nginx |
| MySQL | 必需 | compose 镜像 `mysql:8.0`，库 `token_gw`，utf8mb4，root 密码 `token`，宿主端口 **3307** | 全部业务数据。控制面、计费、计量、算力、AI 平台连不上就退出 |
| Redis | 必需（随 compose 起；进程可降级） | 镜像 `redis:7-alpine`，宿主 **6379** | 限流、token 缓存、会话、租约、trace、快照通知。连不上时控制面会话退回进程内存，网关按 `REDIS_FAIL_POLICY` 处理 |
| Kafka | 必需（要起计量时） | 镜像 `apache/kafka:3.8.1`，KRaft，宿主 **9092**，`KAFKA_AUTO_CREATE_TOPICS_ENABLE=true` | 用量事件。`KAFKA_BROKERS` 为空时计量进程拒绝启动；网关可以 `KAFKA_BROKERS=off` 继续转发 |
| Nginx | 可选 | `nginx:1.27-alpine` | 统一入口。本地 `go run` 不需要 |
| MinIO | 可选 | compose 里整段被注释 | 仅 `OBJECT_STORE=minio`。默认 `OBJECT_STORE=fs`，目录 `data/objects` |
| 事先准备的凭证 | 必需 | 把 `configs/example.env` 复制为 `configs/local.env`。其中 `MYSQL_DSN`、`LOCAL_SECRET_KEY` 为空时网关或控制面会退出。样例里的开发值可以直接起本地环境；生产必须更换 `LOCAL_SECRET_KEY`、`AI_INTERNAL_KEY`、`PSP_HMAC_SECRET`、`ADMIN_BOOTSTRAP_PASSWORD` | 见第 7 节 |
| Kubernetes、VAST、UFM、NVIDIA 驱动 | 不需要 | 当前代码不连接这些系统 | 库存靠上报，见 3.4 |

**本机调试要能访问的端口**（默认绑在 `127.0.0.1`，不必对公网开放）：3307、6379、9092、8080、8081、8082、8083、8084、8085、18080、18090、5173。

**Linux 一键部署对公网开放的端口**：`deploy/server.env` 的 `EDGE_PORT`（默认 8088）。业务进程仍听 127.0.0.1。生成的入口拒绝 `/internal/`。支付回调必须打到控制面域名上的 `/api/v1/payments/callback`，不要挂到只转发网关的 API 域名。

## 6. 部署

下面 6.1 是从零到能登录的最短路径。6.2、6.3 是同一套进程的打包入口。每条命令的工作目录都是 `token_system`，除非单独写了 `web`。

### 6.1 快速开始

先确认工具（本机）：

```bash
go version
node -v
docker compose version
```

预期：Go 为 1.22 或该模块可编译的更高版本，Node 满足第 5 节的 engines，`docker compose version` 能打印 v2。Docker 守护进程必须已经在跑。

**Windows（本机，PowerShell，目录 `token_system`）**

```powershell
copy configs\example.env configs\local.env
cd web
npm install
cd ..
.\start-all.ps1
```

`start-all.ps1` 会执行 `docker compose up -d`，等到 3307、6379、9092 在听，再编译并启动 8 个后端（controlplane、gateway、billing、metering、fakeupstream、compute、inference、aiplatform）和 `web` 的 `npm run dev`。端口已被占用且不是 Docker 时，加 `-Force` 会先停掉占用该端口的进程再编译。Smart App Control 强制开启时，脚本改为在容器 `token-gw-apps` 里跑 linux/amd64 二进制，stderr 在 `bin\<name>.err.log`。

预期输出里依次出现：

```text
[ok] MySQL + Redis listening
[ok] Kafka listening
[start] controlplane :8081
Console: http://127.0.0.1:5173/login  (admin / admin123)
OK   8081
```

某一行是 `DOWN` 时，看对应的 `bin\<name>.err.log`，不要继续用浏览器判断成功。引导账号只在库里还没有用户时创建；密码来自 `configs/local.env` 的 `ADMIN_BOOTSTRAP_PASSWORD`，样例是 `admin123`。

**Linux / macOS（本机，bash，目录 `token_system`）**

下面的 `go run` 会占住当前终端。每一条单独开一个终端，工作目录都是 `token_system`。上一条对应的 `/healthz` 返回 200，再开下一条。不要把多条 `go run` 粘进同一个终端。

```bash
cp configs/example.env configs/local.env
docker compose up -d
docker compose ps
```

预期：`token-gw-mysql`、`token-gw-redis`、`token-gw-kafka` 在运行。MySQL 健康检查是 `mysqladmin ping`。

```bash
go run ./cmd/controlplane
```

预期日志：`control plane listening on 127.0.0.1:8081`，以及 `cluster agent gateway on /agent/v1`。另开终端：

```bash
curl -fsS http://127.0.0.1:8081/healthz
```

预期：JSON 含 `"ok":true`。MySQL 不通时这条命令失败，进程日志是 `mysql:` 开头并退出。

```bash
go run ./cmd/billing
go run ./cmd/metering
go run ./cmd/compute
go run ./cmd/fakeupstream
go run ./cmd/inference
go run ./cmd/gateway
go run ./cmd/aiplatform
```

预期日志分别含：`billing domain listening on 127.0.0.1:8083`、`metering health on 127.0.0.1:8082`、`compute resource listening on 127.0.0.1:8084`、`fake upstream listening on`、`inference listening on 127.0.0.1:18090`、`gateway listening on 127.0.0.1:8080`、`ai platform listening on 127.0.0.1:8085`。计量在 Kafka 未就绪时会退出，先看 `docker compose ps`。

```bash
cd web && npm install && npm run dev
```

预期：Vite 打印 `Local: http://127.0.0.1:5173/`。`vite.config.js` 把 `/api` 和 `/internal` 代理到 `127.0.0.1:8081`。

库存模拟器不是这条最短路径的一步。要看到上报的 GPU/存储/网络时，在算力进程已经听 8084 之后另开终端：

```bash
go run ./cmd/invsim --config configs/invsim.example.yaml --once
```

**怎样算部署成功（两条路径都做）**

本机：

```bash
curl -fsS http://127.0.0.1:8081/healthz
curl -fsS http://127.0.0.1:8081/readyz
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
curl -fsS http://127.0.0.1:8082/healthz
curl -fsS http://127.0.0.1:8083/healthz
curl -fsS http://127.0.0.1:8084/healthz
curl -fsS http://127.0.0.1:8085/healthz
curl -fsS http://127.0.0.1:18090/healthz
curl -fsS http://127.0.0.1:18080/healthz
curl -sS -o /dev/null -w "%{http_code}\n" -H "Content-Type: application/json" -d "{\"name\":\"admin\",\"password\":\"admin123\",\"entry\":\"console\"}" http://127.0.0.1:8081/api/v1/auth/login
```

Windows 上把 `curl` 写成 `curl.exe`，避免 PowerShell 把 `curl` 换成 `Invoke-WebRequest`。

判定：前 10 条都是 HTTP 200，控制面 `/healthz` 含 `"ok":true`，`/readyz` 含 `"ready":true`，网关 `/readyz` 含 `"ready":true`（快照还没载入时这里是 503，等控制面起来后再请求）。最后一条打印 `200`。然后浏览器打开 `http://127.0.0.1:5173/login`，用 `admin` / `admin123` 进入控制台；客户门户是 `http://127.0.0.1:5173/portal/login`。

全量测试（本机，目录 `token_system`）：`go test ./...`。需要真实 MySQL 的测试带 `-tags live`，读 `MYSQL_DSN` 和 `TEST_REDIS_ADDR`。DSN 里的库名只当前缀，`internal/testdb` 为每个测试建库并在结束时删掉。未设置 `MYSQL_DSN` 时这些测试跳过；设置了但连不上或建库失败会失败，而不是跳过。多副本网关第二实例：`GW_HTTP_ADDR=127.0.0.1:18088 INSTANCE_ID=gw-b go run ./cmd/gateway`。

### 6.2 Linux 服务器一键部署（Ubuntu/systemd）

```bash
# 前置：root、docker + compose 插件、go、npm、curl、openssl、systemd
sudo bash deploy/install.sh install    # 首次部署
sudo bash deploy/install.sh upgrade    # 升级（重新编译并重启）
sudo bash deploy/install.sh check      # 全端点健康自检 + 登录验证
sudo bash deploy/install.sh stop       # 停服务（数据卷保留）
```

流程：从 `deploy/server.env.example` 生成 `deploy/server.env`（自动探测本机 IP、生成随机管理员密码）→ 生成 `configs/local.env`（随机 `LOCAL_SECRET_KEY` / `AI_INTERNAL_KEY` / `PSP_HMAC_SECRET`，重复执行不覆盖已有密钥）→ 起依赖容器 → 构建 `web/dist` → 交叉编译 7 个服务到 `bin/`（`WITH_FAKE_UPSTREAM=1` 可附带假模型）→ 注册 systemd 单元 `token-*.service`（运行用户 `token`，按依赖顺序等待）→ 顺序启动并轮询健康端点 → 启动 Nginx edge（默认 `:8088`）→ 自检。

- 对外地址在 `deploy/server.env` 配置：`PUBLIC_SCHEME / EDGE_PORT / PUBLIC_HOST / CONSOLE_HOST / PORTAL_HOST / API_HOST`（分域名时 `client.api` 只进网关，`console`/`portal` 进控制面；`/internal/` 拒绝公网）。
- 部署完成会打印控制台/门户地址与 admin 初始密码，请登录后立即修改。
- ⚠️ 不要执行 `docker compose down -v`：会删除 MySQL 数据卷。
- 日志查看：`journalctl -u token-<service>`。

### 6.3 Windows 一键启动

在 `token_system` 目录。若还没有 `web/node_modules`，先执行 6.1 里的 `npm install`。若还没有 `configs/local.env`，先从 `configs/example.env` 复制。

```powershell
.\start-all.ps1          # compose 依赖 + 等到 3307/6379/9092 + 编译启动 8 个后端 + web :5173
.\start-all.ps1 -Force   # 端口被占用时先清理再启动（不结束 Docker 的端口占用）
```

Smart App Control 强制开启时，脚本自动改为在单个容器中运行交叉编译的 Linux 二进制（`bin\runtime\Dockerfile`，运行镜像 `token-gw-runtime:local`），各进程 stderr 落 `bin\<name>.err.log`。

### 6.4 网关多副本与统一入口

```bash
# 本机，目录 token_system。先按 6.1 起好 127.0.0.1:8080 与可选的第二份网关 127.0.0.1:18088
docker compose -f deploy/docker-compose.lb.yml up -d
```

这个文件把容器 80 映射到宿主 **8088**，挂载的是 `deploy/nginx.conf`。该配置按 `server_name` 分流：`client.api.xxx.com` 和默认 `_` 进网关（`host.docker.internal:8080` 与 `:18088`，`max_fails=2`），`console.xxx.com` 与 `portal.xxx.com` 进控制面。它**不是**「路径 `/v1` 进网关、其余进控制面」，也没有按 `/readyz` 主动摘除上游。用 API 域名调用时只认 `Authorization: Bearer sk-...`。支付回调仍打控制面 `/api/v1/payments/callback`，不要挂到 `client.api` 域名。

`deploy/install.sh` 不使用这份 `nginx.conf`。它写出 `deploy/nginx.generated.conf`，用 `deploy/docker-compose.edge.yml`（`network_mode: host`）监听 `EDGE_PORT`：默认站点上 `/v1`、`/healthz`、`/readyz`、`/metrics` 进网关，其余进控制面，`/internal/` 返回 404。填了 `API_HOST` 时该域名整站进网关。

### 6.5 控制面会话存储与浏览器安全

- 会话存储：Redis 可用时控制台会话存 Redis（多副本共享）；Redis 连不上时回退为**进程内存**，此时多个控制面实例的会话互不共享，进程重启后全部登录失效。部署多副本控制面必须配置 Redis。当前使用哪一种可看 `GET /healthz`：`session_store`（`redis` / `memory`）和 `sessions_shared`。
- HTTPS 部署：把 `AUTH_PUBLIC_BASE` 设成 `https://` 公网地址，会话 Cookie 才会带 `Secure`；反向代理如果改写了 `Host`，把前端来源写进 `CP_ALLOWED_ORIGINS`，否则带 `Origin` 的写请求会被 403 `CSRF_ORIGIN_DENIED` 拒绝。
- 本地开发（Vite 5173）无需任何配置，默认白名单已包含 `127.0.0.1:5173` 与 `localhost:5173`。

### 6.6 登录状态、空闲超时与多标签页

- **刷新即退出登录是合规要求**：页面刷新、新开标签页或重新打开页面，前端都会先调用 `POST /auth/logout` 结束服务端会话再回到登录页（SSO 回调带 `cp_land` 的那一次除外）。登录页会写明原因；登录后回到刷新前的路径（含查询串）。没有任何绕开的开关，开发环境同样如此。
- **多标签页**：同一浏览器的各标签页共享一个会话 Cookie，所以新开或刷新一个标签页会让其他标签页的会话一起失效。启动中的标签页在登出之前通过 `BroadcastChannel('cp-session')` 通知其他标签，它们立刻跳登录页并提示"在其他窗口登录或刷新"，不必等到下一次请求返回 401。浏览器不支持 `BroadcastChannel` 时退化为下一次请求 401 后跳转。
- **空闲超时（默认关闭）**：构建前端时设置 `VITE_IDLE_TIMEOUT_MIN`（整数分钟，`0`、留空或非数字都表示关闭，默认关闭）。开启后，鼠标、键盘、触摸或切换页面都算"有操作"，后台自动轮询不算；到期前 60 秒弹出倒计时，点"继续使用"重置，否则自动登出并回到登录页。配置为 1 分钟时倒计时按半程（30 秒）算，保证前半段有操作仍可重置。例：`VITE_IDLE_TIMEOUT_MIN=30 npm run build`（`deploy/install.sh` 会沿用调用者环境里的这个变量）。
- **与 `SESSION_TTL` 的关系**：二者相互独立。`SESSION_TTL`（默认 12h）是服务端会话的绝对时长，到点即使页面一直在用，下一次请求也会收到 401，前端跳登录页并提示"登录已过期"；空闲超时只管"多久没操作"，由前端计时。页面不限时（空闲超时为 0）不等于会话永不过期。要让空闲超时真正起作用，应取 `VITE_IDLE_TIMEOUT_MIN` 小于 `SESSION_TTL`（分钟）。

### 6.7 开通状态推送

控制台以及租户门户里的开通页（不是选购页）打开 `GET /api/v1/provisioning/events`（`provisioning.read`，`text/event-stream`）。开通实际发生在计费进程，所以控制面按 `provisioning_job.updated_at` 尾随，而不是进程内广播。连接后先发 `event: ready`；任务状态变化时发 `event: job`，正文只有 `provisioning_id`、`tenant_id`、`status`、`updated_at`。页面据此重取这一行。可选查询参数 `since`（RFC3339）是页面已经显示的最新 `updated_at`，格式不对返回 **400 `INVALID_FILTER`**。租户会话只推自己的任务。`PROVISION_SSE_INTERVAL` 留空是每 1 秒查一次；`0` 或 `off` 时接口返回 **404 `SSE_DISABLED`**，页面继续用原来的 8 秒轮询。连接断开、会话失效（`event: bye`）或推送不可用时，同样回到这 8 秒轮询。这不是 `/agent/v1` 的长轮询。

## 7. 配置说明

配置加载（`internal/appconf`）：进程里已经设置的环境变量优先。文件只读**第一个能打开的**：`TOKEN_ENV_FILE`，否则 `./.env`，否则 `configs/local.env`。三份文件不会叠在一起。样例见 `configs/example.env`。`MYSQL_DSN` 与 `LOCAL_SECRET_KEY` 为空时相关进程会退出。

| 分组 | 关键变量 | 说明 |
|------|----------|------|
| 基础 | `MYSQL_DSN` ★、`LOCAL_SECRET_KEY` ★、`WEB_DIST` | DSN 指向 `token_gw` 库；`LOCAL_SECRET_KEY` 生产必换（session/凭据加密） |
| 控制面 | `CP_HTTP_ADDR`、`ADMIN_BOOTSTRAP_PASSWORD`、`SESSION_TTL`、`CP_ALLOWED_ORIGINS`、`REAUTH_TTL=5m`、`REAUTH_ENFORCE=false` | `CP_ALLOWED_ORIGINS`（逗号分隔，默认 `http://127.0.0.1:5173,http://localhost:5173`）是控制面 CORS 白名单：只有名单内（以及 `AUTH_PUBLIC_BASE` 的来源）才回显 `Access-Control-Allow-Origin` 并允许带凭据，名单外不再回 `*`；写请求（POST/PUT/PATCH/DELETE）若带 `Origin`/`Referer`，须在名单内、等于 `AUTH_PUBLIC_BASE` 的来源或与请求 `Host` 同源，否则 403 `CSRF_ORIGIN_DENIED`（无这两个头的非浏览器调用放行；SSO/支付/人脸回调豁免）。会话 Cookie 的 `Secure` 由 `AUTH_PUBLIC_BASE` 的 scheme 决定：`https://` 开启，`http://` 关闭，**生产必须把 `AUTH_PUBLIC_BASE` 配成 `https://` 公网地址**，否则 Cookie 不带 Secure。引导密码仅在库中无用户时创建 admin，默认 `admin123`；`REAUTH_ENFORCE` 只是开关的启动默认值，运行时可由平台管理员通过 `PUT /api/v1/settings/security`（须二次验证并填原因）改成开或关，库里的选择优先；开启后价格发布、红字、确认收款、授信/赠送、能力映射须先 `POST /auth/reauth` 并带 `X-Audit-Reason` |
| 网关 | `GW_HTTP_ADDR`、`SNAPSHOT_URL`、`SNAPSHOT_POLL=2s`、`UPSTREAM_TIMEOUT=120s`、`CP_INTERNAL_URL`、`REDIS_ADDR`、`TOKEN_CACHE_TTL/REVOKED_TTL=24h` | 网关环境变量只指向配置源，禁止写上游 URL |
| 限流/路由 | `REDIS_FAIL_POLICY=allow`、`LIMIT_COMBINE`、`TPM_FALLBACK_TOKENS=256`、`ROUTE_SELECTOR`、`HEALTH_PROBE_*`、`BREAKER_*` | `allow`=Redis 故障放行告警，`deny`=拒绝 |
| Kafka | `KAFKA_BROKERS` ★（Metering 缺失拒绝启动）、`KAFKA_TOPIC=usage-event`、`KAFKA_DLT_TOPIC`、`KAFKA_GROUP`、`KAFKA_SETTLED_TOPIC`、`KAFKA_BILLING_GROUP` | 可 `KAFKA_BROKERS=off` 显式关闭（投递失败不改客户端成功语义） |
| 计费 | `BILLING_HTTP_ADDR/RPC_URL`、`HOLD_TTL=2m`、`HOLD_HEARTBEAT=15s`、`ALLOW_TEST_TOPUP=false`、`BILL_JOB_INTERVAL=15m`、`RECON_THRESHOLD`、`PSP_*`、`GRACE_DAYS`、`BILL_DUE_DAYS` | `PSP_NOTIFY_BASE` 必须是支付服务可回调到的公网地址 |
| 算力/推理/AI | `COMPUTE_*`、`INVENTORY_TOKEN`、`INVENTORY_ALLOW_UNAUTH=false`、`INFERENCE_BACKEND_URL`（默认 `:18080/v1`）、`INFERENCE_MODELS`、`METERING_URL`、`AI_GATEWAY_URL`、`AI_INTERNAL_KEY`、`OBJECT_STORE=fs\|minio`、`OBJECT_FS_ROOT`、`MINIO_*` | `AI_INTERNAL_KEY` 生产必换。**库存上报鉴权**：算力进程的 `/v1/inventory`（GET 和 POST）要求 `Authorization: Bearer <INVENTORY_TOKEN>`（常量时间比较），缺失或错误返回 401；`INVENTORY_TOKEN` 没配置时**拒绝所有请求**，只有显式设置 `INVENTORY_ALLOW_UNAUTH=true`（开发开关，且只在 `INVENTORY_TOKEN` 为空时生效）才放行匿名上报，生产必须保持 `false`。采集器和 `cmd/invsim` 用同名环境变量 `INVENTORY_TOKEN` 或 `--token`。控制台「资源库存」页的手工上报走控制面 `POST /api/v1/compute/inventory`（会话 + `compute.pool.write`），不受该令牌影响 |
| 安全/KYC | `AUTH_*`（本地登录/OIDC/LDAP 开关与回调地址）、`PORTAL_*`、`FACE_CALLBACK_TOKEN`、`KYC_PAYEE_*`、`NOTIFY_FEISHU_WEBHOOK` | `AUTH_TEST_IDP=false` 生产保持关闭 |
| 多实例 | `INSTANCE_ID`、`KAFKA_LAG_ALERT=200` | 多副本网关/告警阈值 |
| 库存口径 | `INVENTORY_SOURCE=legacy\|report` | 默认 `legacy`：存储/网络仍按商品里的 `spec.stock` 计数，行为与旧版本一致。`report`：存储/网络的可售份数按集群上报实时计算（每个匹配目标 `floor(可售量/单份规格)` 再求和），不读写 `stock`；上报缺失或过期时商品显示"库存未上报/已过期"并拒绝下单（错误码 `INVENTORY_UNREPORTED` / `INVENTORY_STALE`），不当作售罄。上报里的 `accounting`（`observed` 默认 / `quota`）和 `overcommit_ratio`（默认 1.0，≤10）按目标记账：`quota` 的可售量 = 总量×超配比×(1−水位) − 已占用，不受物理读数波动影响，物理剩余低于水位时拒绝新切片。算力（GPU）和令牌商品不受影响。切换与回滚步骤见 `控制端优化方案.md` §12 的 1C 记录 |
| GPU 口径与联合集群 | `GPU_ALLOCATION=pool\|node` | 默认 `pool`：GPU 仍按算力池手填的 `capacity` 减去在用卡数计数，行为与旧版本一致。`node`：算力池所在集群+GPU 型号有上报时，按**节点**计数——每个节点可售卡数 = 空闲卡 − 平台已发出的卡，份数 = 各节点 `floor(可售卡数/单份卡数)` 求和；一份实例的卡必须在同一节点，上报过期的节点不可售（报"上报已过期"，不当作售罄）；没有上报的算力池仍按 `capacity`。每个订单独占一个实例（`Exclusive`），按最合适的节点放置（best fit）。**与 `INVENTORY_SOURCE=report` 无关，但两者任一开启，下单都会按"联合可售集群"检查**：订单里每项资源逐集群算份数，只取所有资源都可售的集群，平台自动选余量最大的（相同取名字靠前的），写入开通任务的 `cluster_ref`，之后 GPU、存储、网络都只在该集群内分配；没有这样的集群时返回 `NO_JOINT_CLUSTER`，错误文字写明每个集群缺哪类资源。套餐上架时也会检查其中的商品能否在同一集群交付。控制面、billing、compute 三个进程要设成同一个值。切换与回滚步骤见 `控制端优化方案.md` §12 的 1G 记录 |
| 资源侧告警 | `ALERT_PROVISIONING_STUCK=15m`、`CAPACITY_ALERT_PCT=90`、`INVENTORY_STALE_ALERT=2m`、`INVENTORY_LOW_SELLABLE_PCT=10`、`KYC_BACKLOG_ALERT=24h` | 都有默认值，只改配置不改代码，重启控制面生效；不可解析或 ≤0 的值回退为默认值，不会关掉规则。`INVENTORY_STALE_ALERT` 至少取库存分配有效期（1 分钟）的 2 倍，否则一次漏报就会告警 |
| 前端 | `VITE_GATEWAY_URL`（构建期）、`VITE_IDLE_TIMEOUT_MIN`（构建期，默认 `0` = 不限时） | 运维试调用页打到的网关地址；空闲超时分钟数，见 §6.6 |

## 8. 接口简述

### 8.1 API 网关 `:8080`

- `POST/GET /v1/*`：OpenAI 兼容转发（`Authorization: Bearer sk-...`），`GET /healthz` 探活、`GET /readyz` 快照就绪、`GET /metrics` Prometheus 文本。

### 8.2 控制面 `:8081`（`/api/v1`，会话 Cookie 或能力码控制）

- 认证：`/auth/login`、`/auth/me`、`/auth/password`、OIDC/SSO、手机验证码。
- 运营管理：渠道 `channels`、路由 `routes`、租户 `tenants`、密钥 `tokens`（签发/吊销/冻结/轮换/黑名单）、限流 `rate-limits`、配额 `quotas`、预算 `spend-budgets`、校验策略 `validate-policies`、内容安全 `safety/*`、IAM `iam/*`、KYC。
- 商务：价格 `price-plans`（含询价 `quote`）、汇率 `exchange-rates`、充值 `recharges`、支付 `payments`、订单 `orders`、账单 `bills`、发票 `invoices`、对账工单 `recon-tickets`、账户/流水/冻结 `accounts / ledger / holds / credits`。
- 资源与 AI：算力 `compute/*`（含库存 `compute/inventory`、可售量汇总 `compute/inventory/summary`）、知识库 `knowledge-bases`、试炼场 `studio/*`、工具 `tools`、智能体 `agents`、SKU/组合 `skus / bundles / provisioning`。开通任务 `GET /provisioning` 支持 `status`（逗号分隔多选）、`tenant_id`、`q`（订单号或任务号子串）、`from`/`to`（按创建时间，RFC3339 或 `YYYY-MM-DD`，`to` 不含端点）、`page`、`page_size`（默认 50，上限 200），响应带 `total / page / page_size`；`GET /provisioning/stats` 返回全表（租户账号为本租户）各状态计数 `{total, by_status}`，不随筛选和分页变化。
- 强制释放异常资源（仅平台会话，能力码 `resource.force_release`）：`GET /provisioning/:id/force-release` 与 `GET /resources/:id/force-release` 返回影响摘要（`eligible`、各实例及其 `inventory_hold`、将释放的卡数/容量/带宽、`refund:"none"`），不改任何数据；`POST` 同路径执行，请求体 `{confirm, reason, ticket_no?}`：`confirm` 必须等于路径里的编号，`reason` 至少 10 个字（始终必填，不受 `REAUTH_ENFORCE` 影响），无论 `REAUTH_ENFORCE` 开关如何，每次执行前都必须先 `POST /auth/reauth`（5 分钟内有效；OIDC 单点登录账号没有本地密码，会得到 403 `REAUTH_SSO_ONLY`，需由有本地账号的管理员操作）。只允许任务处于 `FAILED / ROLLED_BACK / PARTIAL`：`ACTIVE` 返回 409 `FORCE_RELEASE_NOT_ALLOWED`，`PENDING / PROVISIONING` 返回 409 `FORCE_RELEASE_IN_PROGRESS`；底层资源释放失败返回 502 `FORCE_RELEASE_PROVIDER_FAILED`，此时任务、实例、占用都保持原样，修复后可再次调用。成功时该任务全部未释放实例变 `RELEASED`、`inventory_hold` 清空、任务落到 `ROLLED_BACK`（`rollback_reason` 以「平台强制释放：」开头并带原因/工单号/原状态），给租户发一条站内通知 `provisioning.force_released`，审计记 `resource.force_release`（含 before/after、`request_id`）；重复调用返回 `no_op:true`，不再重复通知或释放。强制释放后该任务不能再重试（409 `JOB_FORCE_RELEASED`）。**不会自动退款**，款项由财务走红字流程。`GET /resources` 另支持 `sku_code`、`cluster`（集群标识）、`q`（实例号/订单号/任务号子串）和逗号分隔的多个 `status`，行里带 `cluster_ref`。
- 列表分页约定（`tenants`、`iam/users`、`channels`、`routes`、`compute/pools`、`compute/instances`、`tokens`、`recon-tickets`）：请求**不带 `page`** 时与以往完全一致（返回完整列表，原结构，原排序），因为这些接口同时是各页面下拉框的全量数据源；**带 `page`** 时返回 `{items, total, page, page_size}`（算力池另带 `node_ready`），并启用 `q`（名称/编号等子串，不区分大小写，`%` `_` 按字面）、`sort`（白名单列，未知值回落到该列表的默认排序）、`order`（`asc|desc`）；`page_size` 默认 20，上限 100（`provisioning`、`resources` 沿用各自的默认 50 / 上限 200，并回显 `page / page_size`）。`q` 用 `LIKE '%…%'`，走不了索引，带 `q` 的总数统计在表很大时是全表扫描；不带 `q` 时，实例、对账工单的默认序（创建时间倒序）和租户按名称排序有索引（`idx_compute_instance_created`、`idx_recon_ticket_created`、`idx_tenant_name`，启动迁移自动补齐）。`iam/users` 的角色、绑定、身份源按批查询，查询条数与用户数无关。对账工单接口本来就总是分页，不带参数时仍是第 1 页、20 条。
- 观测：`health / traces/:request_id / alerts / audit / usage / metering/*`（含死信重放 `metering/replay`）。
- 全量导出：`POST /exports` 按当前筛选生成整份 CSV，不限当前页。请求体 `{"kind":"audit|metering|provisioning|resource|recon_ticket|tenant","filters":{...}}`。同一操作者、同一筛选在任务还没结束时再提交，返回同一条任务（`reused: true`），不会写出两份内容不同的文件。`GET /exports/:id` 查询进度，`GET /exports/:id/file` 在 `succeeded` 后下载。文件只进对象存储；对象存储没配时任务失败，返回 `OBJECT_STORE_NOT_CONFIGURED`。提交写入审计 `export.create`，after 里有 kind、filters 和 created_at。

### 8.3 内部接口 `/internal/v1`（不进公网）

配置快照 `GET /config/snapshot`、版本 `GET /config/version`；token 哈希查询 `GET /tokens/by-hash/:hash`、`POST /tokens/:id/touch`、`POST /tokens/:id/activate-pending`；IP 黑名单查询。支付回调 `POST /api/v1/payments/callback/{psp}` 为唯一公网回调入口。

### 8.4 计费域 RPC（HTTP，`proto/billing/v1/billing.proto`）

`Freeze`（冻结预估费用，返回 `hold_id/cost_est/price_version`）、`Release`（按 `request_id` 退冻结）、`EnsureAccount`。网关只调 Freeze/Release；Charge 是 Billing 进程内的异步 Worker，不是网关 RPC。

### 8.5 集群代理 `/agent/v1`（Bearer，不走用户会话）

控制面在迁移过的库上挂出 `/agent/v1`。代理用本集群的 bearer 令牌领取任务并回写结果。开通流程仍是同步的，订单不会往这个队列里放任务。契约、状态机、登记 SQL 和「真实 K8s 接入后 GPU 占用只计 creating」的切换条件见 `docs/cluster-agent.md`。本地试跑：`go run ./cmd/agentmock --url http://127.0.0.1:8081 --token <集群令牌> --once`。

## 9. 计费规则

- **定价模型**：按"模型 + 租户"定价，合同价优先、回退挂牌价，取最新 `effective_from`/版本（`internal/billing/rating.go`）。
- **计价单位**：元 / 1K tokens（`money.go TokenUnit=1000`）。基础价 input/output；`rules` 可配 `cache_read / cache_write / reasoning / tool_call` 单价与时段、阶梯系数；无 `rules` 时退化为 `prompt×input + completion×output`（缓存默认沿用 input 价、reasoning 沿用 output 价）。
- **金额精度**：shopspring/decimal，银行家舍入保留 8 位小数，库表以字符串存储；实扣金额 = 牌价 × 汇率（FX）。
- **两段式结算**：请求前 `Freeze` 冻结预估额（TTL 2m，心跳 15s 续期）；响应完成后按实际用量结算，实扣超过冻结额截断到 `cost_est`，差额记 `billing_anomaly` 追收；请求失败按策略 `waive`（全免，默认）或 `input_only`（只收输入）。
- **出账与欠费**：Billing Job 定时对已关账期出账；欠费走 `overdue → grace_period → suspended` 并踢令牌；预算超限 `deny` 返回 402、`warn` 仅告警；postpay 按 `credit_limit` 透支。

## 10. 健康检查、日志与告警

- `/healthz`：全部进程存活探针（仅回 ok）；`/readyz`：网关=快照已加载（否则 503）、控制面=MySQL Ping；`/metrics`：网关输出 requests/errors/429/p99/qps/gate_rejects，Nginx 透传。
- 部署自检端口：`8081/8080(+readyz)/8082/8083/8084/8085/18090(/18080)` 的 `/healthz`。
- 日志全部走 stdout：systemd 用 `journalctl -u token-*`，容器用 `docker logs`，Windows 脚本场景落 `bin\*.err.log`。网关访问日志为单行 JSON（`request_id/tenant/token_prefix(脱敏)/model/channel/status/latency/gate`），健康端点不记录。
- 链路追踪：同一 `X-Request-Id` 贯穿网关→下游，时间线存 Redis `trace:{request_id}`（24h），可在「请求排查」页按 id 检索。
- 告警页 firing 列表：配额 80%/90%、对账 mismatched、Kafka 积压（`KAFKA_LAG_ALERT`）、熔断、Redis 故障；Kafka 没配置 broker 时不算故障，不告警（健康页显示"未配置"）。**资源侧规则**（来源 `resource`，结果缓存 30 秒；`GET /api/v1/alerts` 返回 `{items, total, todos}`，每条告警带 `link`（控制台路由）和 `runbook`（处置建议），平台待办 `todos` 为 `{id, text, link, severity}`）：开通任务 `FAILED/PARTIAL` 停留超过 `ALERT_PROVISIONING_STUCK`；激活的 GPU 池占用 ≥ `CAPACITY_ALERT_PCT`（占满为红色）；某集群的库存上报超过 `INVENTORY_STALE_ALERT` 没更新（按集群合并；从未上报过的集群没有行，不告警）；新鲜且可用的存储/网络目标可售量低于总量的 `INVENTORY_LOW_SELLABLE_PCT`；在售的包月商品没有生效中的价格；算力服务健康检查失败（`COMPUTE_URL` 为空视为未配置，不告警）；实名认证超过 `KYC_BACKLOG_ALERT` 没审核。租户会话看不到资源侧告警和待办。同一条告警在 `alert_state` 里只有一行：`first_seen` 是这一轮开始的时间，`count` 是连续出现的次数，进程重启后次数还在；告警恢复后再出现算新的一轮，次数从 1 重新计，仍是原来那一行。评估默认每一轮只打一条 `alert notify` 日志；`POST /api/v1/alerts/silence`（平台身份、`alert.write`）把这条告警静默 1–168 小时（`hours: 0` 取消），静默期内列表里仍然看得到，但评估不再通知。`admin_audit` 只追加，健康/追踪/告警/审计由能力码（`health.read` 等）控制菜单可见性。

## 11. 重要风险点（必读）

| 风险点 | 现状机制 | 运维注意 |
|--------|----------|----------|
| **余额扣减幂等** | 双保险：Redis 去重键 `metering:processed:` / `billing:charged:`（SETNX，24h 过期）+ DB 唯一键（`usage_event.request_id`、holds、ledger），重复消息幂等返回 | Redis 清库后靠唯一键兜底，不会重复扣费；消费失败会删键以便重试，勿手工清理去重键 |
| **并发计量 / 防双跑** | 钱包扣减用 `SELECT FOR UPDATE` 行锁 + 条件 UPDATE + version 自增；billing-poll/sweeper/出账 Job 用 Redis SETNX 租约（`internal/ha/lease.go`）保证单实例执行 | 租约为非续期式，Redis 故障时后台任务宁可停跑不双跑；扩容 Billing 实例无需额外配置 |
| **回调重试** | 支付回调 HMAC-SHA256 全 body 常量时间验签，失败拒收；重放返回 `replay=true` 幂等确认（记录 `callback_payload_hash`）；结算失败置 `pending_settle`，`commerce/job.go` 定时向 PSP 查单补偿 | `PSP_NOTIFY_BASE` 必须公网可达且回调只挂 console/portal 域名；验签密钥 `PSP_HMAC_SECRET` 生产必换 |
| **数据对账** | 三层对账：账单金额 vs 台账、usage token vs ledger token、postpay 已收 vs 应收；不符 → `mismatched` 自动开对账工单并发红色告警，关单必须重新对账 matched；出账后继续消费标记 `drifted`（不告警） | 每日关注告警页对账状态；`RECON_THRESHOLD` 默认 1e-8，调整需谨慎 |

其他必读：

- `TokenUnit=1000`（元/1K tokens）是全局约定，改动需要迁移全部价格数据。
- `ALLOW_TEST_TOPUP=false` 生产保持；沙箱支付（`PSP_SANDBOX=true`）立即标记已付，不可用于生产。
- 依赖故障默认语义：Redis 限流失败 `allow` 放行告警、Kafka 投递失败不改客户端成功语义、网关热路径不查库——观测/计费组件重启不影响在线流量。
- 禁止 `docker compose down -v`（删 MySQL 数据卷）；`data/objects` 为本地对象存储根目录（KYC 附件、知识库文件），需纳入备份。
- 生产必须更换：`LOCAL_SECRET_KEY`、`AI_INTERNAL_KEY`、`PSP_HMAC_SECRET`、`ADMIN_BOOTSTRAP_PASSWORD`。

## 12. 常见问题 FAQ

**Q1：网关 `/readyz` 一直 503？**
快照未加载。检查控制面是否存活、`SNAPSHOT_URL` 是否指向 `:8081/internal/v1/config/snapshot`，看 `journalctl -u token-gateway`。

**Q2：限流在 Redis 故障时会拦截所有请求吗？**
不会按默认行为拦截。`REDIS_FAIL_POLICY=allow` 时放行并告警，改为 `deny` 才会失败关闭。

**Q3：Metering 起不来？**
`KAFKA_BROKERS` 是 Metering 必填项，缺失即拒绝启动；确认 Kafka 9092 已就绪、topic `usage-event` 已自动创建。

**Q4：有用量但余额没扣？**
按链路排查：网关是否投递 `usage-event` → Metering 是否消费（看死信与积压告警）→ Billing Worker 是否消费 `usage-settled`（多实例看租约）。死信可在「计量记录」页重放（`metering/replay`）。

**Q5：支付回调一直没到 / 重复收到？**
确认 `PSP_NOTIFY_BASE` 公网可达、验签密钥与 PSP 一致；重复回调会被幂等确认（`replay=true`）；结算失败的订单由定时任务向 PSP 查单补偿，也可在管理台手动 `payments/:no/sync`。

**Q6：对账出现 mismatched 怎么处理？**
在「对账工单」页查看金额/token/资金三类差异，处理账务后关单——关单要求重新对账 matched；`drifted` 状态仅提示不告警。

**Q7：管理员密码忘了？**
引导密码只在数据库无用户时创建。丢失后可在 `deploy/server.env` / `configs/local.env` 重新设置 `ADMIN_BOOTSTRAP_PASSWORD` 并清空用户表重建，或由其他 `iam.write` 管理员重置；登录失败 5 次/15 分钟会临时锁定。

**Q8：本地没有模型上游怎么联调？**
`WITH_FAKE_UPSTREAM=1`（或本地 `go run ./cmd/fakeupstream`）提供 OpenAI 兼容假模型 `:18080/v1`，推理与试调用都能打通完整计费链路。

**Q9：控制台和门户是什么关系？**
同一控制面同一套 `/api/v1`，登录后按 `data_scope.type` 进入不同壳：运营见管理控制台（渠道/定价/审核），租户见客户门户（选购/费用/资源）；两边的账号能力码隔离。

**Q10：部署到 Kubernetes 后能自动看到 GPU、网络、存储吗？**
不能。平台只在收到 `POST /v1/inventory` 或控制台 `POST /api/v1/compute/inventory` 时写入库存。没有上报时，默认仍按算力池手填容量和商品 `spec.stock` 计数。见 [3.4](#34-集群资源发现)。
