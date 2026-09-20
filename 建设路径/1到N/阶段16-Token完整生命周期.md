# 阶段16：Token 完整生命周期

## 1. 本阶段目标

- **要解决的问题**：阶段02 只执行 `active` / `revoked`。运营需要 pending 首次成功激活、冻结/解冻、过期、轮换、IP 白名单（CIDR）、黑名单。
- **为什么放在支付之前**：真实客户 Key 泄漏时必须立刻冻住；轮换必须在收款之前可用。不改账本。

本阶段验收口径：**frozen / expired / 黑名单 / CIDR 未命中一律拒绝且不转发；pending Key 首次成功请求后变为 active；轮换期内新旧 Key 行为与配置一致；吊销/冻结删缓存后新请求立即失败；日志只有 token_prefix，无明文 Key。**

## 2. 本阶段系统边界

**包含：**

- 执行 `token.status`：`pending` / `active` / `frozen` / `expired` / `revoked` / `rotating`
- 冻结/解冻、过期扫描或鉴权时判断 `expire_at`
- 轮换：签发新哈希，旧 Key 在宽限 TTL 内仍可用（配置化）
- IP 白名单 CIDR；可选黑名单（哈希或 prefix）
- 状态变更继续走现有「删 Redis 缓存」路径

**明确不包含：**

- SSO（阶段19）
- 网关根据余额把 Token 冻掉（欠费是租户状态，阶段18）
- 把 IP 策略写成完整 WAF
- rpm/tpm 在 Token 表上执行（仍走限流表）

## 3. 核心功能

### 3.1 状态机

```
pending --首次上游成功--> active --冻结--> frozen --解冻--> active
                |                              |
                +--expire_at 到期--> expired   +--吊销--> revoked
active --轮换--> rotating（旧+新）--宽限结束只留新--> active
任何非 revoked 都可吊销到 revoked（终态）
```

- pending：鉴权可通过，计费 Freeze 照常；**首次 Forward 成功**后 Control Plane/内部接口把状态改为 active（异步，失败不改客户端成功语义）。
- frozen / expired / revoked：Auth 拒绝。
- rotating：Auth 同时认旧哈希与新哈希，直到配置的 `rotate_grace_sec` 结束，旧哈希作废。

### 3.2 IP 白名单

- Token 可空 `ip_allowlist`（CIDR 数组 JSON）。空=不限制。
- 从 `X-Forwarded-For` 最左或直接 RemoteAddr 取客户端 IP，规则写进配置（不要两种混用）。
- 未命中 403 `IP_NOT_ALLOWED`（与架构 G1 / 阶段02 口径一致，不要新造 `TOKEN_IP_DENIED`）。

### 3.3 黑名单

- Redis set `token:blacklist:{hash}`，TTL 或永不过期由吊销/风控写入。
- Auth 在缓存命中前先查黑名单。

### 3.4 界面

| 页面 | 做什么 |
|------|--------|
| Token | 增加：冻结/解冻、轮换（展示一次新明文）、CIDR 编辑、状态列含 pending/frozen/rotating |
| 黑名单 | 只读+解除（需 `token.write`） |

签发弹窗仍只展示一次明文。能力码沿用 `token.read` / `token.write`，轮换不要新造「超管」后门。

## 4. 相对现有代码

| 位置 | 现状 | 本阶段 |
|------|------|--------|
| `internal/store` `token` | status 默认 active；expire_at 可空未强制执行于所有路径 | 补齐状态与 ip_allowlist |
| `internal/tokenstore` | 缓存元数据；吊销删缓存 | 缓存字段加 status、cidrs、rotate_peer_hash |
| Auth 中间件 | invalid/expired/revoked/tenant inactive | 加 frozen、ip、blacklist、rotating |

禁止明文 Key 入访问日志、审计详情、Kafka usage 消息。Auth 只做身份（G1），不做 TLS、不读余额。TLS 在 Ingress。

## 5. 数据设计

### 5.1 `token` 增量

| 字段 | 说明 |
|------|------|
| status | 本阶段开始执行六态；默认仍 `active`（已有行不变） |
| ip_allowlist | JSON 数组，可空 |
| rotated_from_id | 可空，轮换链 |
| rotate_expire_at | 旧 Key 宽限截止 |

不把 rpm/tpm 执行挪到本表。

### 5.2 Redis

```text
token:{hash}                 元数据 JSON（含 status、cidrs）
token:blacklist:{hash}       存在即拒绝
```

状态变更必须删 `token:{hash}`。

### 5.3 本阶段错误码

| HTTP | 码 | 何时 |
|------|-----|------|
| 401 | TOKEN_FROZEN | frozen |
| 401 | TOKEN_EXPIRED | expire_at 已过或 status=expired（已有码则复用） |
| 401 | TOKEN_REVOKED | 已有 |
| 403 | IP_NOT_ALLOWED | CIDR 未命中 |
| 403 | BLACKLISTED | 命中平台黑名单 |
| 401 | TOKEN_PENDING_LIMIT | 仅当配置「pending 禁止调用」时；默认 pending 允许调用 |

## 6. 可扩展性

轮换新旧行为必须配置化（宽限秒数、pending 是否可调用）。禁止按租户 id 写死「免 CIDR」。

## 7. 下一阶段

**下一步：** 真支付（填 `PaymentProvider`）。Key 已能运营处置。
**当前不足：** 充值仍靠管理员人工确认。
