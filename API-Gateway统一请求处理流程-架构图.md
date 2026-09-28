# API Gateway 统一请求处理流程（架构级）

> 本文按架构图整理。图题为 **V2.2**，图底原则框标为 **V2.3**。  
> 施工与热路径仍以 [`API-Gateway统一请求处理流程.md`](API-Gateway统一请求处理流程.md) 为准。

**图题口径：** 弱网关准入控制（不做业务计算）｜业务下沉 Domain Services｜实时链路 + 商业链路（异步 MQ 解耦）｜Control Plane / Data Plane 分层

---

## 1. 图怎么读

图分左右两面，中间是网关热路径，右侧是异步商业域。

| 位置 | 标记 | 干什么 |
|------|------|--------|
| 左侧竖条 | Control Plane 控制面 | 配置发布、观测；不串进每请求转发 |
| 中间 | API Gateway 准入面 | 鉴权、限流、配额、预校验、安全、选路、Freeze、转发 |
| 右侧竖条 | Data Plane 数据面 | 计量、计费、定价、订单、账单；经 Kafka 异步衔接 |
| 下方 | 执行目标 | Channel：第三方兼容 API / 自建推理 / AI 平台；算力不在热路径上 |

**图例**

| 图例 | 含义 |
|------|------|
| 请求实时链路（同步） | Client → Ingress → 闸门 → Freeze → Channel → 响应 |
| 商业计费链路（异步 · MQ） | 终态 Usage Event → Kafka → 计量 → Charge / Release |
| 输入安全 | G3 之后、G4 之前 |
| 输出安全 | 包装响应流，在 Forward 之后 |
| 异常终止 | 任一闸门失败即返回错误码，不再往下 |

---

## 2. 总览

客户端经入口反代进入无状态网关。闸门全部通过且 Freeze 成功后，转发到选中的 Channel。任意终态把 Usage Event 投到 Kafka。计量清洗后，计费域异步 Charge 或 Release。商业处理失败不改写已经返回给客户端的成功语义。

```mermaid
flowchart TB
  Client["Client 客户端<br/>OpenAI 兼容 Bearer sk-"] --> Ingress["Ingress<br/>TLS 终止"]
  Ingress --> GW["API Gateway 弱网关"]

  subgraph ADM["热路径 · 同步"]
    GW --> G1["G1 鉴权"]
    G1 --> G2["G2 限流与配额"]
    G2 --> G3["G3 请求预校验"]
    G3 --> IN["输入安全"]
    IN --> G4["G4 路由"]
    G4 --> FZ["Freeze 同步问询计费域"]
    FZ --> FW["Forward"]
  end

  G1 -.失败.-> ERR["立即返回错误码"]
  G2 -.失败.-> ERR
  G3 -.失败.-> ERR
  IN -.失败.-> ERR
  G4 -.失败.-> ERR
  FZ -.402 / 信用超限.-> ERR

  FW --> CH{"Channel"}
  CH -->|openai_compat| UP["第三方兼容 API"]
  CH -->|self_hosted| INF["自建推理"]
  CH -->|ai_platform| AI["AI 平台 RAG / Agent"]
  AI -->|"内部回打网关，跳过二次 Freeze"| GW

  FW --> OUT["输出安全 · 包装响应流"]
  OUT --> CLIENT["回客户端"]
  FW --> EMIT["终态 Usage Event"]
  EMIT --> KAFKA["Kafka"]
  KAFKA --> METER["计量域"]
  METER --> BILL["计费域 Charge / Release"]
  ORDER["订单域"] -.只通过计费域改账户.-> BILL
  BILL --- PRICE["定价模块 price_plan"]
  BILL --> INV["账单 / 发票"]
```

---

## 3. 客户端与入口

**Client**

- 业务系统、开发者应用、第三方集成
- OpenAI 兼容调用，`Authorization: Bearer sk-…`
- 管理端会话、Super Token / AppKey 不进网关 G1

**Ingress**

- TLS 在反代终止，G1 不再做协议校验
- 可选无会话粘滞分流到多副本网关

---

## 4. API Gateway（弱网关）

只做准入控制与转发。

- 不算价，不执行资金 SQL，不写 `accounts` / `holds` / `ledger`
- 选路成功后同步问询计费域 Freeze，否则会超卖
- `request_id` 贯穿网关、下游、计量、账本
- 无本地会话，密钥明文不进日志
- 配置来自控制面快照，热路径不查业务库

闸门顺序：

`G1 Auth → G2 RateLimit → G2 Quota → G3 Validate → 输入安全 → G4 Route → Freeze → Forward → 输出安全`

任意终态都采集 Usage Event。

---

## 5. 闸门

### G1 鉴权 · Authentication Gate

只验 Token Key 身份。不管钱，不管 TLS。

- `key_prefix` 定位，SHA-256 `key_hash` 比对
- 全局黑名单（IP / Token Key）
- Key 状态、租户状态：仅 `ACTIVE` / `ROTATING` 放行
- IP 白名单（可选，按 Token Key 配置）

| HTTP | 错误码 |
|------|--------|
| 401 | `TOKEN_INVALID` |
| 401 | `TOKEN_EXPIRED` |
| 401 | `TOKEN_FROZEN` |
| 401 | `TOKEN_REVOKED` |
| 401 | `TENANT_INACTIVE` |
| 403 | `IP_NOT_ALLOWED` |
| 403 | `BLACKLISTED` |

### G2 限流与配额 · Rate Limit & Quota Gate

只管量，不管钱。限流是瞬时，配额是周期。

- 多维组合：全局 → 租户 →（模型 / API / 用户）→ Token
- RPM / TPM / QPS / 并发，超限即拒绝
- 周期配额只判断「是否还允许调用」（月度 Token 预算 / Token 包额度）
- 本闸不判断余额、信用额度，不做 freeze / charge

| HTTP | 错误码 |
|------|--------|
| 429 | `RATE_LIMITED`（含 Retry-After） |
| 403 | `QUOTA_EXCEEDED` |

### G3 请求预校验 · Pre-validation Gate

校验请求合法性与模型访问权限。映射不存在不等于渠道故障。

- JSON 结构、必填字段、`max_tokens` / `temperature` / `top_p` 范围
- 快照中无该 `public_model`，或没有任何 enabled 映射 → `MODEL_NOT_FOUND`
- 模型白名单 / 下线
- 协议子集以 chat 为主

| HTTP | 错误码 |
|------|--------|
| 400 | `INVALID_REQUEST` |
| 422 | `VALIDATION_ERROR` |
| 404 | `MODEL_NOT_FOUND` |
| 403 | `MODEL_NOT_AUTHORIZED` |
| 403 | `MODEL_OFFLINE` |

### 输入安全 · Content Safety

位于 **G3 之后、G4 之前**。按租户策略可关。

- 只检查输入（prompt）
- 命中：拦截 / 替换 / 告警

| HTTP | 错误码 |
|------|--------|
| 403 | `CONTENT_BLOCKED` |
| 403 | `CONTENT_RISKY` |

### G4 路由 · Routing & Forwarding Gate

选出健康 Channel。没有可用渠道则不 Freeze、不转发。

- 模型 → 渠道映射；负载均衡：轮询 / 加权 / 最少连接 / 最低延迟
- 健康检查与熔断；有 enabled 映射但健康过滤后为空 → `SERVICE_UNAVAILABLE`
- 渠道类型：`openai_compat` / `self_hosted` / `ai_platform`
- 不改写业务语义，不在本层动账

| HTTP | 错误码 |
|------|--------|
| 503 | `SERVICE_UNAVAILABLE` |
| 503 | `KNOWLEDGE_BASE_UNAVAILABLE` |

### Freeze · 资金预扣

位于 **G4 之后、Forward 之前**。网关只传 tenant、`request_id`、模型、预估 tokens。估额与单价由计费域按已发布 `price_plan` 计算。

- 条件更新可用余额，写 `holds` 与 ledger `HOLD`
- 失败则不转发
- 成功后网关写 hold 心跳；进程崩溃由 sweeper 回收
- Freeze 成功但随后上游不可达：必须 `Release(request_id)`
- AI 平台内部回打网关：跳过二次 Freeze，用量归到父 `request_id`

| HTTP | 错误码 |
|------|--------|
| 402 | `INSUFFICIENT_BALANCE` |
| 403 | `CREDIT_LIMIT_EXCEEDED` |

### Forward

- 直连选中渠道
- 超时、上游异常、AI 平台内部错误按下表返回
- 响应经输出安全后回客户端

| HTTP | 错误码 |
|------|--------|
| 502 | `BAD_GATEWAY` |
| 502 | `AI_PLATFORM_ERROR` |
| 504 | `GATEWAY_TIMEOUT` |

### 输出安全

包装响应流。不能放在 G4 之前，因为此时还没有 completion。

- 检查输出（completion）；流式可截断或替换后再回客户端
- 与输入安全共用策略，执行点不同

| HTTP | 错误码 |
|------|--------|
| 403 | `OUTPUT_BLOCKED` |

---

## 6. 计量采集点

不限于 HTTP 200。超时、断流、上游 5xx、客户端取消仍可能已经消耗 tokens 或 GPU。

- 终态组装 Usage Event：`prompt` / `completion` / `total tokens`，以及 `status_code`、`usage_incomplete`
- 幂等键是 `request_id`；事件里不带 `cost_amount`（金额只在 `ledger`）
- 异步投递 Kafka，不阻塞客户端成功语义
- 计费 Worker 按状态 Charge（有有效用量）或 Release（失败 / 空用量）

---

## 7. 执行目标：Channel

热路径在选出 Channel 后结束。下面不是 Gateway → AI → 推理 → 算力 → 模型的串行四跳。

| 类型 | 路径 | 说明 |
|------|------|------|
| `openai_compat` | Gateway → 第三方兼容 API | 不经过自建 GPU |
| `self_hosted` | Gateway → 自建推理入口 | 模型在引擎内；GPU 由算力域分配给实例 |
| `ai_platform` | Gateway → AI 平台（RAG / Agent） | 编排后回打网关；跳过二次 Freeze |

**AI 平台（可选）**

- PaaS：RAG / Agent 等编排
- 能力生产者，不承载鉴权与账本
- 内部步归父 `request_id`，不单独再 Freeze

**自建推理**

- 协议转换与推理执行
- 不承载业务逻辑，不直接管理 GPU 库存

**算力资源（开通 / 分配域）**

- GPU 池、实例生命周期
- 上报 GPU 时长到计量，不进每请求热路径
- 不承担鉴权、计费、配额、路由

---

## 8. 右侧商业域（异步）

### Kafka

- 消息总线
- 分区键 `tenant_id`，幂等键 `request_id`
- 投递失败不改写客户端成功语义

### 计量域 · Metering Domain

- Usage Event 清洗、聚合、校正
- Token / Compute / Storage / Network 统一计量口径
- 不含金额

### 计费域 · Billing Domain

资金唯一入口。网关、计量、推理都不直接改账户表。

- 同步：Freeze
- 异步：消费清洗后的请求级用量，Charge 或 Release
- 定价是域内模块 `price_plan`（带 version），不是独立微服务
- 金额只在 `accounts` / `holds` / `ledger`

### 订单域 · Order Domain

与计费对等，不挂在计费下游。

- 下单、支付、开通、退订
- 开通与资源绑定（如 GPU 实例）
- 只通过计费域改账户（例如充值），不自建第二套余额

### 账单系统

按账期从 `ledger` 投影账单：费用明细、对账、发票。账单不是第三套账本。

---

## 9. 左侧控制面

与热路径分离：

- 配置快照发布，网关拉取或监听
- `request_id` 追踪、健康、告警、审计
- 观测挂了，转发仍可用

---

## 10. 图底原则

图底框标题为「关键架构原则（V2.3）」。

**弱网关**  
准入 + 转发。不算价、不写账。Freeze 是对计费域的同步问询。

**量与钱分开**  
G2 管量（限流 / 配额）。Freeze 管钱（402 / 信用）。配额与资金各执行一次。

**双链路**  
实时请求同步、低延迟。Charge 走异步消息。以 `request_id` 幂等。商业失败不影响已返回的成功响应。

**Control Plane / Data Plane**  
控制面发配置与观测。数据面承载计量、计费、订单。网关热路径介于两者之间，只做准入与转发。

**闸门顺序**  
G1 → G2 → G3 → 输入安全 → G4 → Freeze → Forward → 输出安全。任一闸门失败即终止。已经 Freeze 的请求必须补偿 Release。

---

## 11. 错误码一览

| 环节 | HTTP | 错误码 |
|------|------|--------|
| G1 | 401 | `TOKEN_INVALID` / `TOKEN_EXPIRED` / `TOKEN_FROZEN` / `TOKEN_REVOKED` / `TENANT_INACTIVE` |
| G1 | 403 | `IP_NOT_ALLOWED` / `BLACKLISTED` |
| G2 | 429 | `RATE_LIMITED` |
| G2 | 403 | `QUOTA_EXCEEDED` |
| G3 | 400 | `INVALID_REQUEST` |
| G3 | 422 | `VALIDATION_ERROR` |
| G3 | 404 | `MODEL_NOT_FOUND` |
| G3 | 403 | `MODEL_NOT_AUTHORIZED` / `MODEL_OFFLINE` |
| 输入安全 | 403 | `CONTENT_BLOCKED` / `CONTENT_RISKY` |
| G4 | 503 | `SERVICE_UNAVAILABLE` / `KNOWLEDGE_BASE_UNAVAILABLE` |
| Freeze | 402 | `INSUFFICIENT_BALANCE` |
| Freeze | 403 | `CREDIT_LIMIT_EXCEEDED` |
| Forward | 502 | `BAD_GATEWAY` / `AI_PLATFORM_ERROR` |
| Forward | 504 | `GATEWAY_TIMEOUT` |
| 输出安全 | 403 | `OUTPUT_BLOCKED` |
