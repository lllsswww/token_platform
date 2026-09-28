# 阶段33：模型微调与 Prompt 模板

## 1. 本阶段目标

- **要解决的问题**：训练任务队列、LoRA、产物注册为新渠道 / 新 public_model；以及需求表 `prompt_template`。AI 层不计量、微调服务不做鉴权扣费。
- **为什么放在算力波次末**：依赖渠道 mapping、对象存储、可选 GPU 队列。

本阶段验收口径：**能提交微调任务并在成功后自动或一键登记 channel+model_route；客户端仍走网关鉴权与 Freeze；微调 Worker 代码无 accounts；Prompt 模板按租户隔离，不进网关 if-else。**

## 2. 本阶段系统边界

**包含：**

- 表 `fine_tune_job`、`prompt_template`
- 任务队列（Kafka 或已有作业框架）；状态 queued/running/succeeded/failed
- 产物：对象存储权重 + 新建 mapping（public_model 可新可挂原模型别名）；请求仍 Forward 到该 Channel，不把微调 Worker 串进热路径
- Prompt 模板 CRUD，试调用可引用 template_id（Control Plane 展开后仍打网关）

**明确不包含：**

- 微调服务做 Key / 限流 / 扣费
- AI 层 Emit 独立 usage 再扣一次钱
- 按客户 id 免费用训练
- 自研完整训练平台（调度用阶段30/31 Allocate）

## 3. 核心功能

### 3.1 微调

- 用户提交：基座 public_model、训练集 object_key、超参子集。
- Worker 调 Allocate（若需 GPU）→ 训练 → 上传产物 → 写 mapping。
- 训练 tokens/时长进 usage_event.extra_usage，计费走既有 Charge 口径（需有已发布价，否则只计量）。

### 3.2 Prompt 模板

- 租户级模板，变量替换在 Control Plane 或 AI 层，**网关不解析模板语言**。
- 展开后的请求仍过完整闸门（含 Freeze）。若模板试调用走 AI 内部回打，跳过二次 Freeze，用量归父 `request_id`。

### 3.3 界面

| 页面 | 做什么 |
|------|--------|
| 微调 | 提交、日志（脱敏）、登记为模型 |
| 模板 | 列表、变量、试调用引用 |

能力码：`finetune.read/write`、`prompt.read/write`。

## 4. 相对现有代码

渠道 + mapping 创建复用阶段01/05 API。登记出的 mapping 若只给本租户，`tenant_id` 留到阶段25 的渠道包列；25 未做时先登记为公共 mapping，不要在微调 Worker 里按租户写 if。AI 层继续无账户。ObjectStore 已有，训练集和权重用独立前缀，不要写进 `kyc/`。试调用展开后仍走网关，门户会话不能当 `sk-`。

## 5. 数据设计

### 5.1 `fine_tune_job`

id、tenant_id、base_model、status、artifact_key、result_public_model、error、created_at。

### 5.2 `prompt_template`

id、tenant_id、name、content、variables JSON、status。

不要把模板全文打进网关访问日志。

## 6. 错误码

| HTTP | 码 | 何时 |
|------|-----|------|
| 409 | FINETUNE_JOB_CONFLICT | 同幂等键 |
| 503 | FINETUNE_CAPACITY | 无 GPU |

训练中的客户端推理错误码不变。

## 7. 下一阶段

**下一步：** 波次 E，日志长期留存与生产拓扑加固。
**当前不足：** 日志不够 180 天检索；Redis/Kafka/MySQL 未按生产拓扑收紧。
