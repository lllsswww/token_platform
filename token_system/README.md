# 阶段 13：高可用与可观测

`token_system` 实现建设路径阶段 01–13。本阶段只加固已有链路：多副本网关、故障预期、request_id 追踪、健康/告警/审计页。不加新的计费或 AI 玩法。

## 进程

| 进程 | 地址 | 职责 |
|------|------|------|
| Control Plane | `http://127.0.0.1:8081` | 登录、能力码、快照、健康/追踪/告警/审计聚合 |
| API Gateway | `http://127.0.0.1:8080` | 无状态转发；`/healthz` 探活、`/readyz` 快照就绪、`/metrics` Prometheus 文本 |
| Metering | `http://127.0.0.1:8082` | 用量清洗 |
| Billing | `http://127.0.0.1:8083` | 资金域；sweeper / 出账 / 轮询 Charge 用 Redis 租约防双跑 |
| Compute | `http://127.0.0.1:8084` | GPU Allocate/Release |
| Inference | `http://127.0.0.1:18090` | OpenAI 兼容入口 |
| AI Platform | `http://127.0.0.1:8085` | RAG / Agent |
| fakeupstream | `http://127.0.0.1:18080` | 开发用模型后端 |
| 入口（可选） | `http://127.0.0.1:8088` | Nginx 分流，无会话粘滞 |

中间件顺序不变：`RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward`

观测挂了转发仍可用。网关不把会话写进本地磁盘。

## 观测与审计

1. 访问日志是一条 JSON：`request_id`、`tenant`、`token_prefix`、`model`、`channel`、`status`、`latency`。密钥脱敏，不写 Authorization。
2. 客户端已带合法 `X-Request-Id` 则复用，贯穿网关 → 下游。
3. 时间线写在 Redis `trace:{request_id}`（24h），健康页用同一个 id 拼闸门与用量。
4. 配额 80%/90%、对账 mismatched、Kafka 积压、熔断走告警页 firing 列表，不建站内信。
5. `admin_audit` 只追加。能力码：`health.read` / `trace.read` / `alert.read` / `audit.read`。无码不出现菜单。
6. 配置快照版本写入 Redis `config:snapshot_version` 并 PUBLISH；网关短轮询作兜底。

## 故障预期

| 依赖 | 默认 | 说明 |
|------|------|------|
| Redis | `REDIS_FAIL_POLICY=allow` | 限流计数失败则告警并放行（可改 `deny`）。多实例探活/熔断状态在 Redis。 |
| Kafka | 可 `KAFKA_BROKERS=off` | 投递失败不改写客户端成功语义。积压超过 `KAFKA_LAG_ALERT`（默认 200）告警。 |
| MySQL | 网关热路径不查库 | 控制面/计费不可用时转发仍走快照。 |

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

第二份网关（无粘滞轮转）：

```powershell
$env:GW_HTTP_ADDR="127.0.0.1:18088"
$env:INSTANCE_ID="gw-b"
go run ./cmd/gateway
```

入口分流：

```powershell
docker compose -f deploy/docker-compose.lb.yml up -d
```

试调用打 `http://127.0.0.1:8088`。停掉其中一台网关，`/readyz` 失败的实例会被摘掉，另一台继续转发。

运维 UI：

```powershell
cd web
npm install
npm run dev
```

浏览器打开 `http://127.0.0.1:5173`。引导账号 **`admin` / `admin123`**。重新登录一次以拿到新的观测能力码。

## 验收路径

1. 两份网关 + 入口；砍掉一台后试调用仍成功，响应带 `X-Request-Id`。
2. 健康页能看到错误率、P99、lag、对账、熔断（不超过 8 个指标；红/黄/灰）。
3. 用一个 request_id 在「请求排查」看到闸门与下游耗时；试调用页可跳转。
4. 对账 mismatched 或 Kafka 积压会出现在告警页，而不是只打日志。
5. 吊销 Key / 发布价格 / 确认充值后，审计页有对应追加记录。
6. 阶段 01–12 的页面、能力码和中间件顺序都还在。

## 本阶段刻意不做

新计费玩法、新 AI 能力、替换网关技术栈、站内信/邮件中心、多地域容灾、完整安全合规认证。
