# 1→N：骨架之后的建设路径

阶段 01–13 已打通平台骨架。本文档目录是 [0到1完成后-待实现能力.md](../0到1完成后-待实现能力.md) 的**可施工拆分**：一阶段一个系统，含边界、数据、错误码、验收。

热路径与闸门以 [`API-Gateway统一请求处理流程.md`](../../API-Gateway统一请求处理流程.md)（V2.3）为准。01–13 原文不改，读法与骨架增量见 [0到1完成后-架构口径补充.md](../0到1完成后-架构口径补充.md)。

表名、字段、枚举仍以建设路径为准，不要按 [`字段汇总.md`](../../字段汇总.md) 直接建表。硬约束与 0→1 相同，见 [阶段提示词.md](阶段提示词.md)。

---

## 为什么必须拆

原待实现文件按「域」罗列、再粗分成批次 A–E。对照 `token_system` 与 01–13 的写法，这样落地会再次变成「一个阶段做两个系统」：

| 问题 | 原文件怎么写 | 拆分后怎么写 |
|------|----------------|--------------|
| 粒度 | 批次 A 同时含真支付、SSO、内容安全、白名单、Key 生命周期 | 每项单独成阶段，各有验收 |
| 接口 | 只写「已留接口」，没有表/错误码/UI | 对齐现有包名与空槽，写出增量列 |
| 依赖 | 发票、欠费、抢卡的先后关系藏在批次里 | 编号即顺序：先填闸门与支付，再商务，再合规，再调度 |
| 漏挂 | [其余待优化项.md](../其余待优化项.md) 的协议子集、QPS、KYC 用户表未进阶段 | 挂到 14 / 24 / 20 / 26 |

**不要**把 14–36 塞回 0→1，也不要并行开第二套账本或旁路鉴权。

---

## 建议顺序（五波）

先补「能对外给真实客户用」，再补商务规则，再补合规密钥，再补调度与产品广度，最后补规模。

| 波次 | 阶段 | 对应原批次 | 这一波结束时平台能做什么 |
|------|------|------------|--------------------------|
| A 对外运营 | 14–19 | A + 欠费 | 请求可审可拒、Key 可冻可换、能收款、欠费可停、能接企业 IdP |
| B 商务复杂度 | 20–25 | B + 门户/通知 | 客户自助、通知、峰谷价、套餐抵扣、细限流、租户渠道包 |
| C 合规密钥 | 26–28 | C | KYC、发票、KMS/配置中心 |
| D 算力广度 | 29–33 | D | GPU 口径不双计、按请求抢卡、多集群、真 VPC/OSS、微调 |
| E 规模 | 34–36 | E + 拓扑/项目 | 日志留存、生产拓扑、项目空间、多地域与归因 |

阶段号从 **14** 起，避免与 0→1 的 01–13 打架。必须按号施工；标了「可后移」的验收项不要提前做。

对照当前 `token_system`：14–20 已落地。23 已提前落地（`GiftBundleCash` + `credit_wallet`），做到 22 时只扩展 `ComputeCharge`，不要把扣减改回 `CashOnly`。26 的人工审核、证件 `object_key`、提额/对公/后付/企业邮箱域的 `KYC_REQUIRED` 已在；26 只补第三方核验与回调幂等。下一阶段是 21。

---

## 阶段索引

| 阶段 | 文件 | 填哪块已有代码 | 原条目 |
|------|------|----------------|--------|
| 14 | [请求预校验与协议子集](阶段14-请求预校验与协议子集.md) | `middleware.Validate`（映射存在性之后） | 2.2；G3；completions/embeddings |
| 15 | [内容安全](阶段15-内容安全.md) | 输入：Validate 后、Route 前；输出：Forward 响应路径 | 2.1 |
| 16 | [Token 完整生命周期](阶段16-Token完整生命周期.md) | `tokenstore` + `token.status` | 2.3 |
| 17 | [真支付](阶段17-真支付.md) | `commerce.PaymentProvider`（现为 Manual） | 4.1 |
| 18 | [欠费与宽限期](阶段18-欠费与宽限期.md) | `tenant.status`；网关只读 | 2.4；账单 overdue |
| 19 | [SSO](阶段19-SSO.md) | `auth.Provider` | 2.5 |
| 20 | [客户自助门户](阶段20-客户自助门户.md) | 阶段03 渲染器 + 09 充值/订单/账单页 | 4.6；客户 user |
| 21 | [通知中心](阶段21-通知中心.md) | 阶段04 阈值回调；不要并进告警页 | 4.7 |
| 22 | [定价规则中心](阶段22-定价规则中心.md) | `billing.ComputeCharge`；只追加 `price_plan` | 4.2；5.6 |
| 23 | [赠送额度与套餐抵扣](阶段23-赠送额度与套餐抵扣.md) | `billing.Deductor`（现为 CashOnly） | 4.3 |
| 24 | [细限流与降级](阶段24-细限流与降级.md) | `admission.Limiter.Allow` 维度数组 | 3.1；QPS；Key×Model |
| 25 | [智能选路与租户渠道包](阶段25-智能选路与租户渠道包.md) | `routing.Selector`；`model_route` | 3.2 |
| 26 | [KYC 与签约主体](阶段26-KYC与签约主体.md) | `ObjectStore`；`idempotency_record` | 4.5；签约主体 |
| 27 | [发票与税务](阶段27-发票与税务.md) | `billing_record.invoice_status` | 4.4 |
| 28 | [生产密钥与配置中心](阶段28-生产密钥与配置中心.md) | `secret.Resolver`；快照推送 | 2.6 |
| 29 | [GPU 时长口径统一](阶段29-GPU时长口径统一.md) | `extra_usage.compute_usage`；Charge 纯函数 | 5.4 |
| 30 | [每请求抢卡](阶段30-每请求抢卡.md) | `compute.Allocator`（现为常驻副本） | 5.1 |
| 31 | [多集群联邦](阶段31-多集群联邦.md) | `compute_pool.cluster_ref` | 5.2 |
| 32 | [真网络与存储交付](阶段32-真网络与存储交付.md) | `catalog.NetworkProvider` / `StorageProvider` Fake | 5.3；知识库容量 |
| 33 | [模型微调与 Prompt 模板](阶段33-模型微调与Prompt模板.md) | 渠道 + mapping；AI 层不计量 | 5.5；`prompt_template` |
| 34 | [日志留存与生产拓扑](阶段34-日志留存与生产拓扑.md) | 阶段13 观测与副本 | 6.1；6.5 |
| 35 | [项目与工作空间](阶段35-项目与工作空间.md) | `/auth/me` 的 `data_scope` | 6.4 |
| 36 | [多地域容灾与成本归因](阶段36-多地域容灾与成本归因.md) | 无状态网关；Usage 四类用量 | 6.2；6.3；95 峰值 |

落地时按阶段复制提示词：[阶段提示词.md](阶段提示词.md)。

---

## 相对 `token_system` 的空槽（不要新开平行实现）

| 空槽 | 当前实现 | 谁来填 |
|------|----------|--------|
| `billing.ComputeCharge` | 仅 prompt/completion × 千 tokens 价（`TokenUnit=1000`，库内是元/1K） | 22。不要改扣减顺序 |
| `billing.Deductor` | 已是 `GiftBundleCash`（赠送 → 套餐 → 现金） | 已填。22 及以后禁止改回 `CashOnly` |
| 通知 | `OnQuotaWarn` 写入运维告警，没有站内信 | 21 |
| `admission.Limiter` | global / tenant / token × RPM/TPM/并发 | 24 |
| `routing.Selector` | 仅 `weighted_rr`；`model_route` 无 `tenant_id` | 25。不要和已有 `TenantScopes`（模型授权）混成一件事 |
| KYC | 人工审核 + `kyc_record`；无第三方 Provider / 回调幂等 | 26 只补核验，不重建表和审核页 |
| 发票 | `billing_record.invoice_status` 默认 `none`，无 `invoice` 表 | 27 |
| `secret.Resolver` | `LocalAES`（`enc:v1`）；快照 HTTP 拉取 | 28 |
| GPU 口径 | 采集已有 `gpu_seconds`；`tenant.billing_mode` 是预付/后付，`resource_sku.billing_mode` 是 metered/subscription | 29 用新列 `meter_basis`，禁止占用这两个字段 |
| `compute.Allocator` | 常驻副本 `Local`；`cluster_ref` 已有但未按集群分支 | 30、31 |
| `catalog` Storage/Network | `FakeStorage` / `FakeNetwork`。`objectstore` 的 S3 只存证件和知识库文件 | 32。不要把对象存储适配器当成售卖的存储 SKU |

中间件**槽名与相对顺序不得改、不得合并**：`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`。

增量挂载（V2.3）：输入安全在 Validate 与 Route 之间；输出安全在 Forward 的响应路径上。不要把输出审核挪到 G4 之前，不要在 G2 返回 402。G2 只管限流/配额；钱只走 Freeze。转发目标是 Channel，不是「算力层」下一跳。

---

## 0→1 已具备、后续只扩展

不要重做：网关中间件顺序与空槽；能力码渲染（只追加码）；`UsageEmitter` → Kafka → 请求级结算（进 14 前按口径补充改为终态采集，不是另起采集器）；`accounts` / `holds` / `ledger`；`channel` + `model_route`；`PaymentProvider` / `AuthProvider` / `ObjectStore` / `Allocate` 的接口形状。

禁止纳入内核：自研完整 IaaS；推理引擎旁路业务 API；第二套客户账本或 `tenant.balance`；按客户 id 写死免审/免绑定/免计费；恢复 `pricing_config` 或请求级带金额的 `usage_record`。
