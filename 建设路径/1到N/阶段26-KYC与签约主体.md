# 阶段26：KYC 与签约主体

状态：**人工审核已经落地。** 本阶段只补第三方核验和回调幂等。不要重建 `kyc_record`、不要重做 `/kyc` 与 `/kyc-review`、不要再写一遍已经存在的 `KYC_REQUIRED` 门闩。

## 1. 本阶段目标

- **还没解决的问题**：证件提交后没有第三方核验 Provider，回调不能幂等，失败不能按状态机重试。`kyc_record` 没有 `provider_ref`。
- **已经在的部分**：上传只存 `doc_object_key`；证件号只存哈希和掩码；人工通过/驳回；企业未通过时不能提额、不能改后付、不能对公打款、不能邀请成员、不能开放企业邮箱域。个人租户（`tenant.kind=personal`）走 `CORPORATE_DENIED` / `POSTPAID_DENIED`，不走企业核验。

本阶段验收口径：**第三方回调幂等，重复通知不把已 `verified` 的记录改乱；Fake Provider 能把 `submitted` 推到 `pending_review`；核验逻辑不在网关；证件明文不进普通日志。已有人工审核和门闩保持可用。**

## 2. 本阶段系统边界

**包含：**

- 第三方核验 Provider 接口 + Fake 实现
- `kyc_record` 追加 `provider_ref`（可空）。已有列不要改名
- `idempotency_record` 增加 `idem_type=kyc_callback`
- 核验通过时，把签约主体快照写进本条 `kyc_record`（或租户只读冗余）。用户表上的 `admin_user.signing_entity` 已存在，通过时同步这一份，不要另做一套用户状态机

**明确不包含：**

- 发票红冲（阶段27）
- 网关读 KYC
- 把证件内容写入 usage_event 或访问日志
- 删掉人工审核。运营 `kyc.review` 仍是 Fake 不可用或回调失败时的入口
- 按 `tenant_id` 写免审。个人/企业只看 `tenant.kind`

## 3. 核心功能

### 3.1 上传与核验

现有提交：`SubmitKYC` 写入 `submitted`，并更新 `tenant.kyc_status`。本阶段在提交成功后调用 Provider，不把上传接口改成另一条路径。

- 状态机保持：`submitted` → `pending_review` → `verified` / `rejected`。人工通过/驳回已经实现，Provider 回调走同一套状态函数。
- 回调验签 + 幂等键。已是 `verified` 的记录，重复回调直接返回，不覆盖 `reject_reason`。
- 失败可重试，状态回到 `pending_review`。

### 3.2 门闩（已有，不要重写）

已强制 `TenantKYCVerified` 的入口：

- 上调 `credit_limit`
- 企业改 `billing_mode=postpay`（个人直接 `POSTPAID_DENIED`）
- 对公打款（个人直接 `CORPORATE_DENIED`）
- 邀请成员、开放企业邮箱域（个人租户没有邮箱域）

开票申请在阶段27 复用同一个判断。配置项只允许「个人跳过对公」，不允许按租户 id 跳过提额。

### 3.3 界面

| 页面 | 现状 | 本阶段 |
|------|------|--------|
| `/kyc` | 客户上传、看状态和驳回原因 | 补「核验中」。不要第二套上传页 |
| `/kyc-review` | `kyc.review` 人工通过/驳回 | 保留。可显示 `provider_ref` |

客户侧继续 `kyc.read` / `kyc.write`。

## 4. 相对现有代码

| 位置 | 现状 | 本阶段 |
|------|------|--------|
| `kyc_record` | 无 `provider_ref` | 只加这一列 |
| `idempotency_record` | 无 `kyc_callback` | 追加 idem_type |
| `objectstore` | 证件已走 object_key | 前缀保持 `kyc/{tenant_id}/`，不要换桶策略 |
| 提额 / 对公 / 后付 / 成员 / 邮箱域 | 已查 verified | 不改判断，只让 Provider 也能把状态写成 verified |

## 5. 数据设计

### 5.1 `kyc_record` 增量

已有：id、tenant_id、user_id、id_type、id_number_hash、id_number_mask、doc_object_key、status、reject_reason、verified_at。

追加：`provider_ref`。禁止把证件号明文补进这张表。

### 5.2 签约主体

`admin_user.signing_entity` 已是可空字段。核验通过时写入或覆盖为本次快照，并让 `tenant.kyc_status` 与最新 `verified` 记录一致（这条同步已经在人工审核里，回调必须走同一函数）。

不要在 user 上再加一套 `kyc_status`。

## 6. 错误码

| HTTP | 码 | 何时 |
|------|-----|------|
| 403 | KYC_REQUIRED | 已有。提额/对公/后付/成员/邮箱域/以后的开票 |
| 403 | CORPORATE_DENIED / POSTPAID_DENIED | 已有。个人租户，不要改成 KYC_REQUIRED |
| 409 | KYC_CALLBACK_REPLAY | 幂等命中且业务已处理。对 Provider 仍快速 200 |

## 7. 下一阶段

**下一步：** 发票与税务。企业抬头读本次核验快照，不要再要用户手填一套证件。
**当前不足：** 账单 `invoice_status` 仍是占位，没有 `invoice` 表。
