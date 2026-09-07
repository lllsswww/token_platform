# 数据中心 Token 运营平台 — 技术实现文档

- 版本：V1.0
- 依据需求：数据中心 token 运营平台-需求文档15（V2.2，2026-09-04）
- 定位：研发可执行技术设计；术语与架构严格遵循需求文档 V2.2（Token 三层模型、四道闸门、Control Plane / Data Plane 解耦、业务层五域、计量/计费/账单职责分层）

---

# 一、总体技术架构

## 1.1 架构分层

系统按需求文档 3.1 分层：Client → API Gateway →（可选）AI 平台层 → 推理服务层 → 算力资源层 → 模型层；业务层（领域服务）与 API Gateway 同属 Control Plane，并行承载商业逻辑；管理端（Management Plane）独立并行。

| 层 | 职责（技术边界） | 技术实现 | 有状态 | 与上下游通信 |
|----|----------------|---------|--------|------------|
| Client | 请求发起方，携带 `Authorization: Bearer sk-xxx` 调用 OpenAI 兼容接口 | OpenAI SDK / 任意 HTTP 客户端 | 无 | HTTPS → Gateway（/v1/*） |
| API Gateway | 请求准入控制层（Admission Control Layer）：G1 鉴权、G2 限流+配额校验、G3 请求预校验、内容安全环节、G4 路由转发、Usage Event 采集、日志审计；统一接入入口（含售卖/开通请求接入） | Go 1.22 + gin，四道闸门以中间件流水线实现；Kong/ALB 仅做 TLS 终结与基础分流，业务闸门不下沉 | 无状态（限流计数/配额/Token 元数据/健康渠道全部外置 Redis） | 对外 HTTP(S)；对内 HTTP 转发推理服务层/AI 平台层（标准 OpenAI 格式，携带 X-Target-Channel/X-Channel-Key）；经领域服务 RPC 调用业务层（资金预扣等）；异步投递 Kafka |
| AI 平台层 | RAG（知识库/向量检索/混合检索）、Agent 多步骤编排、模型微调、Prompt 编排、工具调用；是「用量产生者」不是「计量执行者」 | Python 3.12 + FastAPI + LangGraph（Agent 编排）+ Milvus（向量库）+ PostgreSQL（知识库元数据）；无状态水平扩展 | 无状态 | 接收 Gateway 转发的能力请求；HTTP 调用推理服务层执行推理 |
| 推理服务层 | 推理调度入口、推理任务编排、模型推理执行（预填充/解码）、协议转换、KV Cache/Prefix Cache 管理；不做鉴权/限流/配额/计费/路由 | vLLM（主推理引擎，Prefix Cache 原生支持）+ SGLang/Triton（备选）+ LiteLLM（可选适配组件，仅协议转换与转发） | 弱状态（KV Cache 按实例亲和） | 接收 Gateway/AI 平台层标准 OpenAI 请求；gRPC 调用算力资源层完成 GPU 资源分配；转发后端模型原生协议 |
| 算力资源层 | GPU 资源池管理、GPU 实例分配/隔离/弹性伸缩、容器/实例生命周期管理、多集群管理、GPU 时长计量采集上报；不承担任何业务逻辑 | Kubernetes + NVIDIA GPU Operator + Kueue（配额队列调度）+ 自研资源管理服务（Go，gRPC 接口）；集群元数据存 etcd | 有状态（集群/资源池/实例元数据） | gRPC 对推理服务层暴露 ResourceAllocate/Release/Query API；向 Gateway 计量数据接入点上报 GPU 时长计量数据 |
| 模型层 | 自建 vLLM/SGLang 服务、第三方 OpenAI 兼容 API、自定义渠道 | 渠道配置驱动（channel 表） | - | 原生推理协议 |
| 业务层（领域服务） | 计量域/计费域/定价域/交易域/资源域五域；承载计费引擎、定价中心、订单、套餐、充值、账单、对账、资源开通等全部商业逻辑；不参与请求实时转发 | Go（与网关同栈，降低多语言成本；DDD 六边形架构，gRPC 对内暴露领域服务；资金操作依赖 MySQL 单库事务） | 有状态（业务库） | API Gateway/管理端经 gRPC/HTTP 调用；消费 Kafka（计量/计费）；定时任务（Billing Job、sweeper、对账） |

**关键边界（研发约束，来自需求 3.3）：**
- 所有请求准入控制逻辑只允许出现在 API Gateway，禁止下沉至 AI 平台层/推理服务层/算力资源层。
- 资金预扣（freeze）、实际扣费（charge）、ledger 写入唯一发生在业务层计费域；API Gateway 仅经领域服务调用完成准入判定，不直接操作资金。
- 算力资源层不对外提供业务 API；推理服务层无任何业务逻辑。
- 实时链路与商业链路完全解耦：Gateway 只做采集与投递，聚合/计费/出账全部异步。

## 1.2 核心技术选型

| 模块 | 技术选型 | 说明 |
|------|---------|------|
| API Gateway | Go 1.22 + gin（自研四道闸门流水线） | 满足 P99 <5ms 业务处理延迟、单节点 ≥5000 QPS；无第三方网关承载业务逻辑 |
| 网关接入 | Nginx / ALB（TLS 终结、HSTS、基础分流） | TLS ≥1.2，强制 HTTPS |
| 缓存 | Redis 7 Cluster（3 主 3 从，读写分离） | 限流计数、Token 元数据、配额计数、黑名单、健康渠道列表、hold 心跳；Lua 脚本保证原子性 |
| 消息队列 | Kafka 3.x（3 broker，副本因子 3，topic 分区 12） | Usage Event 异步投递；分区键 tenant_id，保证同租户顺序；支持重放与死信 |
| 业务数据库 | MySQL 8.0（主从复制 + 读写分离） | 核心业务表；accounts/holds/ledger 资金类写操作强制走主库单事务 |
| 日志审计 | Elasticsearch 8 + Filebeat + ILM 冷热分层 | 请求日志/审计日志全量落 ES，留存 ≥180 天 |
| 配置中心 | Nacos（或 etcd） | 限流阈值、路由策略、渠道权重、内容安全规则热更新，秒级同步 Gateway 实例 |
| 链路追踪 | OpenTelemetry + Jaeger | request_id ↔ trace_id 映射，贯穿五层 |
| 指标监控 | Prometheus + Grafana + Alertmanager | 每层 QPS/延迟 P99/错误率/Token 吞吐/GPU 利用率 |
| 推理服务层 | vLLM（主）+ SGLang/Triton + LiteLLM（可选） | Prefix Cache 复用、TP/PP 模型并行 |
| AI 平台层 | Python + FastAPI + LangGraph + Milvus | RAG 向量检索、Agent 编排、工具调用 |
| 算力资源层 | Kubernetes + NVIDIA GPU Operator + Kueue | GPU 调度、资源队列、实例生命周期 |
| 业务层 | Go（DDD 六边形）+ MySQL 事务 + Kafka Consumer Group | 五域独立部署、独立伸缩 |
| 支付 | PSP 适配层（预留 SDK 接口，HMAC 签名回调） | 充值/支付/对账补单 |
| 内容安全 | 自研敏感词引擎（AC 自动机/Double-Array Trie）+ 正则规则 + 可选 AI 审核 | 词库热更新，命中延迟 <1ms |
| 文件/对象存储 | MinIO / 云 OSS | 请求日志脱敏体、KYC 证件材料、知识库文件 |

---

# 二、核心链路实现

## 2.1 请求处理链路（实时链路）

### 链路拓扑

- 直接推理：`Client → API Gateway → 推理服务层 → 算力资源层 → 模型层`（跳过 AI 平台层，低延迟）
- Agent/RAG：`Client → API Gateway → AI 平台层 → 推理服务层 → 算力资源层 → 模型层`（必须经 AI 平台层编排）

### Gateway 内四道闸门执行顺序

请求进入后按严格顺序执行，任一环节失败即终止并返回对应错误码：

```
入口: 生成 request_id(UUID/雪花) → 注入 X-Request-Id
G1 鉴权: HTTPS/TLS≥1.2 校验 → 全局黑名单(Redis Set) → key_prefix 定位 → SHA-256 → token:{hash} 命中 → Key 状态(ACTIVE/ROTATING 放行) → 租户状态(active) → IP 白名单(CIDR)
G2 限流+配额: 多维限流(全局→租户→多维子限流→Key×Model, RPM/TPM/QPS/并发逐维检查) → 配额准入(月度预算/余额/信用额度) → 配额预扣(Redis 原子)
    ↓ 同步调用业务层计费域: 资金预扣 freeze(cost_est, 条件更新, 返回 hold_id)
G3 预校验: 请求体 JSON/参数范围校验 → model 存在性 → scope(模型白名单) → 功能开关(SSE/函数调用/多模态)
内容安全环节: prompt 敏感词/正则/合规检测(拦截/替换/告警), 输出检测(可配置)
G4 路由转发: 模型→渠道映射 → 健康过滤 → 熔断过滤 → 负载均衡选渠道 → 转发(标准 OpenAI 格式)
推理执行 → 响应返回(HTTP 200) → 采集 Usage → 异步投递 Kafka → 失败回退预扣配额
```

### 每步核心逻辑与关键技术点

| 环节 | 做什么 | 核心逻辑 | 关键技术点 |
|------|--------|---------|-----------|
| G1 鉴权 | 确认身份与来源合法 | key_prefix（sk- 后 12 位）命中候选 → 完整 Key SHA-256 与 `token:{hash}` 比对；缓存未命中回源 MySQL 并回写（EX 86400） | 缓存命中鉴权 <1ms；状态变更主动删缓存（吊销/冻结/轮换秒级生效）；key_prefix 建索引缩小比对范围 |
| G2 限流 | 控制瞬时流量 | 多规则并行命中：任意维度超限即 429；限流计数 Redis Lua 原子自增 | 滑动窗口（ZSET）+ 令牌桶（Lua）；`Retry-After` 响应头 |
| G2 配额 | 控制长期用量 | Redis 配额预扣（按 max_tokens 预估）→ 完成后多退少补 | `quota:{level}:{id}:{month}` 计数；月度重置定时任务 |
| G2 资金预扣 | 保证不超卖 | 调用计费域 freeze：`UPDATE accounts SET frozen_credit=frozen_credit+?, available_credit=available_credit-? WHERE id=? AND (available_credit-frozen_credit)>=?` | affected_rows==1 才放行；写 holds（hold_id/expire_at=now+120s）；失败 402 |
| G3 预校验 | 校验请求合法性与模型权限 | JSON Schema 校验 + 参数范围（max_tokens/temperature/top_p）+ model 注册表 + scope 白名单 | 400/422/404/403 分类错误码 |
| 内容安全 | 输入输出合规 | AC 自动机多模式匹配敏感词库 + 正则（手机号/证件号）+ 可选 AI 审核；平台词库 → 租户词库叠加，严格档优先 | 词库常驻内存，热更新 <5s；检测 <1ms 不阻塞主链路 |
| G4 路由 | 选择目标渠道 | 按 model 查 channel_model_mapping 获取渠道列表 → 过滤不健康/熔断渠道 → 按策略（轮询/加权/最少连接/最低延迟）选渠道 | 健康检查 10s 周期（HTTP 探活 + 错误率/P99 指标）；熔断 30s + 半开探测；权重按模型配置 |

### 推理侧转发契约

- Gateway → 推理服务层：`POST /v1/chat/completions`，标准 OpenAI 格式，Header 携带 `X-Target-Channel`、`X-Channel-Key`、`X-Request-Id`。
- 超时：Gateway → 推理 60s（默认，超时 504）；AI 平台层编排超时 120s。
- 流式（SSE）：透传 + 转换，流结束后按最终 usage 采集。
- 重试：Gateway 自动重试请求标记 `is_retry=true`，不计费、配额按失败回退。

## 2.2 计量计费链路（异步链路）

### 链路定义（严格遵循需求 5.10）

```
API Gateway(计量数据接入点采集) → Kafka → 计量域(聚合/清洗/归一) → 计费域(按周期汇总出账) → 账单系统
```

- 采集侧：请求完成（HTTP 200）后提取 usage，组装 Usage Event 投递 Kafka topic `usage-event`；非 200 与 `is_retry=true` 不投递。
- 计量域：消费事件 → 清洗（补字段、校验）→ 按租户/模型/渠道维度聚合 → 写 usage_record / usage_event → 产出统一计量数据。
- 计费域：Billing Worker 消费计量数据 + 请求完成结算时已写入的 ledger（type=CHARGE）→ 按计费周期汇总 → 生成 billing_record → 触发对账任务。
- 账单系统：账单状态机（unbilled→billed→paid→overdue），费用明细四类拆分（Token/Compute/Storage/Network）。

### Usage Event 结构（Kafka 消息体）

```json
{
  "request_id": "req_9f8e7d6c5b4a3210",   // 幂等键，全链路唯一
  "tenant_id": 10086,
  "token_id": 10001,
  "model": "gpt-4",
  "channel_id": 3,
  "token_usage": {
    "prompt_tokens": 120,
    "completion_tokens": 80,
    "reasoning_tokens": 30,
    "tool_call_tokens": 10,
    "total_tokens": 240,
    "cache_hit_tokens": 60,
    "cache_write_tokens": 60
  },
  "compute_usage": 0.021,                 // GPU 小时，算力资源层上报
  "storage_usage": { "kv_cache": 0.5, "log": 0.1, "embedding": 0.0 },
  "network_usage": 0.0042,                // GB，Token 折算，仅规划归因不计费
  "billing_mode": "pay_as_you_go",
  "is_retry": 0,
  "status_code": 200,
  "latency_ms": 380,
  "created_at": "2026-09-07T10:30:00+08:00"
}
```

### 幂等设计（request_id）

- 消费前双重去重：① Redis `SADD billing:processed:{request_id}`（带 EX 防无限增长，SETNX 判断首见）；② 数据库唯一索引 `usage_record.request_id` / `ledger.request_id`。
- 重复投递/重复消费直接跳过；去重失败记录计费异常并进重试/人工核查队列。
- 幂等覆盖采集、投递、消费、出账全链路；支付回调以 payment_no、KYC 回调以 kyc_provider_ref、开通任务以 provisioning_id 各自幂等（idempotency_record 统一记录）。

### 两阶段计费（预扣 + 结算）

| 阶段 | 动作 | 实现 | 数据 |
|------|------|------|------|
| 预扣 freeze（同步） | 准入后按 cost_est 冻结资金 | 条件更新 accounts（乐观防超卖）+ 写 holds(status=ACTIVE, expire_at=now+120s) + 写 ledger(HOLD)，同一 DB 事务 | cost_est = input_p_in + max_output_p_out × 1.2（非流式）/ MAX_OUTPUT_CAP × p_out × 1.2（流式） |
| 实际扣费 charge（结算时） | 请求完成按 cost_real 扣减 | 同一事务：释放冻结（frozen_credit -= cost_est）、落地扣减（available_credit -= cost_real）、holds 置 RELEASED 回写 cost_real、写 ledger(CHARGE) | cost_real = 输入×单价 + 输出×单价 + 推理×单价 + 工具×单价（缓存计费/峰谷按对应单价）；恒 ≤ cost_est |
| 差额释放 release | 多退少补 | 随结算事务释放 release = cost_est - cost_real 回 available_credit，写 ledger(RELEASE) | 失败/中断由 sweeper 按已确认 usage 或 0 回收 |

- 占额回收器（sweeper）：定时扫描 `holds WHERE status=ACTIVE AND expire_at < NOW()`，按 `hold:heartbeat:{hold_id}` 心跳判断 worker 假死；回收写 ledger 留痕。
- 红线（实现时必须满足）：资金操作禁止先 SELECT 再 UPDATE；占额/扣减/ledger 同一事务；占额必须 TTL+回收器；SSE 断连按已确认 output_tokens 结算；对账失败必须告警。

---

# 三、模块级技术实现

## 3.1 API Gateway

### （1）鉴权模块（G1）

- **技术**：SHA-256 + Redis + MySQL 回源。
- **实现流程**：
  1. 提取 `Authorization: Bearer {key}`，按 `key_prefix`（sk- 后 12 位）在 Redis/MySQL 定位候选 Token 记录（前缀索引，缩小比对集）。
  2. 对完整 Key 计算 SHA-256，与 `token:{hash}` 缓存的 key_hash 比对；缓存未命中回源 `token` 表唯一索引并回写缓存（EX 86400）。
  3. 校验 Key 状态（仅 ACTIVE / ROTATING 放行；PENDING 首次成功调用自动置 ACTIVE）、租户状态（active/grace_period 放行，suspended 拒绝）、IP 白名单（CIDR 匹配）。
- **缓存策略**：状态变更（吊销/冻结/解冻/轮换/配置修改）主动 `DEL token:{hash}` + 黑名单同步；Gateway 启动时批量预热活跃 Key。
- **并发安全**：Redis 单线程 + Lua，无需分布式锁。

### （2）限流模块（G2）

- **技术**：Redis Lua 脚本（原子性）+ 滑动窗口（全局层）/ 令牌桶（Token 层）/ 权重限流（Model 层）。
- **多维限流 Key 设计**（维度 × 指标 × 时间窗）：

```
rate_limit:global:rpm:{minute}                          # 全局
rate_limit:{tenant_id}:rpm:{minute}                     # 租户
rate_limit:{tenant_id}:{model}:rpm:{minute}             # Tenant×Model
rate_limit:{tenant_id}:{api}:rpm:{minute}               # Tenant×API
rate_limit:{tenant_id}:{user_id}:rpm:{minute}           # Tenant×User
rate_limit:{token_id}:rpm:{minute}                      # Token Key
rate_limit:{token_id}:{model}:rpm:{minute}              # Key×Model（重点）
# 同构扩展 :tpm: / :qps: / :concurrency:；Value=计数器，EX=120
```

- **实现**：滑动窗口用 ZSET（score=时间戳，ZREMRANGEBYSCORE 清过期 + ZCARD 计数，Lua 原子）；令牌桶用 Hash 存 token 数+last_refill，Lua 补令牌。实际生效阈值为租户层与 Key 层取更严格者（min）。
- **多规则并行命中**：任一维度超限即 429，返回 `Retry-After` 与 `X-RateLimit-*` 头；RPM/TPM/QPS/并发独立计数。
- **降级**：拒绝（默认）/排队（缓冲队列）/降级模型（高成本→低成本）；按维度可配置。
- **热更新**：阈值存 Nacos，变更广播 + 本地缓存失效，秒级生效。

### （3）配额模块（G2）

- **实现**：预扣 + 事后修正。
  1. 准入：校验月度预算/Token 包余额/预付费余额/信用额度；Redis 原子预扣（Lua：`DECRBY` 与余额比较）。
  2. 完成后修正：按真实 usage（prompt+completion+reasoning+tool_call）`INCRBY` 回补（流式请求在 SSE 结束后修正）。
  3. 失败回退：非 200 或客户端断连，预扣全额回退。
- **Redis Key**：`quota:{level}:{id}:{month}`，EX 约 45 天；每 5 分钟异步持久化到 DB，Redis 故障从 DB 恢复。
- **月度重置**：每月 1 日 0 点定时任务清零计数器。
- **预警**：用量达 80%/90% 触发通知中心（站内信/邮件/飞书）。
- **与资金预扣的关系**：Token 配额扣减（Gateway 配额模块）与资金冻结（计费域）并行独立执行，互不构成双重扣减；同一请求只各扣一次。

### （4）路由模块（G4）

- **实现**：
  1. 模型→渠道映射：`channel_model_mapping` 表（多对多，含上游模型名映射）。
  2. 健康过滤：每 10s 探活所有渠道（HTTP 探活 + 指标探活：错误率/P99），`healthy_channels:{model}` 缓存 30s。
  3. 熔断：错误率 >50% 熔断 30s，半开状态放少量探测流量，恢复自动回切。
  4. 负载均衡：轮询（默认）/加权轮询（权重比例）/最少连接（活跃连接数）/最低延迟（近期 P99），按模型配置。
- **转发**：携带 `X-Target-Channel` / `X-Channel-Key`（渠道密钥从 KMS 解密后注入，AES-256 加密存储）。

## 3.2 业务层（Domain Services，DDD）

五个领域服务独立部署，gRPC 暴露能力，经 Kafka 消费异步数据，共享 MySQL 但按领域分库分表（账务/交易/资源分库）。

### 计量域（Metering Domain）

- **职责**：消费 Usage Event，聚合/清洗/归一，产出统一计量数据（计费唯一输入）。
- **核心表**：usage_event、usage_record、带宽采样表（bandwidth_sample）。
- **核心流程**：Kafka 消费 → request_id 幂等去重 → 清洗（补 sku_code/price_version）→ 写 usage_event → 按租户/模型/渠道/资源品类聚合写 usage_record → 产出计量结果。
- **技术实现**：Go + Kafka Consumer Group（分区键 tenant_id 保序）；聚合用 Flink 可选（量级小时 Consumer 内聚合即可）；Network 带宽按 5 分钟采样窗口聚合（支撑 95 峰值）。

### 计费域（Billing Domain）

- **职责**：统一计费引擎、两阶段计费（freeze/charge/release）、账单生成、对账。
- **核心表**：accounts、holds、ledger、billing_record、pricing_config（价格快照）。
- **核心流程**：
  1. 预扣 freeze（同步 RPC，见 2.2）；结算 charge+release（请求完成时，同事务写 ledger）。
  2. Billing Worker 按周期汇总 `ledger WHERE type=CHARGE` 生成 billing_record（费用明细四类拆分）。
  3. 对账任务：usage 汇总 == ledger charge 汇总 == billing_record 金额，差异 >0.01 元标记 mismatched 并告警。
- **技术实现**：计费引擎为纯函数 `Charge(usage_event, price_snapshot, peak_valley_flag) → cost_real`，定价读取价格版本快照（pricing_version），保证历史账单可追溯；金额 Decimal 计算，最终精确到 0.01 元；扣减顺序：赠送额度 → 套餐额度 → 现金余额。

### 定价域（Pricing Domain）

- **职责**：SKU 定义、定价规则（按量/阶梯/折扣/峰谷）、价格版本管理。
- **核心表**：resource_sku、price_plan、pricing_config、peak_valley_price、exchange_rate。
- **核心流程**：价格变更 → 生成新版本（effective_from/effective_to）→ 计费引擎按生效时间取快照；汇率定时同步（央行中间价/第三方 API）。
- **技术实现**：价格读取带版本号（pricing_version 字段）；峰谷计价按请求时刻匹配时段单价（工作日 9:00-12:00/14:00-18:00 高峰，其余及周末低谷，低谷=高峰 50%）。

### 交易域（Order Domain）

- **职责**：订单生命周期（新购/续费/变配/退订）、支付对接、充值、套餐订阅、开通联动。
- **核心表**：order、order_item、payment_record、recharge 记录、provisioning_job。
- **核心流程**：下单（校验 SKU/库存/配额/客户等级）→ 支付（PSP 回调 HMAC 验签 + payment_no 幂等）→ 支付成功触发 provisioning → 开通完成订单置 active。
- **技术实现**：支付回调「记录 → 幂等校验 → 入账」同事务；PSP 成功但回调丢失由对账补单任务主动轮询；Saga 补偿（订单状态回滚、退款原路返回）。

### 资源域（Resource Domain）

- **职责**：资源实例生命周期、SKU/套餐资源绑定关系维护、开通编排。
- **核心表**：resource_sku、resource_instance、resource_binding、bundle_resource_mapping、compute_pool、storage_policy、network_policy。
- **核心流程**：provisioning 编排（解析 SKU → 创建实例 → 绑定校验 → ACTIVE）；绑定校验失败返回 BUNDLE_BINDING_VIOLATION 并回滚；GPU 实例强制绑定网络+存储。
- **技术实现**：Saga 编排（每步含 compensate 动作），provisioning_id 幂等，失败逆序回滚。

## 3.3 推理服务层

- **技术**：vLLM（主）+ SGLang/Triton + LiteLLM（可选适配）。
- **请求转发**：接收标准 OpenAI 格式 → 协议转换（模型原生协议）→ 转发目标渠道；SSE 流式透传+转换；结果转标准 OpenAI 格式返回。
- **KV Cache 管理**：vLLM 原生 Prefix Cache（RadixAttention）实现前缀复用；缓存计费三态（写入/命中/未命中）由 Gateway 依据响应 usage 与缓存命中字段采集；KV Cache 按实例亲和（弱状态），可外置（如 vLLM 与 GPU 实例同调度）。
- **调度**：根据请求（模型/并发）选择算力资源，经 gRPC 调算力资源层 ResourceAllocate 获取 GPU 实例；多实例负载分担，TP/PP 模型并行。
- **健康检查**：GPU 利用率、队列深度、推理延迟上报 Prometheus，异常实例自动摘除。

## 3.4 算力资源层

- **技术**：Kubernetes + NVIDIA GPU Operator + Kueue。
- **GPU 调度**：Kueue 管理 LocalQueue/ClusterQueue（按租户/资源池配额），支持抢占与优先级；GPU 实例以 Pod/StatefulSet 交付，device plugin + MIG 支持实例切分。
- **实例生命周期**：创建（ResourceAllocate → 调度 → 拉起推理 Pod）→ 运行（健康监控）→ 销毁（Release → 回收 GPU）；状态机（CREATING/RUNNING/SUSPENDED/RELEASED/FAILED）与 provisioning_job 联动。
- **多集群**：Cluster API 或自研多集群网关纳管多个 K8s 集群，按资源池路由分配。
- **计量采集**：按实例采集 GPU 时长（运行时长 × 卡数），定时上报 Gateway 计量数据接入点（不进 Kafka，走内部 API 或直写计量域）。
- **绑定感知**：实例交付时校验 network/storage 绑定（resource_binding），未满足不予交付。

## 3.5 AI 平台层

- **技术**：Python + FastAPI + LangGraph + Milvus + PostgreSQL。
- **RAG**：文档上传 → 切片（按 chunk 大小/重叠）→ embedding 向量化 → 写入 Milvus 集合（tenant_id 分区隔离）；检索为向量 + 关键词混合（RRF 融合），返回引用溯源。
- **Agent 编排**：LangGraph 状态图定义工作流（步骤/条件/循环），每个 Step 独立调用推理（逐 Step 计量），步骤上限 max_steps（默认 20，超限 AGENT_STEP_LIMITED）；工具调用经注册表 + JSON Schema 参数校验执行，结果回填模型继续推理。
- **工具调用**：工具注册表（tool 表），Function Calling 参数 Schema 校验；工具产生的 Token 消耗由 Gateway 计量接入点统一采集（AI 平台层不计量）。
- **微调**：任务队列（pending→training→evaluating→succeeded/failed），LoRA 训练（PEFT），产物模型注册到 model 表后经渠道接入推理。
- **计费边界**：AI 平台层不鉴权、不计费、不计量，仅编排与调用。

---

# 四、数据模型设计

## 4.1 核心表（MySQL，字段设计）

### token（Token Key 表）

| 字段 | 类型 | 约束 | 说明 |
|------|------|------|------|
| id | bigint | PK 自增 | |
| token_key | varchar(64) | 唯一索引 | key_hash（SHA-256），仅存哈希 |
| token_prefix | varchar(16) | 索引 | sk- 后 12 位，快速定位 |
| tenant_id / user_id | bigint | 索引 | 归属 |
| status | varchar(20) | | pending/active/frozen/expired/revoked/rotating |
| model_whitelist | json | | scope，NULL=继承租户 |
| rpm_limit / tpm_limit | int | | 0=继承 |
| monthly_budget | bigint | | 0=不限 |
| ip_whitelist | varchar(512) | | CIDR 逗号分隔 |
| expire_at / last_used_at | datetime | | 过期时间 / 最后使用 |

### usage_record（用量记录表）

| 字段 | 类型 | 约束 | 说明 |
|------|------|------|------|
| id | bigint | PK | |
| request_id | varchar(64) | 唯一索引（幂等键） | 全链路 ID |
| tenant_id / token_id / channel_id | bigint | 索引 | |
| model | varchar(64) | | |
| prompt_tokens / completion_tokens / reasoning_tokens / tool_call_tokens / total_tokens | int | | 多维 Token 口径 |
| step_count / tool_call_count | int | | Agent 结构 |
| cost_amount | decimal(12,4) | | 费用（含四类拆分字段 token_cost/compute_cost/storage_cost） |
| status_code / latency_ms / is_retry / source_ip | | | 状态/耗时/重试/来源 |
| created_at | datetime | 索引 | 按计费周期归属 |

### billing_record（账单表）

| 字段 | 类型 | 约束 | 说明 |
|------|------|------|------|
| id | bigint | PK | |
| bill_no | varchar(32) | 唯一索引 | |
| tenant_id | bigint | 索引 | |
| billing_cycle / period_start / period_end | | | 周期 |
| token_cost / compute_cost / storage_cost / network_cost / total_amount | decimal(12,4) | | 四类明细 + 汇总 |
| status | varchar(20) | | unbilled/billed/paid/overdue |
| invoice_status / reconciliation_status | varchar(20) | | 发票/对账状态 |

### 资金三表（两阶段计费核心）

**accounts**：account_id（唯一）、tenant_id、currency、available_credit、frozen_credit、credit_limit、status、version（乐观锁）。
**holds**：hold_id（唯一）、account_id、tenant_id、request_id（幂等）、cost_est、cost_real、status（ACTIVE/RELEASED/EXPIRED）、expire_at（now+LOCK_TTL）。
**ledger**：account_id、tenant_id、request_id（幂等，索引）、hold_id、type（HOLD/CHARGE/RELEASE）、amount、currency、input/output_tokens、status（confirmed/compensated）。

### 资源/经营表（按需求 8.5-8.7）

- resource_sku（resource_type/sku_code 唯一/spec_json/billing_mode/status）
- resource_instance（instance_id 唯一/provisioning_id/sku_code/status/bound_instance_ids）
- resource_binding（instance_id/bind_type/bind_instance_id/bind_rule/product_form）
- bundle / bundle_item（套餐 + SKU 项 + binding_rule）
- bundle_resource_mapping（source_sku_id/target_sku_id/relation_type must_bind/binding_rule）
- order / order_item（order_no 唯一/状态机/contract_months；sku_id/unit_price/resource_instance_id）
- price_plan / pricing_config / peak_valley_price / exchange_rate
- provisioning_job（provisioning_id 唯一/plan_json/status/rollback_reason/retry_count）
- payment_record（payment_no 唯一/recharge_no/psp/status/callback_received/settled）
- idempotency_record（idem_key 唯一/idem_type/biz_status/request_body_hash）
- kyc_record（provider_ref 唯一幂等/status/retry_count）

## 4.2 Redis 数据结构

| Key | 结构 | Value | TTL | 用途 |
|-----|------|-------|-----|------|
| token:{hash} | String(JSON) | Token 元数据 | 86400s | 鉴权缓存，状态变更主动失效 |
| rate_limit:{维度}:{metric}:{minute} | String/ZSET | 计数器 | 120s | 多维限流（滑动窗口用 ZSET） |
| token_bucket:{维度}:{metric} | Hash | tokens+last_refill | 随窗口 | 令牌桶 |
| quota:{level}:{id}:{month} | String | 已用 Token | ~45 天 | 配额计数 |
| healthy_channels:{model} | String(List) | 渠道 ID 列表 | 30s | 健康渠道缓存 |
| blacklist:ip / blacklist:token | Set | 黑名单 | 永久 | G1 黑名单热更新 |
| hold:heartbeat:{hold_id} | String | worker 心跳时间戳 | 120s | sweeper 假死判断 |
| billing:processed:{request_id} | String(SETNX) | 1 | 24h | 计费幂等去重 |

## 4.3 Usage Event 结构

见 2.2（Kafka 消息体 JSON）；落库为 usage_event 表（request_id 唯一索引幂等、token_usage json、compute_usage、storage_usage json、network_usage、billing_mode、resource_id、sku_code、price_version、cost_amount、status：collected/billed/reconciled）。

---

# 五、关键技术方案

## 1. 限流算法设计（多级限流）

- **分层选型**：全局层滑动窗口（整体可控、精确）；Token 层令牌桶（平滑突发）；Model 层权重限流（按成本权重分配限额）；租户层多维子限流按维度配置滑动窗口/令牌桶。
- **滑动窗口实现**（Redis Lua）：ZSET key=时间戳，`ZREMRANGEBYSCORE key 0 now-window` 后 `ZCARD`，未超限 `ZADD` 返回放行；Lua 保证原子，单次执行 <1ms。
- **令牌桶实现**（Redis Lua）：Hash 存 tokens/last_refill，`min(capacity, tokens + (now-last_refill)*rate)` 补令牌，`tokens>=1` 扣减放行；用于 Token Key 层突发平滑。
- **并发限制**：`SETNX concurrency:{dim}` 计数，请求结束 DECR，超上限 429。
- **多级判定顺序**：全局 → 租户 → Tenant×Model/API/User → Token Key → Key×Model，任一超限即拒绝（多规则并行命中）；租户层与 Key 层取更严格阈值（min）。
- **降级**：拒绝/排队/降级模型按维度配置；429 响应带 Retry-After。

## 2. 计费模型（Token / Compute / Storage / Network）

统一口径：`单请求 cost = Token 费用 + Compute 费用 + Storage 费用 + Network 费用`。

| 资源 | 计量单位 | 计费公式 | 采集方 |
|------|---------|---------|--------|
| Token | 多维 Token（prompt/completion/reasoning/tool_call） | 输入未命中×输入单价 + 命中×缓存命中单价 + 输出×输出单价 + 推理×推理单价 + 工具×工具单价（请求固定费用按需叠加；峰谷按时间系数 1.0/0.5） | Gateway 计量接入点 |
| Compute | GPU 小时 | GPU 时长 × 算力单价（专属实例按 GPU 时长，与 Token 互斥应用） | 算力资源层上报 |
| Storage | GB/月（kv_cache/log/embedding 分型） | 容量 × 时长 × 存储单价（容量订阅模式超出部分按量） | 存储计量 |
| Network | 带宽规格 × 时间 | 带宽规格 × 单价（包年包月主；95 峰值按 5 分钟采样 P95；阶梯可选） | 监控系统采样，不参与请求级计量 |

- 金额一律 Decimal，中间 4 位小数，最终精确 0.01 元；按 1K tokens 向上取整（仅费用换算，不影响 Token 计量）。
- 价格版本快照：每次计费记录 pricing_version，价格变更不影响历史账单。
- 两阶段衔接：请求准入 freeze（cost_est）→ 完成结算 charge+release（cost_real）→ 周期汇总出账。

## 3. 多资源关联模型（GPU / 网络 / 存储）

- **请求级**：Usage Event 含 compute_usage（GPU 时长）、storage_usage、network_usage（Token 折算），支撑成本归因与透明计费（企业客户可选）；映射仅用于归因，不参与计费，避免重复计费。
- **实例级**：resource_binding 表维护 GPU 实例 → 网络/存储绑定（IB 内网/VPC/带宽；本地盘/分布式存储），开通链路强制校验，未绑定不予交付（BINDING_VIOLATION）。
- **套餐级**：bundle_resource_mapping 定义 must_bind/contains 规则（GPU 套餐必须含 IB 网络、推理套餐必须含 KV Cache 存储、整机柜 = GPU+高速网络+AI 存储），下单与开通时校验，违规返回 BUNDLE_BINDING_VIOLATION。
- **实现**：绑定规则可配置（product_form 区分共享/专属/整机柜），校验逻辑收敛在资源域 Provisioning 编排器，单一校验点。

## 4. 幂等与一致性（MQ + request_id）

- **幂等键体系**：request_id（计费/用量）、payment_no（支付）、kyc_provider_ref（KYC 回调）、provisioning_id（开通）、recharge_no（充值）；统一落 idempotency_record。
- **双重去重**：Redis SETNX 先见判断 + DB 唯一索引兜底；重复消息直接跳过。
- **消息可靠性**：Kafka 副本因子 3、acks=all；消费失败指数退避重试，重试超限转死信 + 人工核查；消费端手动提交 offset（处理成功后再提交，配合幂等实现不丢不重）。
- **资金一致性**：accounts 条件更新（乐观锁防超卖）+ holds + ledger 同一 DB 事务；禁止先 SELECT 再 UPDATE。
- **最终一致**：usage → ledger → bill 三方经 request_id 关联，对账差异 >0.01 元告警并生成差异补偿任务。
- **补偿**：支付入账失败重试队列；开通失败 Saga 逆序回滚；KYC 回调丢失补偿轮询。

## 5. 高可用设计（网关无状态 + Redis + MQ）

- **Gateway 无状态**：全部状态外置 Redis，实例任意水平扩展；负载均衡器前置，单节点故障流量自动切换；HPA 按 QPS/CPU 自动扩缩容。
- **Redis 高可用**：Cluster 3 主 3 从，哨兵/Cluster 自动故障转移；限流计数丢失容忍（降级为放行 + 告警，避免误杀）。
- **MQ 高可用**：Kafka 3 副本，ISR 机制，broker 故障自动选举。
- **DB 高可用**：MySQL 主从 + 半同步复制，故障自动切换；资金写强制主库。
- **渠道容错**：健康检查 + 熔断（30s 半开探测）+ 故障摘除 + 降级模型，防止上游雪崩。
- **目标可用性**：P0 ≥99.5%，P1（高 SLA 租户）≥99.9%。

---

# 六、非功能实现

## 6.1 高并发（水平扩展）

| 层 | 扩展方式 | 实现 |
|----|---------|------|
| Gateway | 无状态水平扩展 | 多实例 + Nginx/ALB 负载均衡；HPA 按 QPS 扩缩容；缓存/计数全在 Redis，新增实例零配置 |
| AI 平台层 | 无状态扩展 | FastAPI 多副本 + 水平扩容；编排状态（Agent 运行上下文）存 Redis，跨实例恢复 |
| 推理服务层 | 按模型实例扩展 | 每模型多副本负载分担；KV Cache 亲和调度；vLLM 连续批处理提升吞吐 |
| 算力资源层 | 多集群扩展 | Kueue 队列 + 多集群纳管，GPU 资源池按需扩容 |
| 业务层 | 领域服务独立扩展 | 各域独立部署 + Consumer Group 水平消费；计量/计费可单独扩容 |
| 数据库 | 读写分离 + 分库 | 读流量走从库；计量/交易/账务分库；Kafka 削峰避免 DB 打满 |

性能基线：Gateway 业务处理延迟 P99 <5ms（缓存命中）、限流校验 <1ms、鉴权 <1ms（命中）/ <5ms（未命中）、单节点 ≥5000 QPS、配置热更新 <5s。

## 6.2 高可用（多副本 + 熔断）

- 全部无状态服务 ≥2 副本，PodDisruptionBudget 保障滚动更新不中断。
- 渠道/上游熔断：错误率 >50% 熔断 30s + 半开探测；降级链：拒绝 → 排队 → 降级模型。
- 依赖隔离：Redis/Kafka/DB 故障不影响 Gateway 主链路放行（限流降级为宽松模式并告警）。
- 定时任务幂等：Billing Job / sweeper / 月度重置 / 对账任务单实例 leader 执行（Redis 分布式锁租约），防双跑。
- 数据冗余：日志/审计 ES 多副本 + ILM；账单、ledger 只追加不可改。

## 6.3 可观测（日志 / tracing / metrics）

- **日志**：Gateway 全量请求日志（request_id/tenant/token_prefix/model/tokens/耗时/状态码/来源 IP）+ 操作审计（追加写，不可篡改）→ Filebeat → ES（留存 ≥180 天，冷热分层）；请求体/响应体脱敏存储（配置规则）。
- **Tracing**：OpenTelemetry SDK 注入五层，request_id 映射 trace_id（内部 Header X-Request-Id 贯穿），Jaeger 展示全链路；错误响应统一携带 request_id 便于检索。
- **Metrics**（Prometheus 暴露，Grafana 大盘 + Alertmanager 告警）：
  - Gateway：QPS、P99/P95 延迟、四道闸门拒绝计数（按错误码）、429 速率、限流命中率、缓存命中率。
  - 推理层：Token 吞吐（in/out）、GPU 利用率、队列深度、首 Token 延迟。
  - 资源层：GPU 实例数、资源池利用率、分配/释放计数。
  - 业务层：MQ 积压（lag）、对账差异、账单生成延迟、支付成功率、Kafka 消费延迟。
  - 告警规则：P99 延迟 >阈值、429 突增、MQ lag > 阈值、对账 mismatched、熔断触发。

---

# 附：交付验收对照（研发排期参考）

| 里程碑 | 内容 | 验收口径 |
|--------|------|---------|
| M1 | Gateway 四道闸门 + Token 鉴权/限流/配额 | P99<5ms；错误码按第 10 章 |
| M2 | 计量计费链路（Kafka + 两阶段计费） | 并发防超卖；request_id 幂等；ledger 完整 |
| M3 | 路由 + 渠道 + 推理服务层接入 | 熔断/负载均衡/流式透传 |
| M4 | 业务层五域 + 经营模块 | 订单/账单/对账闭环 |
| M5 | 算力资源层 + 多资源售卖/开通 | GPU 绑定校验；Saga 回滚 |
| M6 | AI 平台层 + 内容安全 + 管理端 | RAG/Agent 链路；RBAC |

- 交付物：本文档（研发依据）+ 需求文档15（V2.2，行为契约）。两者冲突时以需求文档 V2.2 为准并反馈本文档修订。
