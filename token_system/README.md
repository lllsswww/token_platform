# 阶段 10：算力资源接入（GPU）

`token_system` 实现建设路径阶段 01–10。本阶段纳管自建 GPU 推理：常驻副本 Allocate/Release，GPU 时长进入既有 `usage_event.extra_usage.compute_usage`。推理进程没有账户、价格、订单代码。网关无特殊分支，自建与第三方走同一 Forward。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 登录、能力码、配置；计算池/实例只读元数据；Allocate 代理到算力进程 |
| API Gateway | `http://127.0.0.1:8080` | 转发；不直连 kube-apiserver |
| Metering | `http://127.0.0.1:8082` | 用量清洗；内部 `POST /internal/v1/usage/report` 接收 GPU 时长 |
| Billing | `http://127.0.0.1:8083` | 资金域。本阶段 GPU 只计量不乘价 |
| Compute | `http://127.0.0.1:8084` | 资源层 Allocate/Release；周期上报实例时长。不读 accounts |
| Inference | `http://127.0.0.1:18090` | OpenAI 兼容入口；启动时 Allocate 一次并保持 running |
| fakeupstream | `http://127.0.0.1:18080` | 开发用模型后端。生产换成 vLLM 等引擎 |

中间件顺序不变：`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

## 计量口径

本阶段上报 **实例级时长**：`gpu_seconds = gpu_count × 本采样窗口秒数`。写入 `extra_usage.compute_usage`，可缺 `token_id`，必有 `instance_id`。资源层不写 ledger，不新建计费表。请求级 Token 仍只由网关采集。

LocalAllocator 模拟单集群 GPU 池（capacity 卡数）。换 Kueue/多集群时替换 Allocator 实现，不改推理 API。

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
```

运维 UI：

```powershell
cd web
npm install
npm run dev
```

浏览器打开 `http://127.0.0.1:5173`。引导账号 **`admin` / `admin123`**。

```env
COMPUTE_HTTP_ADDR=127.0.0.1:8084
COMPUTE_URL=http://127.0.0.1:8084
INFERENCE_HTTP_ADDR=127.0.0.1:18090
INFERENCE_BACKEND_URL=http://127.0.0.1:18080/v1
INFERENCE_MODELS=demo-gpu
METERING_URL=http://127.0.0.1:8082
COMPUTE_SAMPLE_INTERVAL=30s
```

## 验收路径

1. 用 `admin` 登录，`GET /api/v1/auth/me` 含 `compute.pool.read`、`compute.instance.read`。
2. 计算池页能看到预置 `local-gpu`：容量、已用、剩余、节点 Ready。池上没有价格。
3. 启动推理进程后，实例页出现 `demo-gpu` 且状态 `running`。
4. 渠道页把推理入口登记为 `self_hosted`，Base URL `http://127.0.0.1:18090/v1`。映射 `demo-gpu` → 该渠道。
5. 试调用 `POST /v1/chat/completions`（走网关，带 sk- Key）成功。网关头仍有 `X-Target-Channel`。
6. 实例页点「立即上报时长」，用量页出现带 `compute_usage.instance_id` 的事件（租户显示为平台资源）。账单 compute 列保持 0。
7. 释放实例后状态 `released`，计算池余量增加。推理进程内搜不到 accounts / ledger。

## 本阶段刻意不做

RAG/Agent、每请求抢卡、多集群联邦、在推理层鉴权限流、资源层读账户、GPU 自动售卖（阶段12）、网关直连 kube-apiserver。
