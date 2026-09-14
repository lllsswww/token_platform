# 阶段 09：订单与账单经营层

`token_system` 实现建设路径阶段 01–09。阶段 08 已经能冻钱、结算。本阶段把流水变成可运营对象：内部充值入账、预付订单、按账期从 CHARGE 出账单。网关不感知订单号。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 登录、能力码、配置；资金与经营页代理到计费进程 |
| API Gateway | `http://127.0.0.1:8080` | 转发；Route 之后 Freeze。不读订单 |
| Metering | `http://127.0.0.1:8082` | 用量清洗与聚合 |
| Billing | `http://127.0.0.1:8083` | 账户 / 占额 / 流水 / 价格；交易域充值订单；Billing Job 出账 |
| MySQL | `127.0.0.1:3306` 或 compose `3307` | 禁止 `tenant.balance`，禁止 `pricing_config`，禁止 `product_package` |
| Redis | `127.0.0.1:6379` | Token、限流、hold 心跳、账单 Job 租约 |
| Kafka | `127.0.0.1:9092` | `usage-event` / `usage-settled` |

中间件顺序不变：`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

## 启动

在 `token_system` 目录：

```powershell
docker compose up -d
go test ./...
go run ./cmd/controlplane
```

另开终端：

```powershell
go run ./cmd/billing
go run ./cmd/gateway
go run ./cmd/metering
go run ./cmd/fakeupstream
```

运维 UI：

```powershell
cd web
npm install
npm run dev
```

浏览器打开 `http://127.0.0.1:5173`。引导账号 **`admin` / `admin123`**。

```env
ALLOW_TEST_TOPUP=false
BILL_JOB_INTERVAL=15m
RECON_THRESHOLD=0.00000001
```

## 验收路径

1. 用 `admin` 登录，`GET /auth/me` 含 `recharge.read`、`recharge.confirm`、`order.read`、`order.write`、`bill.read`。不再依赖账户页测试充值。
2. 充值页创建一笔充值单，确认到账。账户可用余额增加；流水出现 `TOPUP`（不是 CHARGE）。
3. 订单页创建预付余额（`sku_code=BALANCE`），确认支付。状态 `created → paid/completed`；同样入账，不触发 GPU 开通。
4. 有 CHARGE 流水后，账单页按账期出账。总额等于该区间 ledger CHARGE 合计（允许最小货币单位误差）。点开可看按模型明细。
5. 对账：用量 vs CHARGE vs 账单。差异只标记 `mismatched`，金额不会被改掉。重复出同一账期返回已有账单。
6. 未支付订单点「标记完成」应 `402 ORDER_PAYMENT_REQUIRED`。关闭只能发生在 `created`。
7. `POST /api/v1/accounts/:id/test-topup` 返回 410。入账只走充值/订单确认。
8. 无对应能力码看不到经营菜单。网关代码仍不 `UPDATE accounts`。

## 本阶段刻意不做

真实 PSP、开票、GPU 开通编排、SKU 商品目录、KYC、`product_package`、赠送/套餐抵扣。
