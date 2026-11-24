# 集群代理任务通道

本文是控制面与集群内代理之间的契约。代理负责在本集群里执行一条任务并回写结果。开通**默认不走这个队列**。`PROVISION_EXECUTOR=agent`（控制面和 billing 必须相同）时，GPU、存储、网络的开通和释放会入队。付款回调和重试请求在入队后就返回，billing 和控制面里的驱动按 `provisioning_step` 接着做，直到回写或超时。留空的 `PROVISION_TASK_WAIT` 是 15 分钟。控制面和 billing **不**连接 Kubernetes、VAST 或 UFM，也**不**保存 kubeconfig。集群内的 `cmd/agent` 只执行 `gpu.deploy` / `gpu.release`。

现场规格按 2026-11-17 确认的开发期默认值落地（对应方案 §10.7）：

| 项 | 开发期默认 |
| --- | --- |
| 存储 | `ParallelFS` 后面是 VAST NFS View + CSI PVC + 目录硬配额 |
| 推理 | 私有仓库（Harbor）里的 vLLM v0.32.0；代理创建 Deployment + Service |
| 模型文件 | VAST 只读 View |
| 控制面连通 | 代理主动 HTTPS 长轮询。生产身份是 mTLS；本批用 bearer 代替，不引入 cert-manager |
| 数据面 | 直连网络 |
| 网络 | UFM 管 PKey；不向客户承诺带宽硬限制 |
| 存储保留 | GPU 释放后默认再留 7 天（`catalog.DefaultStorageRetain`） |
| 密钥 | Kubernetes Secret，不用 Vault |

## 不在这条通道里的事

- 默认配置（`PROVISION_EXECUTOR=local`，或不设置）下，开通 saga 仍直接调用本机算力分配器和 `ObservedStorage` / `ObservedNetwork`，不写这个队列。
- `PROVISION_EXECUTOR=agent` 时，只有 GPU、存储、网络的开通和释放入队（`gpu.deploy` / `gpu.release` / `storage.create` / `storage.release` / `network.attach` / `network.release`）。校验绑定、选择集群、写入绑定、结算预付仍在平台进程里做，并写入 `provisioning_step`。进程重启后，驱动从这些步骤接着做，不重新入队已经成功的一步。等不到回写就失败，并走原来的补偿（对已经入队的实例再写一条释放任务）。补偿先等这一步自己的释放；释放还在排队时，迟到的开通成功会取消释放，实例继续往下开通。释放正被某个代理领着时，迟到的成功先记在这条开通任务上（状态仍是 `timed_out`，`error` 为 `late_success`），等租约结束、释放回到排队后再取消释放并继续开通。释放已经成功时，迟到的成功仍是 `TASK_CLOSED`。若代理在释放被取消之后仍然删掉了实例并回写成功，平台不再把这台实例留在运行中。控制台上对已开通订单的人工释放只入队就返回，实例仍显示运行，驱动要等代理确认删除后才标成已释放并退回库存；超时或失败后再点一次会重新派发。强制释放仍在这次请求里等回写。
- 没有管理端登记接口。登记是 `Book.Enroll`，或直接写入令牌的 SHA-256。
- 下单在带 `bind_to` 时调用 `catalog.PlanBindTo`，并把结果写入 `purchase_anchor`（批次 5F）。不带 `bind_to` 的订单与以前一样。
- 节点级 `inventory.GPUHolds`：`creating` 全部计入；`running` 只计入上报里还没标成 `allocated` 的卡。见文末。池级 `UsedGPUs`（没有节点上报时）仍是 `creating` 和 `running`。
- 开通要改走队列时才有新的环境变量：`PROVISION_EXECUTOR=local|agent`（默认 `local`）和 `PROVISION_TASK_WAIT`（只在 `agent` 时使用，默认 15 分钟，最长 24 小时）。

## 身份

每个集群一把 bearer 令牌。库里只存 `SHA-256` 的 64 位十六进制（`clustertask.HashToken`），明文不落库。令牌长度 16–256，不能含空白。

```sql
INSERT INTO cluster_agent (cluster_ref, token_hash, status)
VALUES ('cluster-a', '<sha256 hex>', 'enabled');
```

同一把令牌不能登记给另一个集群（`token_hash` 唯一）。同一集群再次登记会换掉旧令牌并保持 `enabled`。`status` 不是 `enabled` 的集群，和未知令牌一样，返回 401 `AGENT_UNAUTHORIZED`，不区分「没有」和「停用」。

生产环境应用 mTLS 证明集群身份。bearer 是开发期替身。入口 Nginx 的控制台和门户 vhost 会转发 `Authorization`，否则令牌到不了控制面。

## HTTP

都是 `POST`，不走用户会话，不查 CSRF（前缀 `/agent/v1/`）。请求体最大 32KB，未知字段拒绝。空 body 当作空对象。

| 路径 | 作用 |
| --- | --- |
| `/agent/v1/heartbeat` | 刷新 `cluster_agent.last_seen_at`。body `{owner?}`，响应 `{ok, cluster_ref}` |
| `/agent/v1/tasks/claim` | 领取。body `{task_id?, wait_sec?, owner?, kinds?}` |
| `/agent/v1/tasks/:id/result` | 回写。body `{status, outputs?, error?, owner?}` |

`wait_sec` 只在 HTTP 层，0–20 秒，每 200ms 看一次队列。队列接口本身不等待。

`kinds` 可选。缺省或空数组时，匿名领取仍是本集群最老的一条，与以前相同。非空时只领这些类型，未知类型是 400 `INVALID_TASK`。指定 `task_id` 时不按 `kinds` 过滤。`cmd/agent` 只传 `gpu.deploy` 和 `gpu.release`，存储和网络任务继续留在队列里。

领取和回写的响应是 `{task, replay}`。没有任务时领取返回 200 `{"task":null}`。

`Authorization: Bearer <token>`。任务号里的 `:` 在 URL 里要转义成 `%3A`。

### 错误

正文始终是 `{error, code, request_id}`。`error` 是中文说明。

| HTTP | code | 何时 |
| --- | --- | --- |
| 401 | `AGENT_UNAUTHORIZED` | 没有令牌、令牌不对、集群已停用 |
| 503 | `CLUSTER_AGENT_NOT_CONFIGURED` | 进程没有接上队列（正常的控制面进程会接上） |
| 400 | `INVALID_TASK` | 任务号、类型、参数、owner、`wait_sec` 不合法 |
| 404 | `TASK_NOT_FOUND` | 没有这个任务，或任务属于别的集群 |
| 409 | `TASK_CONFLICT` | 同一个任务号，参数不一致 |
| 409 | `TASK_LEASE_HELD` | 别的代理还握着有效租约 |
| 409 | `TASK_CLOSED` | 已结束，又交来一份不同的结果 |
| 409 | `TASK_NOT_CLAIMED` | 还没领到，或领的人不是这次回写的 owner |

数据库错误走 500，正文不带 SQL。

## 任务

任务号 1–64 字符，只含字母、数字和 `._:-`。集群名去掉首尾空白后不超过 256 个字，不能含空格或控制字符（中文可以）。`owner` 空则记为 `agent`；否则是不超过 64 的可打印 ASCII。

类型只接受：`gpu.deploy`、`gpu.release`、`storage.create`、`storage.release`、`network.attach`、`network.release`。

`params` / 成功时的 `outputs` 必须是 JSON 对象，最大 32KB，按键排序后比较。空或 `null` 当成 `{}`。

状态：

```text
pending → claimed → succeeded
                  → failed
pending|claimed → timed_out   （deadline_at <= now）
timed_out → succeeded   （仅限带 instance_id 的开通任务；配对的释放还没被领取、也还没成功。仍在排队的释放同时改为 cancelled）
timed_out 保持 timed_out     （开通任务的释放正被领着：回写 200，结果先记下，error 为 late_success，实例先不改成运行）
cancelled|timed_out → succeeded （仅限释放任务：代理报告实例已经删掉。取消之后的回写 error 为「删除发生在取消之后」）
释放已经成功时，迟到的开通成功仍是 TASK_CLOSED
claimed → pending             （lease_until <= now 且截止时间还没到；attempt 已加过，下次领取再加）
timed_out|failed|cancelled → pending （仅限释放任务，并且是调用方明确重试；入队本身不会把终态打开）
```

- 租约在入队时定好，代理不能延长。0 表示 30 秒（`DefaultLease`），按整秒，1 秒到 30 分钟。
- 截止时间 0 表示现在起 15 分钟（`DefaultDeadline`），必须晚于现在，且不超过 24 小时。
- 同一 owner 在租约有效期内再次领取，返回同一条，**不**增加 attempt，**不**延长租约。
- 已结束的任务按任务号再领，返回存好的结果，`replay=true`。
- 相同的回写（状态 + 规范化后的 outputs，或失败时的错误文本）是重放；不同的结果是 `TASK_CLOSED`。
- 同一个任务号、同一集群、同一类型、同一份规范化参数，再次入队返回已有行，即使已经结束。参数不同是冲突。入队不会把终态打开。
- 不带 `task_id` 领取：先还这个 owner 手上仍有效的租约，否则取本集群最老的 `pending`（`created_at`，再比 `task_id`）。

失败回写必须有去掉空白后非空的 `error`（按符文边界截到 512 字节）。成功回写不能带 `error`。

## 表

`store.Migrate` 用 `CREATE TABLE IF NOT EXISTS` 补这三张表，对已有库再跑一次也安全。

- `cluster_agent`：主键 `cluster_ref`，唯一 `token_hash`，`status`，`last_seen_at`
- `cluster_task`：主键 `task_id`，索引 `idx_cluster_task_claim (cluster_ref, status, created_at, task_id)`，`lease_sec` 默认 30
- `purchase_anchor`：追加购买。主键 `order_no`，`anchor_instance_id`，`tenant_id`，`cluster_ref`，`status`，`storage_retain_until`（NULL 表示存储和 GPU 同一生命周期）

## 追加购买 bind_to

`catalog.PlanBindTo` 只做校验，不读库存，也不写订单。下单（批次 5F）在它通过之后，再按原实例所在集群检查可售量，通过才把这一行写入 `purchase_anchor`。原集群不够时返回「原集群资源不足」，不改选其他集群；错误文本不含集群名。客户页面只显示实例号。

- 新订单必须落在原实例所在集群。请求里若写了别的集群，拒绝，错误是「追加购买只能落在原实例所在的集群」，**不出现集群名字**（租户侧不展示集群）。
- 买家必须是原实例的租户，否则「不能把资源追加到其他租户的实例」。
- 规划器写出的状态只有 `active`。
- `RetainFor` 为 0 时用 7 天；`SameLifecycle` 时不写保留截止时间。
- `store.SavePurchaseAnchor` 对完全相同的行再写一次是空操作；同一订单号内容不同则拒绝。

## GPU 占用

节点级可售量用 `inventory.GPUHolds`，再由 `ApplyGPUHolds` 从空闲卡里减去。

- `creating` 全部计入。副本还没被采集器标成 `allocated`。
- `running` 只计入「同集群、同节点、同型号」的上报 `allocated` 还没盖住的部分。型号比较不区分大小写。
- 没有节点名的 `running`（节点级分配之前的实例）用同集群同型号、命名节点上多出来的 `allocated` 去抵。抵完仍多出来的卡，再按原来的方式摊到各节点。

因此：采集器已经把运行中的 Pod 算进 `allocated` 之后，这张卡不会再因为 `running` 被扣第二次。没有 Pod 的本机实例（上报里 `allocated` 是 0）仍然扣 `running`，默认的本机分配器不会因为这条改动超卖。池级 `store.UsedGPUs` 不看上报，仍统计 `creating` 和 `running`。

## GPU 工作负载

`cmd/agent` 使用集群内 ServiceAccount 或本机 kubeconfig（只在代理进程里），向平台领取任务。平台不保存 kubeconfig。

- Namespace：`t-<tenant_id>`。没有就创建。释放时不删 Namespace。
- Deployment：`replicas=1`，镜像默认 `vllm/vllm-openai:v0.32.0`，`--tensor-parallel-size` 等于 `gpu_count`，申请 `nvidia.com/gpu`。名字是 `instance_id`（须为 DNS-1123）。
- Service：ClusterIP，端口 8000。回写地址 `http://<instance>.<namespace>.svc.cluster.local:8000`，另有 `api_key`、`engine_version`、`served_model`、`provider=vllm`。
- 标签：`token-platform/tenant-id`、`token-platform/instance-id`、`token-platform/order-id`、`token-platform/sku`。
- 同一名字再次执行不会创建第二份。截止时间前未就绪则删除 Deployment 和 Service。
- 释放参数带 `tenant_id`。缺了就失败，不猜 Namespace。
- 开通参数带 `order_id`（可空，空则标签用开通任务号）。
- 不挂存储卷，不改 PKey，不做 mTLS。模型路径是 `<model_root>/<model>`，默认 `/models/<model>`。卷在存储批次再挂；现在看不到文件的副本会在超时后被删掉。
- `nodeSelector` 的键默认 `nvidia.com/gpu.product`，值是任务里的 `gpu_type`。它必须和节点标签一致，否则副本排不上，超时后删除。

示例：`configs/agent.example.yaml`。`go run ./cmd/agent --config configs/agent.example.yaml --token <集群令牌>`。

## 模拟代理

`cmd/agentmock` 不创建任何 Kubernetes 对象，也不按 `kinds` 过滤。它领取一条 `claimed` 任务，回写：

```json
{"provider":"mock","kind":"<任务类型>","task_id":"<任务号>"}
```

`--once` 只领一次（队列空也退出）。默认每 2 秒再领。请求不带 `Origin`。
