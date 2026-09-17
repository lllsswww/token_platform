# 阶段26：KYC 与签约主体

## 1. 本阶段目标

- **要解决的问题**：证件上传、第三方核验、回调幂等、失败重试；提额 / 对公打款前强制通过。签约主体、客户 user 状态机与邮箱在门户已留字段，本阶段把 KYC 跑通。
- **为什么在发票之前**：开票需要税号与核验通过的主体。

本阶段验收口径：**上传证件只存 ObjectStore 的 object_key；第三方回调幂等不重复改状态；未通过 KYC 的租户不能将对公打款或超配置的提额；核验逻辑不在网关；证件明文不进普通日志。**

## 2. 本阶段系统边界

**包含：**

- 表 `kyc_record`；状态机 submitted → pending_review → verified / rejected
- 复用 `objectstore`（知识库已用）；路径带租户前缀
- 第三方核验 Provider 接口 + Fake 实现；`idempotency_record` 增加 `kyc_callback`
- 签约主体 `signing_entity` 写在租户或 KYC 通过快照
- 提额、对公打款 API 检查 KYC

**明确不包含：**

- 发票红冲（阶段27）
- 网关读 KYC
- 把证件内容写入 usage_event 或访问日志
- 在阶段03 IAM 页「顺便」做证件审核当唯一入口（可链到 KYC 页）

## 3. 核心功能

### 3.1 上传与核验

- 浏览器直传或 Control Plane 代传 → object_key。
- 提交后调 Provider；回调验签 + 幂等键。
- 失败可重试，状态回到 pending_review。

### 3.2 门闩

- `credit_limit` 上调、对公打款、开票申请（27）要求 `kyc_record.status=verified`。
- 配置：个人用户可跳过对公，不可跳过提额（写进配置，禁止按 tenant_id if）。

### 3.3 界面

| 页面 | 做什么 |
|------|--------|
| KYC | 上传、状态、驳回原因 |
| 审核 | 平台运营人工通过/驳回（能力码 `kyc.review`） |

客户侧 `kyc.read` / `kyc.write`。

## 4. 相对现有代码

| 位置 | 本阶段 |
|------|--------|
| `internal/objectstore` | 新 prefix `kyc/{tenant_id}/` |
| `idempotency_record` | idem_type 追加 `kyc_callback` |
| 计费提额接口 | 校验 KYC |

## 5. 数据设计

### 5.1 `kyc_record`

id、tenant_id、user_id、id_type、id_number_hash（禁止存明文证件号）、id_number_mask、doc_object_key、status、provider_ref、reject_reason、verified_at。

### 5.2 `tenant` 增量

signing_entity、kyc_status 冗余只读（真相以 kyc_record 最新 verified 为准，或禁止冗余只查表）。

不要在 user 上再做一套与 kyc_record 冲突的状态机而不写同步规则。

## 6. 错误码

| HTTP | 码 | 何时 |
|------|-----|------|
| 403 | KYC_REQUIRED | 提额/对公/开票未通过 |
| 409 | KYC_CALLBACK_REPLAY | 幂等命中 |

## 7. 下一阶段

**下一步：** 发票与税务。
**当前不足：** 账单 `invoice_status` 仍是占位。
