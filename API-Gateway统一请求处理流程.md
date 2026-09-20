# API Gateway 统一请求处理流程（架构级）

> 口径版本 **V2.3**。由 V2.2 架构图校正：与建设路径阶段 01–13 及现网中间件对齐。  
> 现网顺序：`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

**架构要点：** 弱网关准入（不算价、不写账）｜选路后同步 Freeze｜计量与计费异步解耦｜转发目标是 Channel 不是算力层

三面分工，不再用「左控制面 / 右数据面」：

| 面 | 谁 | 干什么 |
|----|----|--------|
| 管理面 Management Plane | Control Plane 进程、管理端 | 登录、能力码、配置快照发布、健康 / 追踪 / 告警 / 审计 |
| 准入面 Admission Plane | API Gateway 热路径 | 鉴权、限流、配额、预校验、输入安全、选路、Freeze RPC、转发、终态采集 |
| 执行面 Execution Plane | Channel（第三方 / 自建推理 / AI 平台） | 执行推理或编排；不感知账户与价格 |
| 领域服务 Domain Services | Metering、Billing、Order | 计量清洗、资金账本、交易开通；**不是 Data Plane** |

算力资源层属于开通 / 分配域，不串进每请求热路径。第三方渠道根本不经过 GPU 池。

---

## 1. 总览

客户端打到入口反代，TLS 在 Ingress 终止。网关无状态处理请求：闸门全部通过且 Freeze 成功后，转发到选中的 Channel。任意终态都发 Usage Event 到 Kafka。计量清洗后，计费域异步 Charge / Release。商业处理失败不改写客户端成功语义。

```mermaid
flowchart TB
  Client["Client 客户端<br/>OpenAI 兼容 Bearer sk-"] --> Ingress["Ingress<br/>TLS 终止"]
  Ingress --> GW["API Gateway 弱网关"]

  subgraph ADM["准入面 · 热路径"]
    GW --> RID["RequestID"]
    RID --> G1["G1 Auth"]
    G1 --> G2["G2 RateLimit + Quota"]
    G2 --> G3["G3 Validate"]
    G3 --> IN["输入安全（可按租户关）"]
    IN --> G4["G4 Route 选出 Channel"]
    G4 --> FZ["Freeze 同步 RPC 计费域"]
    FZ --> FW["Forward"]
  end

  G1 -.失败.-> E1["立即返回错误码"]
  G2 -.失败.-> E1
  G3 -.失败.-> E1
  IN -.失败.-> E1
  G4 -.失败.-> E1
  FZ -.402 / 信用超限.-> E1

  FW --> CH{"Channel 类型"}
  CH -->|openai_compat| UP["第三方兼容 API"]
  CH -->|self_hosted| INF["自建推理引擎"]
  CH -->|ai_platform| AI["AI 平台 RAG / Agent"]
  AI -->|"内部回打网关，跳过二次 Freeze"| GW
  INF --> FW
  UP --> FW

  FW --> OUT["输出安全 · 包装响应流"]
  OUT --> CLIENT["回客户端"]
  FW --> EMIT["终态 Emit Usage Event"]
  EMIT --> KAFKA["Kafka"]
  KAFKA --> METER["计量域 清洗 / 校正"]
  METER --> BILL["计费域 Charge / Release"]
  ORDER["订单域"] -.改账户.-> BILL
  BILL -.-> PRICE["定价模块 price_plan<br/>计费域内，非独立服务"]
```

**图例**

| 图例 | 含义 |
|------|------|
| 请求实时链路（同步） | Ingress → 闸门 → Freeze → Channel → 响应 |
| 商业计费链路（异步 · Kafka） | 终态 Usage Event → 计量 → Charge / Release |
| 输入安全 | G3 之后、G4 之前，可按租户关闭 |
| 输出安全 | 包装响应流，不在路由前拦截 completion |
| 异常终止点 | 任一闸门失败即中止；已 Freeze 则补偿 Release |

管理面独立于热路径：**配置快照发布 → 网关 watch / 短轮询**。观测挂了转发仍可用。

---

## 2. 客户端与入口

**Client**

- 业务系统 / 开发者应用 / 第三方集成
- OpenAI 兼容调用，`Authorization: Bearer sk-…`
- 管理端会话、Super Token / AppKey **不进网关 G1**；管理端只打 Control Plane

**Ingress**

- TLS ≥ 1.2 在反代终止，G1 不再做协议校验
- 生产不对公网开明文
- 可选无会话粘滞分流（多副本网关）

---

## 3. API Gateway（弱网关）

**只做准入控制 + 转发。**

- 不算价、不执行资金 SQL、不写 `accounts` / `holds` / `ledger`
- 「网关不记账」≠「网关不 Freeze」：选路成功后必须同步 RPC 计费域 Freeze，否则超卖
- 生成或复用 `request_id`，贯穿网关 → 下游 → 计量 → 账本
- 无本地会话、不把密钥明文写日志
- 配置全部来自管理面快照；热路径不查业务库

中间件顺序（与现网一致）：

`RequestID → G1 Auth → G2 RateLimit → G2 Quota → G3 Validate → 输入安全 → G4 Route → Freeze → Forward`

Forward 之后：输出安全包装响应流；任意终态 Emit。

---

## 4. 闸门

### G1 鉴权层 · Authentication Gate

只做 Token Key 身份，不管钱、不管协议 TLS。

- Token Key 基础鉴权：`key_prefix` 定位 + SHA-256 `key_hash` 比对
- 全局黑名单（IP / Token Key）
- Key 状态 / 租户状态（仅 `ACTIVE` / `ROTATING` 放行；完整生命周期见阶段 16）
- IP 白名单（可选，基于 Token Key 配置）

**异常返回**

| HTTP | 错误码 |
|------|--------|
| 401 | `TOKEN_INVALID` |
| 401 | `TOKEN_EXPIRED` |
| 401 | `TOKEN_FROZEN` |
| 401 | `TOKEN_REVOKED` |
| 401 | `TENANT_INACTIVE` |
| 403 | `IP_NOT_ALLOWED` |
| 403 | `BLACKLISTED` |

---

### G2 限流与配额层 · Rate Limit & Quota Gate

只管**量**，不管**钱**。限流是瞬时，配额是周期，同层不同职责。

- 多维组合限流：全局 → 租户 →（模型 / API / 用户）→ Token
- RPM / TPM / QPS / 并发，超限即拒绝（细限流见阶段 24）
- 周期配额：月度 Token 预算 / Token 包额度，仅判断「是否还允许调用」
- **不在本闸判断余额、信用额度，不做 freeze / charge**

**异常返回**

| HTTP | 错误码 |
|------|--------|
| 429 | `RATE_LIMITED`（含 Retry-After） |
| 403 | `QUOTA_EXCEEDED` |

---

### G3 请求预校验层 · Pre-validation Gate

校验请求合法性与模型访问权限。映射不存在 ≠ 渠道故障。

- 参数合法性：JSON 结构、必填字段、`max_tokens` / `temperature` / `top_p` 范围
- 快照中无该 `public_model`、或没有任何 enabled 映射 → `MODEL_NOT_FOUND`（404）
- 模型白名单 / 下线（scope）
- 协议子集：chat 为主；completions / embeddings 见阶段 14

**异常返回**

| HTTP | 错误码 |
|------|--------|
| 400 | `INVALID_REQUEST` |
| 422 | `VALIDATION_ERROR` |
| 404 | `MODEL_NOT_FOUND` |
| 403 | `MODEL_NOT_AUTHORIZED` |
| 403 | `MODEL_OFFLINE` |

---

### 输入安全 · Input Content Safety

位于 **G3 之后、G4 之前**。按租户策略可关。

- 只检查输入（prompt）
- 命中规则：拦截 / 替换 / 告警
- 失败开或失败关由策略决定，不默认绑死所有租户

**异常返回**

| HTTP | 错误码 |
|------|--------|
| 403 | `CONTENT_BLOCKED` |
| 403 | `CONTENT_RISKY` |

---

### G4 路由层 · Routing Gate

选出健康 Channel。无可用渠道则**不 Freeze、不转发**。

- 模型 → 渠道映射；负载均衡：轮询 / 加权 / 最少连接 / 最低延迟
- 健康检查与熔断；有 enabled 映射但健康过滤后为空 → `SERVICE_UNAVAILABLE`（503）
- 渠道类型：`openai_compat` / `self_hosted` / `ai_platform`
- 不改写业务语义，不在本层动账

**异常返回**

| HTTP | 错误码 |
|------|--------|
| 503 | `SERVICE_UNAVAILABLE` |
| 503 | `KNOWLEDGE_BASE_UNAVAILABLE` |

---

### Freeze · 资金预扣（同步闸门）

位于 **G4 之后、Forward 之前**。网关只传 tenant / `request_id` / 模型 / 预估 tokens；**估额与单价由计费域按已发布 `price_plan` 计算**。

- 条件更新可用余额，写 `holds` + ledger `HOLD`
- 失败则不转发
- 成功后网关写 hold 心跳；崩溃则 sweeper 回收
- Freeze 成功但随后上游不可达：网关必须 `Release(request_id)`，不得干等 TTL
- AI 平台内部回打网关：跳过二次 Freeze，用量归到父 `request_id`

**异常返回**

| HTTP | 错误码 |
|------|--------|
| 402 | `INSUFFICIENT_BALANCE` |
| 403 | `CREDIT_LIMIT_EXCEEDED` |

---

### Forward · 转发到 Channel

- 直连选中渠道，超时 → `GATEWAY_TIMEOUT`
- 上游异常 → `BAD_GATEWAY`；AI 平台内部错误 → `AI_PLATFORM_ERROR`
- 响应经输出安全后回客户端

**异常返回**

| HTTP | 错误码 |
|------|--------|
| 502 | `BAD_GATEWAY` |
| 502 | `AI_PLATFORM_ERROR` |
| 504 | `GATEWAY_TIMEOUT` |

---

### 输出安全 · Output Content Safety

包装响应流，**不能**放在 G4 之前（此时还没有 completion）。

- 检查输出（completion）；流式可截断 / 替换后再回客户端
- 与输入安全共用策略表，执行点不同

**异常返回**

| HTTP | 错误码 |
|------|--------|
| 403 | `OUTPUT_BLOCKED` |

---

## 5. 计量采集点（任意终态）

不限于 HTTP 200。超时、断流、上游 5xx、客户端取消仍可能消耗 tokens / GPU。

- 终态组装 Usage Event：`prompt` / `completion` / `total tokens`、`status_code`、`usage_incomplete`
- 以 `request_id` 为幂等键；**禁止** `cost_amount`（金额只在 `ledger`）
- 异步投递 Kafka，**不阻塞客户端成功语义**
- 计费 Worker 按状态 Charge（有有效用量）或 Release（失败 / 空用量）
- 小时聚合表 `usage_record` 只做报表，**禁止**用它解 hold

---

## 6. 执行面：Channel，不是三跳栈

热路径在 G4 选出 Channel 后结束分层。下面三块**不是** Gateway → AI → Inference → Compute → Model 的串行跳。

### 渠道类型

| 类型 | 请求怎么走 | 说明 |
|------|------------|------|
| `openai_compat` | Gateway → 第三方兼容 API | 不经过自建 GPU |
| `self_hosted` | Gateway → 自建推理入口（vLLM / SGLang / Triton） | 模型加载在引擎内；GPU 由算力域分配给实例，不是每请求下一跳 |
| `ai_platform` | Gateway → AI 平台（RAG / Agent） | 编排后回打网关走普通渠道；跳过二次 Freeze |

### AI 平台（可选路由目标）

- PaaS 能力：RAG / Agent / 微调等
- 「能力生产者」，非「计费执行者」；不承载鉴权与账本
- 内部步只采集、归父 `request_id`；禁止内部步独立 Emit 再 Freeze

### 自建推理（渠道内部）

- 协议转换与推理执行
- 不承载业务逻辑，不直接管理 GPU 库存

### 算力资源（开通 / 分配域）

- GPU 池、实例生命周期、多集群
- 上报 GPU 时长等到计量，**不进每请求热路径**（每请求抢卡见阶段 30）
- 不承担鉴权 / 计费 / 配额 / 路由

模型权重在推理引擎中，不再单独画成热路径上的「模型层」。

---

## 7. 异步商业链路

### Kafka

- 唯一消息总线（不并列 RabbitMQ）
- 分区键 `tenant_id`；幂等键 `request_id`
- 投递失败不改写客户端成功语义

### 计量域 · Metering Domain

- Usage Event 清洗 / 聚合 / 校正，请求级 1:1 后再汇总
- Token / Compute / Storage / Network 统一计量口径
- **不含金额**

### 计费域 · Billing Domain

资金唯一入口。网关、计量、推理都不得 `UPDATE` 账户表。

- 同步：Freeze
- 异步：消费清洗后的请求级 `usage_event` → Charge / Release
- 定价是**域内模块** `price_plan`（带 version，发布后只追加），不是独立微服务，不恢复 `pricing_config`
- 问价不产资金流水；金额只在 `accounts` / `holds` / `ledger`

### 订单域 · Order Domain（与计费对等）

- 下单 / 支付 / 开通 / 退订
- 开通与资源绑定（GPU 实例）
- 只通过计费域改账户（如充值 `TOPUP`），不自建第二套余额

### 账单 / 发票

按账期从 `ledger` 投影 `billing_record`，费用明细 / 对账 / 发票。账单不是第三套账本。

---

## 8. 管理面

与热路径分离的 Control Plane 进程：

- 配置快照版本写入并 PUBLISH；网关 watch，短轮询兜底
- `request_id` 追踪、健康、告警、审计只追加
- 能力码渲染管理端；无码不出现菜单
- 观测挂了，转发仍可用

---

## 9. 关键架构原则

**弱网关**  
准入 + 转发。不算价、不写账。Freeze 是对计费域的同步问询，不是网关自己做会计。

**量与钱分开**  
G2 管量（限流 / 配额）。Freeze 管钱（402 / 信用）。配额与资金各执行一次，禁止在 RoutePicker 里查余额。

**双链路**  
实时请求同步、低延迟。Charge 只走 Kafka Worker。以 `request_id` 幂等。商业失败不影响已返回给客户端的成功。

**三面 + Channel**  
管理面发配置；准入面守门；执行面是渠道。算力与订单不串进热路径。

**闸门顺序**  
G1 → G2 → G3 → 输入安全 → G4 → Freeze → Forward → 输出安全。任一闸门失败即终止；已 Freeze 必须补偿 Release。

---

## 10. 错误码一览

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

---

## 11. 相对 V2.2 改了什么

| V2.2 | 现口径 |
|------|--------|
| 网关禁止 freeze / charge | 网关不记账；Route 后必须同步 Freeze，Charge 仍异步 |
| G2 含余额 / 402 | G2 只限流 + 配额；402 在 Freeze |
| 输入+输出安全都在 G4 前 | 输入在 G4 前；输出包装响应流 |
| 左控制面 / 右数据面 | 管理面 / 准入面 / 执行面；计费是领域服务 |
| AI → 推理 → 算力 → 模型四跳 | 转发到 Channel；算力属开通域 |
| 仅 HTTP 200 采集 | 任意终态 Emit，含 `usage_incomplete` |
| 定价 / 订单挂在计费下游；Kafka 或 RabbitMQ | 定价是计费域内模块；订单与计费对等；只 Kafka |
| G1 做 TLS；客户端 Super Token | TLS 在 Ingress；G1 只验 `sk-` Key |
