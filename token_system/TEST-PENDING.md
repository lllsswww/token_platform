# 待在运营环境验证

本文件记录已经实现、但开发机没有对应环境、因此还不能当成通过的检查。测试替身只证明解析和流程。部署到运营环境后由用户统一测试。

## 批次 5C：GPU 推理副本

开发机情况（2026-11-20）：有 kubectl 客户端，但 `KUBECONFIG` 为空，`%USERPROFILE%\.kube\config` 不存在，`kubectl config get-contexts` 没有上下文。没有可创建工作负载的集群。下列项用 httptest 测试替身验证过请求形状和超时删除，**没有**对真实 kube-apiserver 执行。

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
   - 未测：采集器把该 Pod 算进 `allocated` 之后，同一张卡不会再因为 `compute_instance.status=running` 被扣第二次。公式有测试替身（`TestRunningCardsAlreadyAllocatedAreNotHeldAgain`）。`GPUHolds` 的 SQL 没有对真实 MySQL 跑过。
   - 原因：本机这次没有用 MySQL 跑 `go test -tags live`，也没有集群上报。
   - 建议：在运营库插入一条 `running` 实例和同节点的 `cluster_gpu.status=allocated`，看节点可售量只按空闲卡减少、不把这张卡再减一次。再插入一条 `creating`，确认它仍然减少可售量。
5. **模型文件**
   - 未测：Pod 能读到 `<model_root>/<model>`。本批不挂存储卷（存储批次再挂）。
   - 原因：本机没有 VAST，也没有集群。
   - 建议：在挂上只读模型卷之前，用一份节点上已经存在的模型路径做一次开通；看不到文件的副本应在任务超时后被删除。

## 批次 8C：VAST 与 UFM 只读采集

开发机情况（2026-11-20）：没有 VAST VMS，也没有 UFM。下面几项用录制的 HTTP 测试替身验证过解析和「只发 GET、失败省略该类」。**没有**向真实 VAST 或 UFM 发过请求。

1. **VAST 容量与配额**
   - 未测：`GET /api/clusters/`、`GET /api/quotas/`（以及 endpoint 留空时的 `GET /api/vippools/`）在现场 VAST 5.x 上的字段名和分页是否与测试替身一致。
   - 原因：本机没有 VAST。
   - 建议：在集群内用采集器配置里的只读账号执行 `go run ./cmd/collector --config <现场 yaml> --once`。确认报文里有一条 `storage[]`：`accounting` 为 `quota`，`capacity_total_gb` 约等于集群可用容量（GiB，向下取整），`fabric` / `network_id` / `endpoint` 与配置一致。目录配额的 `hard_limit` 不应被当成池子的总量。查询失败时这一类键不出现，已有库存行保持原样。
2. **UFM 端口遥测**
   - 未测：`GET /ufmRest/telemetry?type=history&...&attributes=[Infiniband_MBInRate,Infiniband_MBOutRate]` 在现场 UFM 上是否返回测试替身那种 `data` + `members`。
   - 原因：本机没有 UFM。
   - 建议：同一条 `--once`。确认只有一条 `network[]`，`bandwidth_mbps` 是主机端口的链路容量（EDR 4x 为 100000），不是 `Infiniband_MBInRate` 的当前值；交换机对端没有被再加一次。链路 down 时 `healthy` 为 false，带宽数字仍在。不要出现对 `/ufmRest/resources/pkeys` 的写请求。
3. **记账模式不被公式改动**
   - 未测：上报写入真实 MySQL 后，`cluster_storage.accounting` / `cluster_network.accounting` 变为 `quota`，`overcommit_ratio` 保持原来的值。
   - 原因：本批没有对运营库跑 `go test -tags live`。测试替身只检查报文里带 `accounting=quota` 且不带 `overcommit_ratio`。
   - 建议：先把目标改成 quota 以外的比例（例如 1.5），再跑一轮采集，确认比例仍是 1.5、模式是 quota。可售量公式仍是批次 1C 的实现，本批没有改。

## 内部协议转换（LiteLLM）

开发机没有 LiteLLM-Proxy，也没有 Claude、Gemini 或 DashScope 原生账号。下列项用 httptest 测试替身验证过转发头、探活路径和拒绝规则，**没有**向真实转换服务或厂商发过请求。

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

开发机用内存测试替身验证了键、命中、同进程合并、计费跳过和 Redis 故障放行。**没有**连接真实 Redis，也没有起两个网关进程。

1. **多实例命中与重复回源**
   - 未测：两个网关进程共享同一 Redis 时，进程 A 写入的 `resp:v1:*` 能被进程 B 以 `X-Response-Cache: hit` 回放；两个进程同时未命中时各打一次上游，互不相等。
   - 原因：本机测试替身不连接真实 Redis，也没有第二个网关进程。
   - 建议：核对备份覆盖 `resp:v1:*`、落盘加密，以及 ACL 只允许网关读写该前缀。再把 `RESPONSE_CACHE=exact` 写入 `deploy/server.env` 并升级。确认 `configs/local.env` 出现 `RESPONSE_CACHE`、`RESPONSE_CACHE_TTL`、`RESPONSE_CACHE_EPOCH`，且已有密钥未被轮换。滚动重启两份网关。同一租户对同一向量请求先打到实例 A，再打到实例 B，第二次响应头为 `hit`，网关到渠道的请求只有第一次。用量表有两条不同 `request_id`，第二条 `response_cache` 为 `hit`，token 与第一条一致，成本账单只有第一条。同时打到两个实例的相同未命中请求允许各打一次上游。把 epoch 加 1 并重启后，下一次为 `miss`。把开关改回 `off` 并重启后，相同请求再次打到上游，且不再写入。

## 网关选路：多实例熔断

开发机用 httptest 测试替身验证了同一次请求内的切换、粘滞键和附加密钥轮换。**没有**起两个网关进程共享 Redis。

1. **一份网关打开熔断后，另一份不再把该渠道当作第一候选**
   - 未测：两个网关进程共享同一 Redis。进程 A 把某渠道打到熔断打开后，进程 B 的新请求不再先选该渠道。
   - 原因：本机没有第二个网关进程，测试替身里的内存计数不能代替两进程共享的熔断状态。
   - 建议：`FAILOVER_MAX_ATTEMPTS=2`，两个渠道都健康。只向实例 A 发送可切换失败，直到该渠道熔断打开。再向实例 B 发送同一模型的新请求，确认第一跳不是已打开的渠道。把开关改回 `1` 并重启后，失败不再切换，粘滞键和槽位计数停止被读取并按 TTL 过期。

## 公网暴露：入口、依赖口令与主机约束

开发机情况：没有 Docker 守护进程，没有 nginx，没有负载均衡、WAF、UFM 之外的任何公网组件。已做的只有：`bash -n deploy/install.sh`；用 Git Bash 运行生成函数写出入口配置；`go test ./deploy/test/` 读取生成的配置，按 nginx 的 location 匹配规则（精确、最长前缀、`^~`、正则按顺序）逐条核对路径白名单，并与控制面注册的全部路由和 `web/src/api.js` 里的前端调用对照（测试替身）；控制面登录入口按 Host 绑定、退出和知识库链接跟随请求域名的 `go test`（测试替身）。**没有**用真实 nginx 加载过生成的配置，也没有起过真实的三个监听。

1. **生成的 Nginx 配置能被 nginx 加载**
   - 未测：`nginx -t` 对 `deploy/nginx.generated.conf`（split 与 legacy 两种）通过；`map`、`limit_except`、`if` 的写法在 `nginx:1.27-alpine` 里行为与测试替身一致。
   - 原因：本机没有 nginx，也没有 Docker 守护进程。测试替身只证明匹配规则和我对规则的理解一致。
   - 建议：在运营环境填 `PORTAL_HOST`、`API_HOST`、`CONSOLE_HOST`、三组 `*_ALLOW`、`PUBLIC_SCHEME=https`，执行 `sudo bash deploy/install.sh`。确认脚本里 `nginx -t` 通过。分别对 legacy（只填一个域名）再做一次。
2. **三个监听的可达性**
   - 未测：公网入口只在 `EDGE_ALLOW` 内可达；控制台入口只在 `CONSOLE_ALLOW` 内可达；集群入口只在 `CLUSTER_ALLOW` 内可达，且只开放 `/agent/v1`、`POST /v1/inventory`。
   - 原因：本机只有一块网卡，没有负载均衡、办公网、集群出口三个来源。
   - 建议：从负载均衡、办公网、集群各自的出口，对三个端口各打一次预期路径和一次非预期路径。从不在白名单里的地址打三个端口，应得 403。运行 `sudo bash deploy/install.sh check`，split 形态下的入口检查应全部通过。
3. **无默认公网站点**
   - 未测：用 IP 或未知域名访问公网入口，`/login`、`/v1/models`、`/metrics`、`/internal/v1/config/snapshot` 都是 404。
   - 原因：同第 1 项。
   - 建议：`curl -k -H 'Host: x.example.net' https://<公网入口>/login`，以及直接用 IP。确认 `/healthz` 只在不带 `X-Forwarded-For` 时返回 200。
4. **负载均衡覆盖 X-Forwarded-For**
   - 未测：公网负载均衡覆盖（而不是追加）客户端自带的 `X-Forwarded-For`，网关按最左侧地址校验 Key 的来源白名单。
   - 原因：本机没有负载均衡。
   - 建议：给一个 Key 配来源白名单，从白名单外的地址带 `X-Forwarded-For: <白名单内地址>` 调用 `/v1/models`，应被拒绝。
5. **MySQL / Redis 口令与端口收口**
   - 未测：Compose 在已有数据卷上重新创建后，MySQL 和 Redis 只绑 `127.0.0.1`；填 `MYSQL_ROOT_PASSWORD`、`REDIS_PASSWORD` 后全部进程启动，升级里“用真实账号登录”的检查通过；填错口令时该检查失败并停下；Redis 口令下 `REDIS_FAIL_POLICY=deny` 在 Redis 不可用时拒绝调用。
   - 原因：本机没有 Docker 守护进程，只验证过 `docker compose config` 的展开结果。
   - 建议：按 README“更换依赖口令”先在库内改口令，再改 `server.env` 并 `upgrade`。从另一台机器 `nc -zv <平台机> 3307 6379 9092` 应不通。停掉 Redis 后用 `deny` 调用 `/v1/models`，应被拒绝；改回 `allow` 应放行。
6. **登录入口按域名绑定**
   - 未测：门户域名上用控制台账号登录（`entry=console`）被拒绝，控制台域名上用门户登录入口被拒绝；单点登录回调落在对应域名；退出登录和知识库下载链接使用请求所在域名和 `AUTH_PUBLIC_BASE` 的协议。
   - 原因：本机没有多个域名和 TLS。测试替身用构造的 Host 请求验证过判断逻辑。
   - 建议：用浏览器分别打开门户域名和控制台域名，用平台管理员账号在门户域名登录应失败；退出后落在门户登录页；在门户上传一份知识库文档并下载，链接域名是门户域名。
7. **门户页面在白名单后的完整可用性**
   - 未测：门户各页面（含开通状态推送 SSE `/api/v1/provisioning/events`、上传证件、知识库文档、素材图、支付跳转与回调、人脸核验回调）在门户白名单后端到端可用，上传大小限制符合 `EDGE_UPLOAD_MAX`。
   - 原因：本机没有真实 nginx。测试替身只核对了路径与方法被放行，且白名单覆盖了前端 `api.js` 里除控制台专用接口外的全部调用。
   - 建议：用一个租户账号走一遍：开通 GPU 订单看进度推送、上传 20m 以内与超过的文件、充值到支付回调、实名认证。门户域名下 `/api/v1/channels`、`/api/v1/tenants` 等控制台接口应是 404。
8. **支付回调与沙箱**
   - 未测：`PSP_SANDBOX=false` 下沙箱接口不可用；支付方回调打在门户域名并验签，验签失败被拒绝。
   - 原因：本机没有真实支付方。
   - 建议：确认 `configs/local.env` 里 `PSP_SANDBOX=false`、`PSP_NOTIFY_BASE` 是门户域名。用错误签名打回调，应被拒绝，订单状态不变。
9. **WAF、证书和公网负载均衡**
   - 未测：公网负载均衡后的 WAF 规则、连接限制、证书只覆盖门户和 API 域名。
   - 原因：不在本仓库内，开发机没有这些组件。
   - 建议：按 `docs/公网暴露落地方案.md` 部署，核对控制台域名不在公网 DNS 和证书里。
10. **备份恢复演练**
    - 未测：MySQL 库、`configs/local.env`、`data/objects` 备份后在空环境恢复，恢复后已加密的渠道凭证可用。
    - 原因：开发机没有目标环境的备份体系。
    - 建议：在空机器按 README“备份与恢复”恢复一次，登录并调用一次渠道。


## 登录注册优化（A3、C4–C6、A2、R5，2026-12-11）

开发机情况：有 MySQL 容器（127.0.0.1:3307）、Go 和前端测试。Go 的 live 测试（真实 MySQL，内存会话库）、`deploy/test` 边缘白名单测试、vitest 都已通过。没有真实 Redis 会话库、没有 nginx、没有邮件和短信通道、没有 OIDC/LDAP 身份源，也没有在浏览器里点过页面。下列项只做过测试替身或单测。

1. **邮箱重置码的真实投递**
   - 未测：`POST /auth/password/forgot` 触发的邮件真的送达，正文里的重置码能用。
   - 原因：仓库里只有 `FakeMailer`，没有真实的 `Mailer` 实现（邮箱验证同样如此）。测试替身里读的是 `FakeMailer.Bodies`。
   - 建议：接上运营环境的邮件网关后，用一个已验证邮箱的门户账号走一遍：发码、输入重置码、设置新密码、旧会话失效。未验证或未绑定的邮箱应不发信，响应仍是 `sent: true`。
2. **短信重置通道**
   - 未测：`purpose=reset` 的验证码经真实短信渠道送达，已注册号码才收到。
   - 原因：本机没有短信网关，测试替身只返回 dev 验证码。
   - 建议：用真实手机号，在门户登录页点「忘记密码」，用短信验证码设置新密码。未注册号码应得到 `PHONE_UNKNOWN`。
3. **Redis 会话库上的强制下线与重置后作废**
   - 未测：`DeleteByUser` 在集群的 Redis 会话库里确实使该用户全部设备的会话失效，涉及 C4、C5、C6、A2。
   - 原因：live 测试用的是内存会话库。
   - 建议：同一用户在两个浏览器登录，管理员在用户管理页点「强制下线」和「重置口令」，两个浏览器的下一次请求都应回到登录页。
4. **网关对强制改密平台账号的处理**
   - 未测：被管理员重置、尚未改密的平台账号，网关侧（`PasswordPending`）与控制面行为一致。
   - 原因：本机没有网关与 Redis 的完整链路。
   - 建议：给该账号分配过调用权限后重置口令，确认控制面只允许 `GET /auth/me` 和 `POST /auth/password`，改密完成后恢复。
5. **二次验证开关下的新路由**
   - 未测：`REAUTH_ENFORCE` 打开时 `reset-password` 和 `force-logout` 要求重输口令并填写原因。
   - 原因：本机测试没有开这个开关。
   - 建议：在运营环境打开该开关后，管理员操作这两个按钮，应先弹出重输口令，缺少原因时被拒绝。
6. **边缘 nginx 白名单**
   - 未测：门户域名只放行 `/auth/password/forgot`、`/auth/password/reset`、`/auth/login-log`，控制台域名上两个重置接口不可达。
   - 原因：本机没有 nginx。`deploy/test` 只检查生成的配置文本与路由表（测试替身）。
   - 建议：`sudo bash deploy/install.sh upgrade` 后，从公网域名请求这三个路径，再请求 `/api/v1/iam/login-log`（应被拒绝）。使用自定义 `CP_PUBLIC_API` 的环境要自己加入前两个路径。
7. **OIDC、LDAP 的登录记录**
   - 未测：单点登录回调和 LDAP 登录在登录记录里的 `method` 是 `sso`、`ldap`，用户和入口正确。
   - 原因：本机没有身份源，live 测试只覆盖口令与短信。
   - 建议：各登录一次成功、一次失败，在审计页「登录记录」核对。
8. **协议勾选在真实 `.env` 下的开关**
   - 未测：`server.env` 填 `PORTAL_AGREEMENT_VERSION` 后升级，`local.env` 写入该值，注册页出现勾选；清空后下一次升级仍保留已填值（`pick` 规则）。
   - 原因：`install.sh` 只在本机做过 `bash -n` 语法检查，没有在目标服务器上执行。
   - 建议：在目标服务器依次执行 install 与 upgrade，检查 `configs/local.env` 两行，并注册一个新账号，核对库表 `user_agreement`。协议版本升级后，已打开的注册页提交应提示重新阅读。
9. **页面（构建产物与边缘入口）**
   - 已在开发机浏览器里走过（2026-12-11，`npm run dev` 加本机控制面）：手机号注册、密码登录、验证码登录、忘记密码（短信）后用新密码登录、未注册号码跳注册并提示、控制台登录与入口不符提示、门户「登录记录」、审计页「登录记录」、用户管理页「重置口令」。
   - 未测：生产构建后的页面经 nginx 提供时的同样流程；邮箱重置码页签；协议勾选页（本机没有开 `PORTAL_AGREEMENT_VERSION`）；用户管理页「强制下线」按钮；移动端宽度下的布局。
   - 原因：本机没有 nginx 入口，没有邮件通道，没有打开协议勾选。
   - 建议：部署后在门户和控制台域名各走一遍，临时口令只显示一次，刷新后不再可见。
10. **登录记录表的增长**
    - 未测：长期运行后 `auth_login_log` 的体量与查询速度。目前没有清理任务。
    - 原因：开发机没有真实流量。
    - 建议：上线后观察行数，需要保留期时另加定时清理。

## 企业认证核验（2026-12-16）

开发机情况：没有支付宝开放平台商户，也没有银行打款通道。支付宝请求用 httptest 替身验证过签名、证件号传递和应答验签。对公金额的隐藏、回填次数和发票类型用单元测试验证。**没有**向真实支付宝或银行发过请求。

1. **法人支付宝扫码**
   - 未测：真实 `alipay.user.certify.open.initialize` / `certify` / `query` 在已开通「身份认证」产品的应用上返回核验页，法人用支付宝扫码后查询结果为通过，账号升为企业管理员。
   - 原因：本机没有 `ALIPAY_APP_ID`、应用私钥和支付宝公钥。三项都留空时，发起核验仍只把申请标成审核中，与改动前相同。
   - 建议：在 `deploy/server.env` 填入三项和 `ALIPAY_FACE_RETURN_URL`（门户实名页地址），执行 `sudo bash deploy/install.sh upgrade`，用一个法人支付宝走完扫码。签名被拒或产品未开通时，申请应停在审核中，不能变成已通过。
2. **平台向企业对公账户打款**
   - 未测：审核员在证件审核页看到金额和企业账户后，银行实际打出 0.01 到 9.99 元，客户按流水回填通过。
   - 原因：平台没有银行付款接口。金额只在审核页返回，客户接口不带 `expected_amount`；「标记已打款」只改数据库状态，不会产生转账。
   - 建议：用一笔真实小额转账核对流水金额和页面金额一致，客户在看不到金额的页面回填。填错 3 次应驳回。改版前已经展示过金额的在途申请仍按原页面完成。
