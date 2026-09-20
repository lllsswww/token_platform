# 建设路径

按阶段 01→13 顺序落地。**表名、字段、枚举以本目录阶段文为准**，不要按 [`字段汇总.md`](../字段汇总.md) 直接建表。字段汇总只作需求溯源。热路径与闸门口径以 [`API-Gateway统一请求处理流程.md`](../API-Gateway统一请求处理流程.md)（V2.3）为准。

0→1 之后仍要补的能力见 [0到1完成后-待实现能力.md](0到1完成后-待实现能力.md)。**01–13 已执行完毕**，相对 V2.3 的读法与骨架增量见 [0到1完成后-架构口径补充.md](0到1完成后-架构口径补充.md)，不要改写已落地阶段原文。**可施工拆分（阶段14–36）在 [1到N/](1到N/README.md)**，提示词：[1到N/阶段提示词.md](1到N/阶段提示词.md)。尚未改进行阶段文的其它优化点见 [其余待优化项.md](其余待优化项.md)。落地时按阶段复制提示词：[阶段提示词.md](阶段提示词.md)。

---

## 怎么读对照

| 标记 | 含义 |
|------|------|
| 落地 | 按该阶段文建表，列以阶段文为准 |
| 改名 | 同一对象，列名以阶段文为准 |
| 拆分 | 一张需求表拆成两张落地表 |
| 替代 | 需求表名作废，用阶段文的表 |
| 子集 | 枚举/列先落一部分，其余见待实现 |
| 增量 | 前阶段已建表，本阶段加列 |
| 不建 | 阶段 01–13 禁止建，见 [1到N](1到N/README.md) |

---

## 阶段索引

| 阶段 | 文件 | 骨架上解决什么 |
|------|------|----------------|
| 01 | [最小可用转发网关](阶段01-最小可用转发网关.md) | 无状态转发；映射不存在 → `MODEL_NOT_FOUND` |
| 02 | [Token 鉴权准入](阶段02-Token鉴权准入.md) | `sk-` Key，租户与 Token |
| 03 | [管理端鉴权与页面能力渲染](阶段03-管理端鉴权与页面能力渲染.md) | 会话 + 能力码 |
| 04 | [限流与配额准入](阶段04-限流与配额准入.md) | RPM/TPM/并发与周期配额 |
| 05 | [路由与多渠道](阶段05-路由与多渠道.md) | 多渠道；无健康渠道 → `SERVICE_UNAVAILABLE` |
| 06 | [计量采集不计费](阶段06-计量采集不计费.md) | 请求级 `usage_event`，无金额 |
| 07 | [异步计量链路](阶段07-异步计量计费链路.md) | Kafka；小时 `usage_record` 聚合 |
| 08 | [两阶段资金计费](阶段08-两阶段资金计费.md) | Freeze/Charge；`price_plan` |
| 09 | [订单与账单](阶段09-订单与账单.md) | 充值、订单、账期账单 |
| 10 | [算力资源接入](阶段10-算力资源接入.md) | 自建 GPU 渠道 + 时长上报 |
| 11 | [AI 平台层](阶段11-AI平台层.md) | RAG / Agent |
| 12 | [多资源商品化售卖](阶段12-多资源商品化售卖.md) | SKU、开通、绑定 |
| 13 | [高可用与可观测](阶段13-高可用与可观测.md) | 多副本、指标、审计 |
| 14–36 | [1到N](1到N/README.md) | 骨架之后：对外运营 → 商务 → 合规密钥 → 算力广度 → 规模 |

---

## 关键拆分与替代（先读）

这四条是字段汇总和建设路径最容易打成两套库的地方。

### 1. `usage_event` 只有一套结构（阶段06 锁定）

需求表10（列式）和表38（`token_usage` 等 JSON）不要各建一张。落地如下：

- **列：** `request_id`、`tenant_id`、`token_id`、`channel_id`、`model`、`prompt_tokens`、`completion_tokens`、`total_tokens`、`status_code`、`latency_ms`、`is_retry`、`source_ip`、`usage_incomplete`、`created_at`，以及计量清洗后的 `status`（阶段07）
- **JSON `extra_usage`：** 扩展用量。禁止再按表38 把 token 拆成 `token_usage` JSON 列，也禁止把 `compute_usage` 做成与 tokens 并列的计费金额列
- **禁止：** `cost_amount`（金额只在 `ledger`）

### 2. 需求表19 `usage_record` 被拆开（阶段07）

| 需求表19 里的东西 | 落到哪 |
|-------------------|--------|
| 请求级明细（含 `request_id`） | `usage_event` |
| `cost_amount` / 各类 `*_cost` | `ledger`（阶段08），不是用量表 |
| 按渠道/模型汇总、账期报表 | 小时聚合表 `usage_record`（**无** `request_id` 唯一约束） |

禁止再建「带 `request_id` 唯一索引的 `usage_record`」。计费 Worker 只消费请求级 `usage_event`，禁止用小时表解 hold。

### 3. `pricing_config`（表21）整表不建

0→1 只建 `price_plan`（阶段08，阶段12 填 `sku_code`）。峰谷/阶梯/汇率按待实现批次 B 往 `price_plan` 追加规则，**不要**再开 `pricing_config`。

### 4. 映射缺失 ≠ 渠道故障（阶段01 / 05）

| 情况 | HTTP | 错误码 | 谁返回 |
|------|------|--------|--------|
| 快照中无该 `public_model`，或没有任何 enabled 映射 | 404 | `MODEL_NOT_FOUND` | Validate（阶段01 起） |
| 有 enabled 映射，健康过滤后为空 | 503 | `SERVICE_UNAVAILABLE` | RoutePicker（阶段05） |

白名单、参数范围见 [1→N 14](1到N/阶段14-请求预校验与协议子集.md)。内容安全拆成输入（Validate 之后、Route 之前）与输出（Forward 响应路径），见 [1→N 15](1到N/阶段15-内容安全.md)。

---

## 需求数据模型 → 阶段

表号对应字段汇总章节。

| 表 | 需求对象 | 标记 | 阶段 | 落地说明 |
|----|----------|------|------|----------|
| 03 | `user_tenant_binding` | 落地 | 03 | 按阶段03 |
| 17 | `token` | 改名+子集 | 02 | 哈希列名 **`token_hash`**（需求 `token_key`）；状态本阶段仅 `active`/`revoked` |
| 18 | `tenant` | 子集+增量 | 02 / 09 | 02：`id/name/status`；09：`billing_cycle`、`settlement_currency`。**不要**写 `balance` |
| 19 | `usage_record` | 拆分 | 06 / 07 | 见上文「表19 被拆开」 |
| 20 | `billing_record` | 子集 | 09 | 四列费用先只有 token；`overdue` 见 [1→N 18](1到N/阶段18-欠费与宽限期.md) |
| 21 | `pricing_config` | 替代 | 08 | 用 `price_plan`，本表不建 |
| 22 | `exchange_rate` | 不建 | [1→N 22](1到N/阶段22-定价规则中心.md) | |
| 23 | `knowledge_base` | 落地 | 11 | |
| 24 | `agent_config` | 改名 | 11 | 落地表名 **`agent_def`** |
| 25 | `prompt_template` | 不建 | [1→N 33](1到N/阶段33-模型微调与Prompt模板.md) | |
| 26 | `fine_tune_job` | 不建 | [1→N 33](1到N/阶段33-模型微调与Prompt模板.md) | |
| 27 | `compute_pool` | 落地 | 10 | **不要** `price` 列 |
| 28 | `storage_policy` | 不建/占位 | 12 / [1→N 32](1到N/阶段32-真网络与存储交付.md) | 12 用 SKU + Fake Provider，单价只在 `price_plan` |
| 29 | `network_policy` | 不建/占位 | 12 / [1→N 32](1到N/阶段32-真网络与存储交付.md) | 同上 |
| 30 | `product_package` | 替代 | 09 / 12 | **不建**。Token 包 = `resource_type=token` 的 SKU，套餐走 `bundle` |
| 31 | `resource_sku` | 落地 | 12 | |
| 32 | `bundle` | 落地 | 12 | |
| 33 | `bundle_item` | 落地 | 12 | `price` 仅展示 |
| 34 | `order` | 子集 | 09 | 状态本阶段 `created` → `paid` → `completed` |
| 35 | `order_item` | 落地 | 09 / 12 | 09 可用 `sku_code=BALANCE` |
| 36 | `price_plan` | 落地 | 08 / 12 | 唯一单价表；带 `version`，发布后只追加 |
| 37 | `tenant_tier` | 不建 | [1→N 22](1到N/阶段22-定价规则中心.md) / [23](1到N/阶段23-赠送额度与套餐抵扣.md) | 整表尽量不建；`bundle.tenant_tier` 可空，23 前不执行 |
| 38 | `usage_event` | 替代结构 | 06 / 07 | 按阶段06 列 + `extra_usage`，不以表38 的 JSON 主列建表 |
| 39 | `resource_binding` | 落地 | 12 | |
| 40 | `bundle_resource_mapping` | 落地 | 12 | |
| 41 | `kyc_record` | 不建 | [1→N 26](1到N/阶段26-KYC与签约主体.md) | |
| 42 | `provisioning_job` | 子集 | 12 | 本阶段无 `PARTIAL` |
| 43 | `resource_instance` | 落地 | 12 | GPU 的 `instance_id` = 阶段10 `compute_instance` |
| 44 | `payment_record` | 落地 | 09 | |
| 45 | `idempotency_record` | 子集 | 09 | 本阶段 `idem_type`：`recharge`/`payment`/`order`/`bill_job` |
| 46 | `accounts` | 落地 | 08 | 余额只认本表 |
| 47 | `holds` | 改名 | 08 | 模型字段名 **`model`**（需求 `model_id`） |
| 48 | `ledger` | 子集+扩展 | 08 / 09 | 需求仅 HOLD/CHARGE/RELEASE；**09 充值追加 `TOPUP`** |

建设路径自有、需求表未单列的表：`channel`、`model_route`（01/05）、`rate_limit_policy`、`quota_policy`（04）、`admin_user` 等 IAM 表（03）、`recharge`（09）、`compute_instance`（10）、`kb_document`/`tool`（11）、`admin_audit`（13）。

---

## 枚举与列名子集（落地时按此写，不要抄需求全文）

| 对象 | 需求全文 | 0→1 落地值 | 以后怎么补 |
|------|----------|------------|------------|
| `token.status` | pending/active/frozen/expired/revoked/rotating | `active` / `revoked` | [1→N 16](1到N/阶段16-Token完整生命周期.md) |
| `tenant.status` | active/grace_period/suspended/data_retention/archived | 阶段02：`active` / `disabled`（语义对齐需求 `suspended`） | [1→N 18](1到N/阶段18-欠费与宽限期.md) 迁到需求词，或把 `disabled` 视为 `suspended` 别名 |
| `ledger.type` | HOLD / CHARGE / RELEASE | 08 三值；**09 加 TOPUP** | 赠送/抵扣另开类型见 [1→N 23](1到N/阶段23-赠送额度与套餐抵扣.md)，不要复用 CHARGE |
| `idempotency_record.idem_type` | billing/payment/kyc_callback/provisioning | recharge/payment/order/bill_job | KYC 见 [1→N 26](1到N/阶段26-KYC与签约主体.md)；开通见 [32](1到N/阶段32-真网络与存储交付.md) |
| `order.status` | pending_payment/paid/processing/active/closed/refunded | `created` → `paid` → `completed` | 开通编排补 processing；退款见 [1→N 17](1到N/阶段17-真支付.md) |
| `channel_type` | 自建 vLLM/SGLang、第三方、自定义 | `openai_compat` / `self_hosted` / `custom` | 可登记 `ai_platform` 作分类；网关仍按 URL Forward，不按类型写死。内部回打跳过二次 Freeze |

---

## 错误码：本目录已规定 vs 仍空着

阶段文已给出的码以各阶段「本阶段错误码」为准；与 V2.3 冲突时以 [架构文档](../API-Gateway统一请求处理流程.md) 第 10 节 + [口径补充](0到1完成后-架构口径补充.md) 为准。G3 最小集从阶段01 起生效：

- `MODEL_NOT_FOUND`（404）— 映射不存在
- 其余 G3（`INVALID_REQUEST`、`VALIDATION_ERROR`、`MODEL_NOT_AUTHORIZED`、`MODEL_OFFLINE` **403**）见 [1→N 14](1到N/阶段14-请求预校验与协议子集.md)
- 内容安全：`CONTENT_BLOCKED` / `CONTENT_RISKY` / `OUTPUT_BLOCKED`（403）见 [1→N 15](1到N/阶段15-内容安全.md)
- `402 INSUFFICIENT_BALANCE`、`403 CREDIT_LIMIT_EXCEEDED` 由 Freeze 返回，不是 G2
