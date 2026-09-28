# 阶段29：GPU 时长口径统一

## 1. 本阶段目标

- **要解决的问题**：请求占用 vs 实例闲置 vs 包月，必须用配置声明哪种进计费、哪种只归因，避免双计。`compute_usage` 事件字段已有，Charge 是纯函数。
- **为什么必须在抢卡之前**：每请求 Allocate 会显著增加「占用秒数」；口径没先锁定，阶段30 会把钱算乱。

本阶段验收口径：**同一 GPU 分钟不会同时以「实例闲置」和「请求占用」入 ledger；包月 SKU 只出包月价、请求占用只进归因字段；配置能按 pool 或 SKU 选择口径；资源层仍不写 ledger。**

## 2. 本阶段系统边界

**包含：**

- 计费口径枚举：`request_occupy` / `instance_idle` / `monthly` / `attribution_only`
- 口径挂在新列 `compute_pool.meter_basis`，或 SKU `spec_json` 里的同名字段。单价仍只在 `price_plan`
- Charge / DirectCharge 按口径取 extra_usage 字段
- 账单四列与归因展示对齐：归因字段不触发第二次扣款

**明确不包含：**

- 每请求抢卡（阶段30）
- 资源层自己写 ledger
- `compute_pool.price` 列
- 占用已有字段名。`tenant.billing_mode` 是 `prepaid` / `postpay`。`resource_sku.billing_mode` 是 `metered` / `subscription`。口径枚举不要写进这两列
- 微调

## 3. 核心功能

### 3.1 口径表

| 口径 | 计费 | 归因 |
|------|------|------|
| request_occupy | 请求级 GPU 秒 × unit_price | 同左 |
| instance_idle | 实例 running 墙钟 − 已计请求占用（或只计闲置） | 请求占用可只展示 |
| monthly | SKU 包月，周期 DirectCharge | 请求/闲置只展示 |
| attribution_only | 不入 ledger | 写入 usage 供报表 |

全局禁止「包月 + 请求占用」同时 CHARGE，除非配置显式 `double_charge=true`（默认 false，验收按默认）。

### 3.2 采集

- 阶段10 已上报 `extra_usage.compute_usage`。本阶段规范字段：`gpu_seconds`、`idle_seconds`、`billing_mode`。
- 计量服务不乘价。

### 3.3 界面

计算池 / 价格页展示当前口径。能力码沿用 price / compute.pool。

## 4. 相对现有代码

| 位置 | 本阶段 |
|------|--------|
| `billing` 里按 GPU 秒计价的函数 | 按 `meter_basis` 决定入账还是只归因。不要读 `tenant.billing_mode` |
| `catalog` DirectCharge | 包月走周期 Job，不要按请求再 DirectCharge |
| `compute` reporter | 已上报 `gpu_seconds`。补 idle 与 `meter_basis` 标签 |

## 5. 数据设计

`compute_pool.meter_basis`：`request_occupy` / `instance_idle` / `monthly` / `attribution_only`。未配置则只计量不入账。

包月仍用现有 SKU `billing_mode=subscription` 决定「卖的是包月」；`meter_basis=monthly` 决定「请求占用不入账」。两列同时存在，含义不要合并。

ledger 的 compute CHARGE 必须带 price_version，并在备注或 extra 里记下当时的 `meter_basis`。不要改 `CHARGE` 的金额含义，赠送/套餐拆桶仍走 `GiftBundleCash`。

## 6. 错误码

口径未配置：只计量不入账并告警（与阶段10「单价未就绪」一致），不要猜一种口径。

## 7. 下一阶段

**下一步：** 每请求抢卡。口径已锁。
**当前不足：** Allocate 仍是发布时常驻副本。
