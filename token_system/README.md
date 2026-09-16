# 阶段 11：AI 平台层（RAG / Agent）

`token_system` 实现建设路径阶段 01–11。本阶段把知识库问答和有限步 Agent 做成无业务逻辑的 Data Plane：鉴权、限流、配额、Freeze 仍只在客户端入口执行一次。AI 进程没有账户、价格、订单代码。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 登录、能力码、知识库/工具/Agent 元数据、对象上传 |
| API Gateway | `http://127.0.0.1:8080` | 转发；内部步带 `X-Parent-Request-Id` 时跳过 Freeze/Charge |
| Metering | `http://127.0.0.1:8082` | 用量清洗。父请求只落一条 `usage_event` |
| Billing | `http://127.0.0.1:8083` | 资金域。只对父事件 Charge |
| Compute | `http://127.0.0.1:8084` | GPU Allocate/Release |
| Inference | `http://127.0.0.1:18090` | OpenAI 兼容入口 |
| AI Platform | `http://127.0.0.1:8085` | RAG / Agent 编排；内部回打网关 |
| fakeupstream | `http://127.0.0.1:18080` | 开发用模型后端 |

中间件顺序不变：`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

## 计量与资金

1. 客户端请求走完整闸门（含 Freeze）。
2. AI 内部逐步调用回打网关，Header 带 `X-Internal-Key` 与 `X-Parent-Request-Id`。
3. 内部步跳过 RateLimit / Quota / Freeze，Collector 只把 tokens 记入父事件 `extra_usage.steps`。
4. 父请求结束投递 **一条** `usage_event`（父 `request_id`）。计费只对这一条 Charge。
5. AI 层不持有用户 `sk-`，不查余额。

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

```env
AI_HTTP_ADDR=127.0.0.1:8085
AI_GATEWAY_URL=http://127.0.0.1:8080
AI_INTERNAL_KEY=phase11-internal-dev-key
AI_CHAT_MODEL=demo-gpu
AI_DEFAULT_MAX_STEPS=20
OBJECT_STORE=fs
OBJECT_FS_ROOT=data/objects
```

对象存储默认本地目录。若要 MinIO，启动 compose 里的 minio 后设 `OBJECT_STORE=minio`。

## 验收路径

1. `GET /api/v1/auth/me` 含 `kb.read` / `tool.read` / `agent.read`。
2. 渠道页新增一条 AI 渠道：Base URL `http://127.0.0.1:8085/v1`，探活 `/healthz`，类型 `openai_compat` 或 `custom`。密钥可填任意占位。
3. 知识库页创建库并上传 `.txt`/`.md`，索引状态变为就绪。不必给知识库绑定对外模型名。
4. Agent 页创建定义、勾选 `time_now` 或 `kb_search`，映射 `agent-xxx` → 同一 AI 渠道。
5. 试调用带 sk- Key，选一个已有推理模型；需要 RAG 时再勾选知识库。页面展示步数与 request_id。RAG 有引用片段。映射里需要至少有一条对外名指向 AI 渠道 `http://127.0.0.1:8085/v1`。
6. 用量页该 `request_id` 只有一条事件，`extra_usage` 含 `steps` / `step_count`。内部步没有第二条账单。
7. 知识库未就绪返回 `KNOWLEDGE_BASE_UNAVAILABLE`（503）。Agent 把 max_steps 调成 1 且勾选工具，返回 `AGENT_STEP_LIMITED`（429）。
8. AI 进程内搜不到 accounts / ledger / price。

## 本阶段刻意不做

微调训练全流程、AI 层做 Key/限流/扣费、逐步事件与父事件各扣一次钱、在编排代码写死工具 URL、GPU/存储商品化售卖（阶段12）。
