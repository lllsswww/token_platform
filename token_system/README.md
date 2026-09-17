# 阶段 12：多资源商品化售卖

`token_system` 实现建设路径阶段 01–12。本阶段把 Token 能力与 GPU（以及存储/网络占位规格）做成可下单的 SKU：支付成功后编排开通，绑定规则来自配置表，账单四列能汇总 compute。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 登录、能力码、目录/套餐/开通/资源、快照（含租户模型白名单） |
| API Gateway | `http://127.0.0.1:8080` | 转发；内部步带 `X-Parent-Request-Id` 时跳过 Freeze/Charge |
| Metering | `http://127.0.0.1:8082` | 用量清洗 |
| Billing | `http://127.0.0.1:8083` | 资金域、订单支付、OrderPaid 开通编排 |
| Compute | `http://127.0.0.1:8084` | GPU Allocate/Release |
| Inference | `http://127.0.0.1:18090` | OpenAI 兼容入口 |
| AI Platform | `http://127.0.0.1:8085` | RAG / Agent |
| fakeupstream | `http://127.0.0.1:18080` | 开发用模型后端 |

中间件顺序不变：`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

## 商品与开通

1. 目录 SKU 单价只引用已发布 `price_plan`（填 `sku_code` / `unit_price`），不在 `resource_sku` 写死单价。
2. 下单会 `PreviewPlan`：must_bind 自动展开；按量 SKU 开通款为 0（后续按用量扣）；包月规格计入订单金额。
3. 预付余额单确认后 TopUp 并完成。资源单确认后变为 `paid`，开通成功才 `completed`。失败回滚，错误码 `BUNDLE_BINDING_VIOLATION` / `INSUFFICIENT_RESOURCE_INVENTORY` / `SKU_OFF_SHELF`。
4. GPU 调用算力层 Allocate，`resource_instance.instance_id` 等于 `compute_instance.instance_id`。存储/网络本阶段 Fake Provider。
5. 开通成功的 Token SKU 把模型白名单写入快照；网关只读，空名单不额外限制。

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
go run ./cmd/compute
go run ./cmd/inference
go run ./cmd/aiplatform
```

运维 UI：

```powershell
cd web
npm install
npm run dev
```

浏览器打开 `http://127.0.0.1:5173`。引导账号 **`admin` / `admin123`**。

## 验收路径

1. `GET /api/v1/auth/me` 含 `sku.read` / `provisioning.read`。
2. 目录页至少看到 Token 与 GPU 两类在售 SKU，价格只读；改价走价格页。
3. 下单 GPU：预览里自动带上网络和存储。确认支付后出现开通任务；成功后「我的资源」有绑定关系。
4. 库存不足或下架返回明确错误，任务状态没有 PARTIAL。
5. 有 GPU 用量后出账，账单 Compute 列可以为非零。
6. 代码内搜不到 `pricing_config` / `product_package`；资源域没有 kubectl。

## 本阶段刻意不做

高可用与全链路追踪（阶段13）、自研完整 IaaS、复杂商务折扣引擎、真实交换机/OSS（只留 Provider 接口）。
