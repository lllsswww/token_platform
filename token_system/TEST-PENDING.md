# 待在运营环境验证

本文件记录已经实现、但开发机没有对应环境、因此还不能当成通过的检查。夹具测试只证明解析和流程。部署到运营环境后由用户统一测试。

## 批次 5C：GPU 推理副本

开发机情况（2026-11-20）：有 kubectl 客户端，但 `KUBECONFIG` 为空，`%USERPROFILE%\.kube\config` 不存在，`kubectl config get-contexts` 没有上下文。没有可创建工作负载的集群。下列项用 httptest 夹具验证过请求形状和超时删除，**没有**对真实 kube-apiserver 执行。

1. **创建工作负载**
   - 未测：在真实集群的租户 Namespace `t-<tenant_id>` 里出现 `replicas=1` 的 vLLM Deployment 和 ClusterIP Service。
   - 原因：本机没有 Kubernetes。
   - 建议：在目标集群部署 `cmd/agent`（`configs/agent.example.yaml`，in-cluster ServiceAccount），`PROVISION_EXECUTOR=agent`，下一笔 GPU 订单。确认对象标签为 `token-platform/tenant-id`、`token-platform/instance-id`、`token-platform/order-id`、`token-platform/sku`，回写的 `endpoint` 能从平台网关访问，`/health` 在模型加载后变就绪。
2. **超时删除半成品**
   - 未测：真实 apiserver 上，副本在截止时间前未就绪时 Deployment 和 Service 被删除，Namespace 仍在。
   - 原因：本机没有 Kubernetes。
   - 建议：把镜像指到一个不存在的仓库或把 `model_root` 指到空目录，确认任务失败后两个对象消失。
3. **节点标签**
   - 未测：`nvidia.com/gpu.product` 的值是否等于池的 `gpu_type`。不一致时副本排不上，会在超时后被删掉。
   - 原因：本机没有 GPU 节点。
   - 建议：对照节点标签和 SKU 的 `gpu_type`。不一致时改 `gpu_node_label`，或把池的型号写成节点标签的值。
4. **占用不双扣**
   - 未测：采集器把该 Pod 算进 `allocated` 之后，同一张卡不会再因为 `compute_instance.status=running` 被扣第二次。公式有夹具（`TestRunningCardsAlreadyAllocatedAreNotHeldAgain`）。`GPUHolds` 的 SQL 没有对真实 MySQL 跑过。
   - 原因：本机这次没有用 MySQL 跑 `go test -tags live`，也没有集群上报。
   - 建议：在运营库插入一条 `running` 实例和同节点的 `cluster_gpu.status=allocated`，看节点可售量只按空闲卡减少、不把这张卡再减一次。再插入一条 `creating`，确认它仍然减少可售量。
5. **模型文件**
   - 未测：Pod 能读到 `<model_root>/<model>`。本批不挂存储卷（存储批次再挂）。
   - 原因：本机没有 VAST，也没有集群。
   - 建议：在挂上只读模型卷之前，用一份节点上已经存在的模型路径做一次开通；看不到文件的副本应在任务超时后被删除。

## 批次 8C：VAST 与 UFM 只读采集

开发机情况（2026-11-20）：没有 VAST VMS，也没有 UFM。下面几项用录制的 HTTP 夹具验证过解析和「只发 GET、失败省略该类」。**没有**向真实 VAST 或 UFM 发过请求。

1. **VAST 容量与配额**
   - 未测：`GET /api/clusters/`、`GET /api/quotas/`（以及 endpoint 留空时的 `GET /api/vippools/`）在现场 VAST 5.x 上的字段名和分页是否与夹具一致。
   - 原因：本机没有 VAST。
   - 建议：在集群内用采集器配置里的只读账号执行 `go run ./cmd/collector --config <现场 yaml> --once`。确认报文里有一条 `storage[]`：`accounting` 为 `quota`，`capacity_total_gb` 约等于集群可用容量（GiB，向下取整），`fabric` / `network_id` / `endpoint` 与配置一致。目录配额的 `hard_limit` 不应被当成池子的总量。查询失败时这一类键不出现，已有库存行保持原样。
2. **UFM 端口遥测**
   - 未测：`GET /ufmRest/telemetry?type=history&...&attributes=[Infiniband_MBInRate,Infiniband_MBOutRate]` 在现场 UFM 上是否返回夹具那种 `data` + `members`。
   - 原因：本机没有 UFM。
   - 建议：同一条 `--once`。确认只有一条 `network[]`，`bandwidth_mbps` 是主机端口的链路容量（EDR 4x 为 100000），不是 `Infiniband_MBInRate` 的当前值；交换机对端没有被再加一次。链路 down 时 `healthy` 为 false，带宽数字仍在。不要出现对 `/ufmRest/resources/pkeys` 的写请求。
3. **记账模式不被公式改动**
   - 未测：上报写入真实 MySQL 后，`cluster_storage.accounting` / `cluster_network.accounting` 变为 `quota`，`overcommit_ratio` 保持原来的值。
   - 原因：本批没有对运营库跑 `go test -tags live`。夹具只检查报文里带 `accounting=quota` 且不带 `overcommit_ratio`。
   - 建议：先把目标改成 quota 以外的比例（例如 1.5），再跑一轮采集，确认比例仍是 1.5、模式是 quota。可售量公式仍是批次 1C 的实现，本批没有改。

## 内部协议转换（LiteLLM）

开发机没有 LiteLLM-Proxy，也没有 Claude、Gemini 或 DashScope 原生账号。下列项用 httptest 夹具验证过转发头、探活路径和拒绝规则，**没有**向真实转换服务或厂商发过请求。

1. **对话与流式 usage**
   - 未测：网关把 `adapter=litellm` 的请求转到 `LITELLM_BASE_URL`，响应里的 usage 与厂商控制台一致，流式最后一帧带 usage。
   - 原因：本机没有 LiteLLM，也没有对应厂商密钥。
   - 建议：在集群内部署 LiteLLM，只开放给网关。配置 `LITELLM_BASE_URL` 和 `LITELLM_TIMEOUT_MS`，建一行 Claude 渠道，别名形如 `anthropic/claude-sonnet`。用客户 `sk-` 各打一次非流式和流式，对照厂商控制台的 token。确认 LiteLLM 的 fallback、重试和预算是关闭的。
2. **超时与熔断**
   - 未测：渠道超时大于转换服务超时；一家厂商熔断时另一家渠道仍可用。
   - 原因：本机没有该服务。
   - 建议：把厂商超时调得很短，确认客户请求结束后上游不再继续生成。再让 Claude 连续失败，确认 Gemini 渠道的熔断状态仍是关闭。
3. **探活**
   - 未测：网关对 `{LITELLM_BASE_URL}/models` 带内部跳转 Key 的 GET 在现场返回 2xx。
   - 原因：本机没有该服务。
   - 建议：在路由观测里看该渠道探活地址含 `/v1/models`，状态为健康。不要把探活打到厂商根路径。

## 网关响应缓存

开发机用内存夹具验证了键、命中、同进程合并、计费跳过和 Redis 故障放行。**没有**连接真实 Redis，也没有起两个网关进程。

1. **多实例命中与重复回源**
   - 未测：两个网关进程共享同一 Redis 时，进程 A 写入的 `resp:v1:*` 能被进程 B 以 `X-Response-Cache: hit` 回放；两个进程同时未命中时各打一次上游，互不相等。
   - 原因：本机夹具不连接真实 Redis，也没有第二个网关进程。
   - 建议：核对备份覆盖 `resp:v1:*`、落盘加密，以及 ACL 只允许网关读写该前缀。再把 `RESPONSE_CACHE=exact` 写入 `deploy/server.env` 并升级。确认 `configs/local.env` 出现 `RESPONSE_CACHE`、`RESPONSE_CACHE_TTL`、`RESPONSE_CACHE_EPOCH`，且已有密钥未被轮换。滚动重启两份网关。同一租户对同一向量请求先打到实例 A，再打到实例 B，第二次响应头为 `hit`，网关到渠道的请求只有第一次。用量表有两条不同 `request_id`，第二条 `response_cache` 为 `hit`，token 与第一条一致，成本账单只有第一条。同时打到两个实例的相同未命中请求允许各打一次上游。把 epoch 加 1 并重启后，下一次为 `miss`。把开关改回 `off` 并重启后，相同请求再次打到上游，且不再写入。
