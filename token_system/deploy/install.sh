#!/usr/bin/env bash
# 在 Linux 服务器上部署 token_system：依赖容器、编译、systemd、统一入口。
# 用法（在 token_system 目录，或任意目录用绝对路径）：
#   sudo bash deploy/install.sh
#   sudo bash deploy/install.sh upgrade
#   sudo bash deploy/install.sh check
#   sudo bash deploy/install.sh stop
#
# 入口分两种形态（见 docs/公网暴露落地方案.md）：
#   split   PORTAL_HOST 与 API_HOST 都填写时启用。门户+API（公网入口）、控制台、集群代理各一个监听，
#           公网入口没有默认站点，门户按白名单转发。必须同时填 CONSOLE_HOST 和三组来源。
#   legacy  其余情况。一个监听承载全部路径，仅用于开发或内网单机，不要对公网放行。
set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/.." && pwd)
SERVER_ENV="$SCRIPT_DIR/server.env"
LOCAL_ENV="$ROOT/configs/local.env"
NGINX_CONF="$SCRIPT_DIR/nginx.generated.conf"
EDGE_COMPOSE="$SCRIPT_DIR/docker-compose.edge.yml"

SERVICES=(controlplane gateway billing metering compute inference aiplatform)

usage() {
  echo "用法: sudo bash deploy/install.sh [install|upgrade|check|stop]"
  exit 1
}

die() {
  echo "错误: $*" >&2
  exit 1
}

need() {
  command -v "$1" >/dev/null 2>&1 || die "未找到命令 $1"
}

kv() {
  local file=$1 key=$2 line
  [[ -f "$file" ]] || return 0
  line=$(grep -E "^${key}=" "$file" | head -n 1 || true)
  printf '%s' "${line#${key}=}"
}

upsert() {
  local file=$1 key=$2 value=$3 tmp
  touch "$file"
  tmp=$(mktemp)
  if grep -q -E "^${key}=" "$file"; then
    awk -v k="$key" -v v="$value" '
      $0 ~ "^" k "=" { print k "=" v; next }
      { print }
    ' "$file" > "$tmp"
    mv "$tmp" "$file"
  else
    printf '%s=%s\n' "$key" "$value" >> "$file"
    rm -f "$tmp"
  fi
}

rand_hex() {
  openssl rand -hex "$1"
}

detect_ip() {
  local ip
  ip=$(hostname -I 2>/dev/null | awk '{print $1}' || true)
  if [[ -z "$ip" ]]; then
    ip=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i <= NF; i++) if ($i == "src") { print $(i + 1); exit }}' || true)
  fi
  printf '%s' "$ip"
}

# 浏览器看到的地址只用 PUBLIC_PORT 拼。EDGE_PORT 是平台机上入口 Nginx 的监听端口，二者在公网负载均衡之后不相等。
origin_of() {
  local host=$1
  [[ -n "$host" ]] || host=$PUBLIC_HOST
  if { [[ "$PUBLIC_SCHEME" == http && "$PUBLIC_PORT" == 80 ]] || [[ "$PUBLIC_SCHEME" == https && "$PUBLIC_PORT" == 443 ]]; }; then
    printf '%s://%s' "$PUBLIC_SCHEME" "$host"
  else
    printf '%s://%s:%s' "$PUBLIC_SCHEME" "$host" "$PUBLIC_PORT"
  fi
}

valid_host() { [[ "$1" =~ ^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$ ]]; }
valid_port() { [[ "$1" =~ ^[0-9]+$ ]] && (( $1 >= 1 && $1 <= 65535 )); }
valid_secret() { [[ "$1" =~ ^[A-Za-z0-9_.~-]+$ ]]; }

# 来源列表：逗号或空格分隔的 IP 或 CIDR。输出以空格分隔的规范化列表。
norm_sources() {
  local raw=${1//,/ } item out=""
  for item in $raw; do
    [[ "$item" =~ ^[0-9A-Fa-f:.]+(/[0-9]{1,3})?$ ]] || return 1
    out+="${out:+ }$item"
  done
  printf '%s' "$out"
}

ensure_root() {
  if [[ "$(id -u)" -ne 0 ]]; then
    exec sudo bash "$SCRIPT_DIR/install.sh" "$@"
  fi
}

ensure_os() {
  [[ "$(uname -s)" == Linux ]] || die "此脚本只在 Linux 服务器上执行"
  need docker
  need go
  need npm
  need curl
  need openssl
  docker compose version >/dev/null 2>&1 || die "需要 Docker Compose 插件（docker compose）"
}

load_server_env() {
  if [[ ! -f "$SERVER_ENV" ]]; then
    cp "$SCRIPT_DIR/server.env.example" "$SERVER_ENV"
    echo "已生成 $SERVER_ENV"
  fi
  # shellcheck disable=SC1090
  set -a
  source <(sed 's/\r$//' "$SERVER_ENV")
  set +a
  PUBLIC_SCHEME=${PUBLIC_SCHEME:-http}
  EDGE_PORT=${EDGE_PORT:-8088}
  PUBLIC_HOST=${PUBLIC_HOST:-}
  CONSOLE_HOST=${CONSOLE_HOST:-}
  PORTAL_HOST=${PORTAL_HOST:-}
  API_HOST=${API_HOST:-}
  PUBLIC_PORT=${PUBLIC_PORT:-}
  EDGE_BIND=${EDGE_BIND:-}
  EDGE_ALLOW=${EDGE_ALLOW:-}
  CONSOLE_PORT=${CONSOLE_PORT:-}
  CONSOLE_BIND=${CONSOLE_BIND:-}
  CONSOLE_ALLOW=${CONSOLE_ALLOW:-}
  CLUSTER_PORT=${CLUSTER_PORT:-}
  CLUSTER_BIND=${CLUSTER_BIND:-}
  CLUSTER_ALLOW=${CLUSTER_ALLOW:-}
  EDGE_UPLOAD_MAX=${EDGE_UPLOAD_MAX:-20m}
  EDGE_API_BODY_MAX=${EDGE_API_BODY_MAX:-20m}
  ADMIN_BOOTSTRAP_PASSWORD=${ADMIN_BOOTSTRAP_PASSWORD:-}
  INFERENCE_BACKEND_URL=${INFERENCE_BACKEND_URL:-}
  INFERENCE_MODELS=${INFERENCE_MODELS:-demo-gpu}
  AI_CHAT_MODEL=${AI_CHAT_MODEL:-demo-gpu}
  # 这些开关的空值留到 write_local_env：server.env 优先，否则沿用已有 local.env，最后才用默认。
  # 默认与进程内置一致（legacy / node / local / 关闭匿名上报），升级不会改掉已经选过的值。

  if [[ -n "$PORTAL_HOST" && -n "$API_HOST" ]]; then
    EDGE_MODE=split
  else
    EDGE_MODE=legacy
  fi
  if [[ -z "$PUBLIC_HOST" ]]; then
    if [[ "$EDGE_MODE" == split ]]; then
      PUBLIC_HOST=$PORTAL_HOST
    else
      PUBLIC_HOST=$(detect_ip)
      [[ -n "$PUBLIC_HOST" ]] || die "无法判断本机 IP，请在 deploy/server.env 填写 PUBLIC_HOST"
    fi
    upsert "$SERVER_ENV" PUBLIC_HOST "$PUBLIC_HOST"
  fi
  if [[ -z "$ADMIN_BOOTSTRAP_PASSWORD" ]]; then
    local existing
    existing=$(kv "$LOCAL_ENV" ADMIN_BOOTSTRAP_PASSWORD)
    if [[ -n "$existing" ]]; then
      ADMIN_BOOTSTRAP_PASSWORD=$existing
    else
      ADMIN_BOOTSTRAP_PASSWORD=$(rand_hex 12)
    fi
    upsert "$SERVER_ENV" ADMIN_BOOTSTRAP_PASSWORD "$ADMIN_BOOTSTRAP_PASSWORD"
  fi
  case "$PUBLIC_SCHEME" in
    http|https) ;;
    *) die "PUBLIC_SCHEME 只能是 http 或 https" ;;
  esac
  if [[ "$PUBLIC_SCHEME" == https ]]; then
    echo "提示: PUBLIC_SCHEME=https，本脚本的入口仍是明文 HTTP。请在更前面的负载均衡终结 TLS。"
  fi
  setup_edge_mode
}

# 校验入口形态并补齐端口与监听地址。所有 die 都发生在改动任何东西之前。
setup_edge_mode() {
  valid_port "$EDGE_PORT" || die "EDGE_PORT 必须是端口号"
  local name
  for name in PORTAL_HOST API_HOST CONSOLE_HOST; do
    if [[ -n "${!name}" ]] && ! valid_host "${!name}"; then
      die "$name 只能是域名或主机名（字母、数字、点、连字符），不要带协议和端口"
    fi
  done
  if [[ ! "$EDGE_UPLOAD_MAX" =~ ^[0-9]+[kKmM]$ ]]; then
    die "EDGE_UPLOAD_MAX 须形如 20m"
  fi
  if [[ ! "$EDGE_API_BODY_MAX" =~ ^[0-9]+[kKmM]$ ]]; then
    die "EDGE_API_BODY_MAX 须形如 20m"
  fi

  if [[ "$EDGE_MODE" != split ]]; then
    [[ -n "$PUBLIC_PORT" ]] || PUBLIC_PORT=$EDGE_PORT
    valid_port "$PUBLIC_PORT" || die "PUBLIC_PORT 必须是端口号"
    echo "提示: 入口为 legacy 形态（一个监听承载全部路径）。只用于开发或内网，不要把 EDGE_PORT 对公网放行。"
    echo "      要对公网开放，请填写 PORTAL_HOST、API_HOST、CONSOLE_HOST 和三组来源，见 docs/公网暴露落地方案.md。"
    return 0
  fi

  [[ -n "$CONSOLE_HOST" ]] || die "公网形态必须填写 CONSOLE_HOST（内网控制台域名），控制台不与门户共用域名"
  if [[ "$PORTAL_HOST" == "$API_HOST" || "$PORTAL_HOST" == "$CONSOLE_HOST" || "$API_HOST" == "$CONSOLE_HOST" ]]; then
    die "PORTAL_HOST、API_HOST、CONSOLE_HOST 必须是三个不同的域名"
  fi
  if [[ -z "$PUBLIC_PORT" ]]; then
    if [[ "$PUBLIC_SCHEME" == https ]]; then PUBLIC_PORT=443; else PUBLIC_PORT=80; fi
  fi
  valid_port "$PUBLIC_PORT" || die "PUBLIC_PORT 必须是端口号"

  local ip
  ip=$(detect_ip)
  [[ -n "$EDGE_BIND" ]] || EDGE_BIND=$ip
  [[ -n "$CONSOLE_BIND" ]] || CONSOLE_BIND=$ip
  [[ -n "$CLUSTER_BIND" ]] || CLUSTER_BIND=$ip
  CONSOLE_PORT=${CONSOLE_PORT:-8089}
  CLUSTER_PORT=${CLUSTER_PORT:-8090}
  valid_port "$CONSOLE_PORT" || die "CONSOLE_PORT 必须是端口号"
  valid_port "$CLUSTER_PORT" || die "CLUSTER_PORT 必须是端口号"
  if [[ "$EDGE_PORT" == "$CONSOLE_PORT" || "$EDGE_PORT" == "$CLUSTER_PORT" || "$CONSOLE_PORT" == "$CLUSTER_PORT" ]]; then
    if [[ "$EDGE_BIND" == "$CONSOLE_BIND" && "$EDGE_BIND" == "$CLUSTER_BIND" ]]; then
      die "EDGE_PORT、CONSOLE_PORT、CLUSTER_PORT 在同一监听地址上不能相同"
    fi
  fi
  for name in EDGE_BIND CONSOLE_BIND CLUSTER_BIND; do
    [[ "${!name}" =~ ^[0-9]+(\.[0-9]+){3}$ ]] || die "$name 须是平台机的内网 IPv4 地址（无法自动判断时请填写）"
    [[ "${!name}" != 0.0.0.0 ]] || die "$name 不能是 0.0.0.0：平台机不直接对所有网卡发布业务端口"
  done

  EDGE_ALLOW=$(norm_sources "$EDGE_ALLOW") || die "EDGE_ALLOW 含有不合法的地址"
  CONSOLE_ALLOW=$(norm_sources "$CONSOLE_ALLOW") || die "CONSOLE_ALLOW 含有不合法的地址"
  CLUSTER_ALLOW=$(norm_sources "$CLUSTER_ALLOW") || die "CLUSTER_ALLOW 含有不合法的地址"
  [[ -n "$EDGE_ALLOW" ]] || die "公网形态必须填写 EDGE_ALLOW（公网负载均衡的内网地址）"
  [[ -n "$CONSOLE_ALLOW" ]] || die "公网形态必须填写 CONSOLE_ALLOW（办公网或 VPN 网段）"
  [[ -n "$CLUSTER_ALLOW" ]] || die "公网形态必须填写 CLUSTER_ALLOW（集群出口网段）"
  if [[ "$PUBLIC_SCHEME" != https ]]; then
    die "公网形态要求 PUBLIC_SCHEME=https，会话 Cookie 才带 Secure"
  fi
}

# pick prints server.env's value when it is non-empty, otherwise the same key
# already in local.env, otherwise the default. server.env wins on purpose.
pick() {
  local key=$1 def=$2 cur=""
  if [[ -n "${!key+x}" ]]; then
    cur=${!key}
  fi
  if [[ -n "$cur" ]]; then
    printf '%s' "$cur"
    return
  fi
  cur=$(kv "$LOCAL_ENV" "$key")
  if [[ -n "$cur" ]]; then
    printf '%s' "$cur"
    return
  fi
  printf '%s' "$def"
}

write_local_env() {
  local secret internal psp inventory backend console_origin api_origin
  local seeded
  seeded=$(kv "$LOCAL_ENV" ADMIN_BOOTSTRAP_PASSWORD)
  [[ -n "$seeded" ]] && ADMIN_BOOTSTRAP_PASSWORD=$seeded
  secret=$(kv "$LOCAL_ENV" LOCAL_SECRET_KEY)
  internal=$(kv "$LOCAL_ENV" AI_INTERNAL_KEY)
  psp=$(kv "$LOCAL_ENV" PSP_HMAC_SECRET)
  inventory=$(kv "$LOCAL_ENV" INVENTORY_TOKEN)
  [[ -n "$secret" ]] || secret=$(rand_hex 24)
  # 程序内置的开发密钥是仓库里公开的值，带 X-Internal-Key 头可以绕过 /v1 的 sk- 鉴权，所以不沿用。
  if [[ -z "$internal" || "$internal" == phase11-internal-dev-key ]]; then
    internal=$(rand_hex 24)
  fi
  [[ -n "$psp" ]] || psp=$(rand_hex 24)
  [[ -n "$inventory" ]] || inventory=$(rand_hex 24)

  # 依赖口令。默认与改动前相同（MySQL 为 token，Redis 无口令）。口令只许 [A-Za-z0-9_.~-]，
  # 因为它会进入连接串和 Compose。已有数据卷要换口令，先在库内改，再改 server.env，见 README。
  MYSQL_ROOT_PASSWORD=$(pick MYSQL_ROOT_PASSWORD token)
  REDIS_PASSWORD=$(pick REDIS_PASSWORD "")
  valid_secret "$MYSQL_ROOT_PASSWORD" || die "MYSQL_ROOT_PASSWORD 只能含字母、数字和 _ . ~ -"
  if [[ -n "$REDIS_PASSWORD" ]] && ! valid_secret "$REDIS_PASSWORD"; then
    die "REDIS_PASSWORD 只能含字母、数字和 _ . ~ -"
  fi
  REDIS_FAIL_POLICY=$(pick REDIS_FAIL_POLICY allow)
  case "$REDIS_FAIL_POLICY" in
    allow|deny) ;;
    *) die "REDIS_FAIL_POLICY 只能是 allow 或 deny" ;;
  esac

  backend=$(pick INFERENCE_BACKEND_URL "http://127.0.0.1:18080/v1")
  if [[ -z "$INFERENCE_BACKEND_URL" && "$backend" == "http://127.0.0.1:18080/v1" ]]; then
    echo "提示: 未配置 INFERENCE_BACKEND_URL，推理仍指向 127.0.0.1:18080。请改成真实的 OpenAI 兼容地址，否则调用会失败。"
  fi

  console_origin=$(origin_of "${CONSOLE_HOST:-$PUBLIC_HOST}")
  if [[ -n "${PORTAL_HOST:-}" ]]; then
    PORTAL_ORIGIN=$(origin_of "$PORTAL_HOST")
  else
    PORTAL_ORIGIN=$console_origin
  fi
  if [[ -n "${API_HOST:-}" ]]; then
    api_origin=$(origin_of "$API_HOST")
  else
    api_origin=$console_origin
  fi
  CONSOLE_ORIGIN=$console_origin
  API_ORIGIN=$api_origin

  # 三个对外地址键：server.env 填了用 server.env，否则按本次对外地址生成。
  # 不走 pick：这些值跟随域名，沿用 local.env 会让改域名后的升级继续写旧地址。
  # 要固定成别的值就写在 server.env，升级时原样保留。
  AUTH_PUBLIC_BASE=${AUTH_PUBLIC_BASE:-$console_origin}
  AUTH_SSO_REDIRECT=${AUTH_SSO_REDIRECT:-${console_origin}/api/v1/auth/sso/callback}
  if [[ -z "${PSP_NOTIFY_BASE:-}" ]]; then
    # 公网形态下控制台不在公网，支付方只能回调门户。
    if [[ "$EDGE_MODE" == split ]]; then
      PSP_NOTIFY_BASE=${PORTAL_ORIGIN}/api/v1/payments/callback
    else
      PSP_NOTIFY_BASE=${console_origin}/api/v1/payments/callback
    fi
  fi
  # 支付沙箱会把支付直接标成已付。不再硬编码为 true：未填写即关闭。
  # 同样不沿用 local.env，旧版脚本写进去的 true 不能被升级继承。
  PSP_SANDBOX=${PSP_SANDBOX:-false}
  case "$PSP_SANDBOX" in
    true|false) ;;
    *) die "PSP_SANDBOX 只能是 true 或 false" ;;
  esac
  if [[ "$EDGE_MODE" == split ]]; then
    CP_PORTAL_HOST=$PORTAL_HOST
    CP_CONSOLE_HOST=$CONSOLE_HOST
  else
    CP_PORTAL_HOST=""
    CP_CONSOLE_HOST=""
  fi

  INVENTORY_SOURCE=$(pick INVENTORY_SOURCE legacy)
  GPU_ALLOCATION=$(pick GPU_ALLOCATION node)
  PROVISION_EXECUTOR=$(pick PROVISION_EXECUTOR local)
  INVENTORY_ALLOW_UNAUTH=$(pick INVENTORY_ALLOW_UNAUTH false)
  PROVISION_TASK_WAIT=$(pick PROVISION_TASK_WAIT "")
  PROVISION_SSE_INTERVAL=$(pick PROVISION_SSE_INTERVAL "")
  VITE_IDLE_TIMEOUT_MIN=$(pick VITE_IDLE_TIMEOUT_MIN 0)
  # 新增项：server.env 有值用 server.env，否则沿用 local.env，两边都没有则留空（关闭）。
  LITELLM_BASE_URL=$(pick LITELLM_BASE_URL "")
  LITELLM_TIMEOUT_MS=$(pick LITELLM_TIMEOUT_MS "")
  # 响应缓存默认关闭。server.env 优先，否则沿用 local.env，都没有则 off / 10m / 1。
  RESPONSE_CACHE=$(pick RESPONSE_CACHE off)
  RESPONSE_CACHE_TTL=$(pick RESPONSE_CACHE_TTL 10m)
  RESPONSE_CACHE_EPOCH=$(pick RESPONSE_CACHE_EPOCH 1)
  # 网关选路。默认与改动前相同：只试一次、不粘滞、不轮换附加密钥。
  FAILOVER_MAX_ATTEMPTS=$(pick FAILOVER_MAX_ATTEMPTS 1)
  FAILOVER_TOTAL_BUDGET=$(pick FAILOVER_TOTAL_BUDGET "")
  STICKY_ROUTE=$(pick STICKY_ROUTE off)
  STICKY_ROUTE_TTL=$(pick STICKY_ROUTE_TTL 10m)
  CHANNEL_KEY_ROTATION=$(pick CHANNEL_KEY_ROTATION off)
  # 注册协议勾选。版本号留空即关闭，注册与改动前相同；填了版本号，注册必须带同意标记。
  PORTAL_AGREEMENT_VERSION=$(pick PORTAL_AGREEMENT_VERSION "")
  PORTAL_AGREEMENT_URL=$(pick PORTAL_AGREEMENT_URL "")
  # 法人人脸核验。三项都空则不接入，发起核验保持原来的人工审核。
  ALIPAY_APP_ID=$(pick ALIPAY_APP_ID "")
  ALIPAY_PRIVATE_KEY=$(pick ALIPAY_PRIVATE_KEY "")
  ALIPAY_PUBLIC_KEY=$(pick ALIPAY_PUBLIC_KEY "")
  ALIPAY_GATEWAY=$(pick ALIPAY_GATEWAY "")
  ALIPAY_FACE_RETURN_URL=$(pick ALIPAY_FACE_RETURN_URL "")
  # 来源跟随本次对外地址。要固定成别的列表，写在 server.env，不要只改 local.env（下次部署会按地址重写）。
  if [[ -z "${CP_ALLOWED_ORIGINS:-}" ]]; then
    CP_ALLOWED_ORIGINS=$CONSOLE_ORIGIN
    if [[ "$PORTAL_ORIGIN" != "$CONSOLE_ORIGIN" ]]; then
      CP_ALLOWED_ORIGINS="${CP_ALLOWED_ORIGINS},${PORTAL_ORIGIN}"
    fi
  fi
  case "$INVENTORY_SOURCE" in
    legacy|report) ;;
    *) die "INVENTORY_SOURCE 只能是 legacy 或 report" ;;
  esac
  case "$GPU_ALLOCATION" in
    pool|node) ;;
    *) die "GPU_ALLOCATION 只能是 pool 或 node" ;;
  esac
  case "$PROVISION_EXECUTOR" in
    local|agent) ;;
    *) die "PROVISION_EXECUTOR 只能是 local 或 agent" ;;
  esac
  case "$INVENTORY_ALLOW_UNAUTH" in
    true|false) ;;
    *) die "INVENTORY_ALLOW_UNAUTH 只能是 true 或 false" ;;
  esac
  if [[ ! "$VITE_IDLE_TIMEOUT_MIN" =~ ^[0-9]+$ ]]; then
    die "VITE_IDLE_TIMEOUT_MIN 必须是整数分钟，0 表示关闭"
  fi
  if [[ -n "$LITELLM_BASE_URL" && ! "$LITELLM_BASE_URL" =~ ^https?:// ]]; then
    die "LITELLM_BASE_URL 须以 http:// 或 https:// 开头，留空则关闭内部协议转换"
  fi
  if [[ -n "$LITELLM_TIMEOUT_MS" ]]; then
    if [[ ! "$LITELLM_TIMEOUT_MS" =~ ^[0-9]+$ || "$LITELLM_TIMEOUT_MS" -ge 300000 ]]; then
      die "LITELLM_TIMEOUT_MS 须是小于 300000 的整数毫秒，留空表示未声明"
    fi
  fi
  case "$RESPONSE_CACHE" in
    off|exact) ;;
    *) die "RESPONSE_CACHE 只能是 off 或 exact" ;;
  esac
  if [[ ! "$RESPONSE_CACHE_EPOCH" =~ ^[1-9][0-9]*$ ]]; then
    die "RESPONSE_CACHE_EPOCH 必须是大于等于 1 的整数"
  fi
  case "$FAILOVER_MAX_ATTEMPTS" in
    1|2|3) ;;
    *) die "FAILOVER_MAX_ATTEMPTS 只能是 1、2 或 3" ;;
  esac
  case "$STICKY_ROUTE" in
    off|user) ;;
    *) die "STICKY_ROUTE 只能是 off 或 user" ;;
  esac
  case "$CHANNEL_KEY_ROTATION" in
    off|on) ;;
    *) die "CHANNEL_KEY_ROTATION 只能是 off 或 on" ;;
  esac
  if [[ -n "$PORTAL_AGREEMENT_VERSION" && ! "$PORTAL_AGREEMENT_VERSION" =~ ^[A-Za-z0-9._-]{1,32}$ ]]; then
    die "PORTAL_AGREEMENT_VERSION 只能含字母、数字、点、下划线和连字符，最长 32 个字符，例如 2026-12；留空则关闭协议勾选"
  fi
  if [[ -n "$PORTAL_AGREEMENT_URL" && ! "$PORTAL_AGREEMENT_URL" =~ ^(https?://|/)[^[:space:]]*$ ]]; then
    die "PORTAL_AGREEMENT_URL 须以 http://、https:// 或 / 开头，且不含空白"
  fi
  if [[ -z "$PORTAL_AGREEMENT_VERSION" && -n "$PORTAL_AGREEMENT_URL" ]]; then
    echo "提示: 填了 PORTAL_AGREEMENT_URL 但没填 PORTAL_AGREEMENT_VERSION，协议勾选保持关闭。"
  fi
  if [[ -n "$ALIPAY_APP_ID" || -n "$ALIPAY_PRIVATE_KEY" || -n "$ALIPAY_PUBLIC_KEY" ]]; then
    [[ -n "$ALIPAY_APP_ID" && -n "$ALIPAY_PRIVATE_KEY" && -n "$ALIPAY_PUBLIC_KEY" ]] || die "法人人脸核验需要同时填写 ALIPAY_APP_ID、ALIPAY_PRIVATE_KEY、ALIPAY_PUBLIC_KEY；都留空则不接入"
  fi
  if [[ -n "$ALIPAY_GATEWAY" && ! "$ALIPAY_GATEWAY" =~ ^https:// ]]; then
    die "ALIPAY_GATEWAY 须以 https:// 开头，留空则使用支付宝正式网关"
  fi
  if [[ -n "$ALIPAY_FACE_RETURN_URL" && ! "$ALIPAY_FACE_RETURN_URL" =~ ^https?:// ]]; then
    die "ALIPAY_FACE_RETURN_URL 须以 http:// 或 https:// 开头"
  fi
  if [[ -n "$FAILOVER_TOTAL_BUDGET" && ! "$FAILOVER_TOTAL_BUDGET" =~ ^(([0-9]+(\.[0-9]+)?)(ns|us|µs|μs|ms|s|m|h))+$ ]]; then
    die "FAILOVER_TOTAL_BUDGET 无法解析，请使用 Go 时长，例如 30s；留空则等于单次上游超时"
  fi
  if [[ ! "$STICKY_ROUTE_TTL" =~ ^(([0-9]+(\.[0-9]+)?)(ns|us|µs|μs|ms|s|m|h))+$ ]]; then
    die "STICKY_ROUTE_TTL 无法解析，请使用 Go 时长，例如 10m"
  fi
  if [[ "$INVENTORY_ALLOW_UNAUTH" == true ]]; then
    echo "提示: INVENTORY_ALLOW_UNAUTH=true，任何人都能向 /v1/inventory 上报。生产请保持 false。"
  fi
  if [[ "$EDGE_MODE" == split ]]; then
    # 公网开放前的阻断项（docs/公网暴露落地方案.md 第 7 节）。
    [[ "$INVENTORY_ALLOW_UNAUTH" == false ]] || die "公网形态要求 INVENTORY_ALLOW_UNAUTH=false"
    [[ "$PSP_SANDBOX" == false ]] || die "公网形态要求 PSP_SANDBOX=false（沙箱会把支付直接标成已付）"
    [[ "$AUTH_PUBLIC_BASE" == https://* ]] || die "公网形态要求 AUTH_PUBLIC_BASE 使用 https://，会话 Cookie 才带 Secure"
    [[ "$PSP_NOTIFY_BASE" == https://* ]] || die "公网形态要求 PSP_NOTIFY_BASE 使用 https://"
    if [[ "$REDIS_FAIL_POLICY" != deny ]]; then
      echo "提示: 公网开放期间建议 REDIS_FAIL_POLICY=deny，Redis 故障时拒绝新的调用，而不是放开配额。"
    fi
    if [[ "$MYSQL_ROOT_PASSWORD" == token ]]; then
      echo "提示: MySQL root 口令仍是默认的 token。首次部署前请在 server.env 设置 MYSQL_ROOT_PASSWORD（已有数据卷见 README）。"
    fi
    if [[ -z "$REDIS_PASSWORD" ]]; then
      echo "提示: Redis 没有口令。请在 server.env 设置 REDIS_PASSWORD。"
    fi
    if [[ "$ADMIN_BOOTSTRAP_PASSWORD" == 123456 || "$ADMIN_BOOTSTRAP_PASSWORD" == admin123 ]]; then
      echo "提示: ADMIN_BOOTSTRAP_PASSWORD 是示例口令。库里还没有用户时会用它创建 admin，请换成随机值，并在首次登录后立即修改。"
    fi
  fi
  if [[ "$INVENTORY_SOURCE" != legacy ]]; then
    echo "提示: 库存口径 INVENTORY_SOURCE=${INVENTORY_SOURCE}。没有采集器持续上报时，report 会让存储和网络的新单因库存过期被拒绝。"
  fi
  if [[ "$GPU_ALLOCATION" == pool ]]; then
    echo "提示: GPU_ALLOCATION=pool，GPU 按算力池手填容量计数，不使用采集器上报的空闲卡。"
  fi
  if [[ "$PROVISION_EXECUTOR" == agent ]]; then
    echo "提示: PROVISION_EXECUTOR=agent。本脚本不部署集群内代理；没有代理回写时开通会超时。"
  fi

  local extra_env=""
  [[ -n "$PROVISION_TASK_WAIT" ]] && extra_env+="PROVISION_TASK_WAIT=${PROVISION_TASK_WAIT}"$'\n'
  [[ -n "$PROVISION_SSE_INTERVAL" ]] && extra_env+="PROVISION_SSE_INTERVAL=${PROVISION_SSE_INTERVAL}"$'\n'

  cat > "$LOCAL_ENV" <<EOF
# 由 deploy/install.sh 生成。密钥在再次执行时保持不变。对外地址来自 deploy/server.env。
MYSQL_DSN=root:${MYSQL_ROOT_PASSWORD}@tcp(127.0.0.1:3307)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true
# 下面两项给 docker compose 与 install.sh 用，业务进程只读 MYSQL_DSN 和 REDIS_PASSWORD。
MYSQL_ROOT_PASSWORD=${MYSQL_ROOT_PASSWORD}
REDIS_PASSWORD=${REDIS_PASSWORD}
LOCAL_SECRET_KEY=${secret}
ADMIN_BOOTSTRAP_PASSWORD=${ADMIN_BOOTSTRAP_PASSWORD}
AI_INTERNAL_KEY=${internal}
PSP_HMAC_SECRET=${psp}
# 支付沙箱：未在 server.env 填写即 false。
PSP_SANDBOX=${PSP_SANDBOX}
ALLOW_TEST_TOPUP=false
AUTH_TEST_IDP=false
PORTAL_EXPOSE_VERIFY_TOKEN=false
AUTH_PUBLIC_BASE=${AUTH_PUBLIC_BASE}
AUTH_SSO_REDIRECT=${AUTH_SSO_REDIRECT}
PSP_NOTIFY_BASE=${PSP_NOTIFY_BASE}
# 公网形态下按请求主机约束登录入口并生成退出、下载链接。legacy 形态留空，行为不变。
PORTAL_HOST=${CP_PORTAL_HOST}
CONSOLE_HOST=${CP_CONSOLE_HOST}
# Redis 不可用时的限流策略。allow 与改动前相同。公网开放期间建议 deny。
REDIS_FAIL_POLICY=${REDIS_FAIL_POLICY}
WEB_DIST=web/dist
OBJECT_STORE=fs
OBJECT_FS_ROOT=data/objects
CP_HTTP_ADDR=127.0.0.1:8081
GW_HTTP_ADDR=127.0.0.1:8080
SNAPSHOT_URL=http://127.0.0.1:8081/internal/v1/config/snapshot
CP_INTERNAL_URL=http://127.0.0.1:8081
REDIS_ADDR=127.0.0.1:6379
KAFKA_BROKERS=127.0.0.1:9092
METERING_HTTP_ADDR=127.0.0.1:8082
METERING_URL=http://127.0.0.1:8082
BILLING_HTTP_ADDR=127.0.0.1:8083
BILLING_RPC_URL=http://127.0.0.1:8083
COMPUTE_HTTP_ADDR=127.0.0.1:8084
COMPUTE_URL=http://127.0.0.1:8084
INVENTORY_TOKEN=${inventory}
INVENTORY_ALLOW_UNAUTH=${INVENTORY_ALLOW_UNAUTH}
INVENTORY_SOURCE=${INVENTORY_SOURCE}
GPU_ALLOCATION=${GPU_ALLOCATION}
PROVISION_EXECUTOR=${PROVISION_EXECUTOR}
${extra_env}CP_ALLOWED_ORIGINS=${CP_ALLOWED_ORIGINS}
INFERENCE_HTTP_ADDR=127.0.0.1:18090
INFERENCE_BACKEND_URL=${backend}
INFERENCE_MODELS=${INFERENCE_MODELS}
AI_HTTP_ADDR=127.0.0.1:8085
AI_GATEWAY_URL=http://127.0.0.1:8080
AI_CHAT_MODEL=${AI_CHAT_MODEL}
# 内部协议转换。留空则关闭，已有渠道继续直连。
LITELLM_BASE_URL=${LITELLM_BASE_URL}
LITELLM_TIMEOUT_MS=${LITELLM_TIMEOUT_MS}
# 精确响应缓存。off 与改动前相同。exact 才读写 Redis。
RESPONSE_CACHE=${RESPONSE_CACHE}
RESPONSE_CACHE_TTL=${RESPONSE_CACHE_TTL}
RESPONSE_CACHE_EPOCH=${RESPONSE_CACHE_EPOCH}
# 同一次请求内的渠道切换。1 与改动前相同，不按优先级重排。
FAILOVER_MAX_ATTEMPTS=${FAILOVER_MAX_ATTEMPTS}
# 留空时，尝试次数大于 1 的总预算等于 UPSTREAM_TIMEOUT。
FAILOVER_TOTAL_BUDGET=${FAILOVER_TOTAL_BUDGET}
# off 不粘滞。user 按请求 JSON 的 user 字段粘滞。
STICKY_ROUTE=${STICKY_ROUTE}
STICKY_ROUTE_TTL=${STICKY_ROUTE_TTL}
# off 忽略附加密钥。on 时网关在同一渠道内轮换。
CHANNEL_KEY_ROTATION=${CHANNEL_KEY_ROTATION}
# 注册协议勾选。版本号留空则关闭，注册请求不需要同意标记。
PORTAL_AGREEMENT_VERSION=${PORTAL_AGREEMENT_VERSION}
PORTAL_AGREEMENT_URL=${PORTAL_AGREEMENT_URL}
# 法人支付宝人脸核验。三项都空则不接入，发起核验仍只进入人工审核。
# 私钥和支付宝公钥写成一行，换行用 \n。
ALIPAY_APP_ID=${ALIPAY_APP_ID}
ALIPAY_PRIVATE_KEY=${ALIPAY_PRIVATE_KEY}
ALIPAY_PUBLIC_KEY=${ALIPAY_PUBLIC_KEY}
ALIPAY_GATEWAY=${ALIPAY_GATEWAY}
ALIPAY_FACE_RETURN_URL=${ALIPAY_FACE_RETURN_URL}
EOF
  echo "已写入 $LOCAL_ENV"
}

proxy_control() {
  cat <<'EOF'
      proxy_http_version 1.1;
      proxy_set_header Host $host;
      proxy_set_header X-Request-Id $http_x_request_id;
      proxy_set_header Cookie $http_cookie;
      proxy_set_header Authorization $http_authorization;
      proxy_pass http://127.0.0.1:8081;
EOF
}

proxy_gateway() {
  cat <<'EOF'
      proxy_http_version 1.1;
      proxy_set_header Host $host;
      proxy_set_header X-Request-Id $http_x_request_id;
      proxy_set_header Authorization $http_authorization;
      proxy_set_header Connection $connection_upgrade;
      proxy_set_header Upgrade $http_upgrade;
      proxy_read_timeout 120s;
      proxy_buffering off;
      proxy_pass http://127.0.0.1:8080;
EOF
  # 网关请求体上限单独设置，不受门户 1 MB 的影响。
  printf '      client_max_body_size %s;\n' "$EDGE_API_BODY_MAX"
}

write_front_server() {
  local names=$1
  cat <<EOF
  server {
    listen ${EDGE_PORT};
    server_name ${names};
    location /internal/ { return 404; }
    location = /healthz { proxy_pass http://127.0.0.1:8080/healthz; }
    location = /readyz { proxy_pass http://127.0.0.1:8080/readyz; }
    location = /metrics { proxy_pass http://127.0.0.1:8080/metrics; }
    location /v1 {
$(proxy_gateway)
    }
    location = /api/v1/provisioning/events {
      proxy_http_version 1.1;
      proxy_set_header Host \$host;
      proxy_set_header X-Request-Id \$http_x_request_id;
      proxy_set_header Cookie \$http_cookie;
      proxy_set_header Authorization \$http_authorization;
      proxy_buffering off;
      proxy_cache off;
      proxy_read_timeout 3600s;
      proxy_pass http://127.0.0.1:8081;
    }
    location / {
$(proxy_control)
    }
  }
EOF
}

# legacy 形态：一个监听承载全部路径，保持改动前的转发规则。只加了请求体上限，
# 否则实名证件和知识库文档会在入口被默认的 1 MB 限制拦成 413。
write_nginx_legacy() {
  cat > "$NGINX_CONF" <<EOF
worker_processes 1;
error_log /var/log/nginx/error.log warn;
pid /tmp/nginx.pid;
events { worker_connections 1024; }
http {
  client_max_body_size ${EDGE_UPLOAD_MAX};
  map \$http_upgrade \$connection_upgrade {
    default upgrade;
    '' close;
  }
$(write_front_server _)
EOF
  if [[ -n "$CONSOLE_HOST" || -n "$PORTAL_HOST" ]]; then
    write_front_server "${CONSOLE_HOST} ${PORTAL_HOST}" >> "$NGINX_CONF"
  fi
  if [[ -n "$API_HOST" ]]; then
    cat >> "$NGINX_CONF" <<EOF
  server {
    listen ${EDGE_PORT};
    server_name ${API_HOST};
    location = /healthz { proxy_pass http://127.0.0.1:8080/healthz; }
    location = /readyz { proxy_pass http://127.0.0.1:8080/readyz; }
    location = /metrics { proxy_pass http://127.0.0.1:8080/metrics; }
    location / {
$(proxy_gateway)
    }
  }
EOF
  fi
  printf '}\n' >> "$NGINX_CONF"
}

# ---- split 形态：公网入口 / 控制台入口 / 集群入口 ---------------------------------------
# 下面几段是 nginx 片段，用 @占位符@ 替换。片段里的 $ 是 nginx 变量，所以全部放在单引号里。

NGX_PROXY_CP='proxy_http_version 1.1;
      proxy_set_header Host $http_host;
      proxy_set_header X-Request-Id $http_x_request_id;
      proxy_set_header X-Forwarded-For $fwd_for;
      proxy_set_header Cookie $http_cookie;
      proxy_set_header Authorization $http_authorization;
      proxy_pass http://127.0.0.1:8081;'

# 开通状态推送：关闭缓冲，读超时 1 小时。
NGX_PROXY_SSE='proxy_http_version 1.1;
      proxy_set_header Host $http_host;
      proxy_set_header X-Request-Id $http_x_request_id;
      proxy_set_header X-Forwarded-For $fwd_for;
      proxy_set_header Cookie $http_cookie;
      proxy_set_header Authorization $http_authorization;
      proxy_buffering off;
      proxy_cache off;
      proxy_read_timeout 3600s;
      proxy_pass http://127.0.0.1:8081;'

NGX_PROXY_GW='proxy_http_version 1.1;
      proxy_set_header Host $http_host;
      proxy_set_header X-Request-Id $http_x_request_id;
      proxy_set_header X-Forwarded-For $fwd_for;
      proxy_set_header Authorization $http_authorization;
      proxy_set_header Connection $connection_upgrade;
      proxy_set_header Upgrade $http_upgrade;
      proxy_read_timeout 120s;
      proxy_buffering off;
      proxy_pass http://127.0.0.1:8080;'

# 采集器上报，打到算力进程。
NGX_PROXY_INV='proxy_http_version 1.1;
      proxy_set_header Host $http_host;
      proxy_set_header X-Request-Id $http_x_request_id;
      proxy_set_header Authorization $http_authorization;
      proxy_pass http://127.0.0.1:8084;'

# ngx_allow 来源列表 本机绑定地址：只放行这些来源，其余一律拒绝。本机回环和绑定地址用于安装脚本自检。
ngx_allow() {
  local sources=$1 bind=$2 s out
  out="allow 127.0.0.1;
    allow ${bind};"
  for s in $sources; do
    out+="
    allow ${s};"
  done
  out+="
    deny all;"
  printf '%s' "$out"
}

# 从标准输入读模板，替换占位符后写到标准输出。
ngx_render() {
  shopt -u patsub_replacement 2>/dev/null || true
  local t
  t=$(cat)
  t=${t//@PROXY_CP@/$NGX_PROXY_CP}
  t=${t//@PROXY_SSE@/$NGX_PROXY_SSE}
  t=${t//@PROXY_GW@/$NGX_PROXY_GW}
  t=${t//@PROXY_INV@/$NGX_PROXY_INV}
  t=${t//@ALLOW@/$NGX_ALLOW}
  t=${t//@LISTEN@/$NGX_LISTEN}
  t=${t//@NAMES@/$NGX_NAMES}
  t=${t//@UPLOAD_MAX@/$EDGE_UPLOAD_MAX}
  t=${t//@API_MAX@/$EDGE_API_BODY_MAX}
  printf '%s\n' "$t"
}

# 公网入口：默认站点只回 404，探活路径例外；门户按白名单；API 站点只有 /v1。
ngx_edge_servers() {
  NGX_ALLOW=$(ngx_allow "$EDGE_ALLOW" "$EDGE_BIND")

  NGX_LISTEN="listen ${EDGE_BIND}:${EDGE_PORT} default_server;"
  NGX_NAMES="_"
  ngx_render <<'EOF'
  # 公网入口默认站点：未匹配的 Host、直接访问 IP 一律 404，不转发到控制面或网关。
  # /healthz、/readyz 只供负载均衡探活：带 X-Forwarded-For 的请求（客户流量）一律 404。
  server {
    @LISTEN@
    server_name @NAMES@;
    @ALLOW@
    location = /healthz {
      if ($http_x_forwarded_for != "") { return 404; }
      proxy_pass http://127.0.0.1:8080/healthz;
    }
    location = /readyz {
      if ($http_x_forwarded_for != "") { return 404; }
      proxy_pass http://127.0.0.1:8080/readyz;
    }
    location / { return 404; }
  }
EOF

  NGX_LISTEN="listen ${EDGE_BIND}:${EDGE_PORT};"
  NGX_NAMES="$API_HOST"
  ngx_render <<'EOF'
  # API 站点：只有 /v1 到网关。其余路径（含 /metrics）404。
  server {
    @LISTEN@
    server_name @NAMES@;
    @ALLOW@
    location = /healthz {
      if ($http_x_forwarded_for != "") { return 404; }
      proxy_pass http://127.0.0.1:8080/healthz;
    }
    location = /readyz {
      if ($http_x_forwarded_for != "") { return 404; }
      proxy_pass http://127.0.0.1:8080/readyz;
    }
    location /v1/ {
      client_max_body_size @API_MAX@;
      @PROXY_GW@
    }
    location / { return 404; }
  }
EOF

  NGX_NAMES="$PORTAL_HOST"
  ngx_render <<'EOF'
  # 门户站点：白名单以外 404。路径白名单只是公网边界，登录后的能力码和数据范围在控制面。
  server {
    @LISTEN@
    server_name @NAMES@;
    @ALLOW@
    client_max_body_size 1m;

    location = /healthz {
      if ($http_x_forwarded_for != "") { return 404; }
      proxy_pass http://127.0.0.1:8081/healthz;
    }

    # 1) 在放行前缀之内、但只属于控制台的路径。
    location ~ ^/api/v1/accounts/[^/]+/test-topup/?$ { return 404; }
    location ~ ^/api/v1/payments/[^/]+/(sandbox-pay|sync|refund)/?$ { return 404; }
    location ~ ^/api/v1/(recharges|orders)/[^/]+/(confirm|refund)/?$ { return 404; }
    location ~ ^/api/v1/invoices/[^/]+/(issue|credit)/?$ { return 404; }
    location ~ ^/api/v1/provisioning/[^/]+/(retry|force-release)/?$ { return 404; }
    location ~ ^/api/v1/resources/[^/]+/force-release/?$ { return 404; }
    location ~ ^/api/v1/kyc/[^/]+/review/?$ { return 404; }
    location ~ ^/api/v1/kyc/[^/]+/payment/dispatch/?$ { return 404; }

    # 2) 明确拒绝：控制台页面与接口、内部、集群、指标。
    location ~ ^/(login|channels|routes|routing|tenants|users|idps|roles|capabilities|rate-limits|validate|safety|counters|metering|pipeline|holds|prices|recon-tickets|compute|resource-overview|kyc-review|health|traces|alerts|audit|tools|token-blacklist|internal|agent|metrics|readyz)(/|$) { return 404; }
    location ~ ^/api/v1/(channels|channel-providers|routes|route-policies|routing|tenants|iam|settings|rate-limits|validate-policies|safety|counters|admission|metering|token-blacklist|ip-blacklist|exchange-rates|recon-tickets|compute|health|traces|alerts|audit)(/|$) { return 404; }

    # 3) 需要大请求体的上传，只对这三条放宽。
    location ~ ^/api/v1/(kyc/documents|knowledge-bases/[^/]+/documents|studio/references)$ {
      client_max_body_size @UPLOAD_MAX@;
      @PROXY_CP@
    }

    # 4) 登录前就能到达的接口，以及支付、人脸核验、知识库下载的回调。
    location ~ ^/api/v1/auth/(login|logout|register|me|password|password/forgot|password/reset|login-log|reauth|methods|phone/status|sms/send|verify-email|verify-email/resend|sso/start|sso/callback)$ {
      @PROXY_CP@
    }
    location ~ ^/api/v1/(payments/callback(/[^/]+)?|kyc/face/callback)$ {
      limit_except POST { deny all; }
      @PROXY_CP@
    }
    location = /api/v1/kb/objects {
      limit_except GET { deny all; }
      @PROXY_CP@
    }
    location = /api/v1/provisioning/events {
      limit_except GET { deny all; }
      @PROXY_SSE@
    }

    # 5) 登录后的租户接口。读写都放行的前缀。
    location ~ ^/api/v1/(tokens|recharges|orders|invoices|invoice-profile|spend-budgets|members|me|email-domains|kyc|notifications|notification-subscriptions|notification-deliveries|notification-destinations/feishu|knowledge-bases|kb-documents|ai-entry|studio|agents|exports|price-plans/quote)(/.*)?$ {
      @PROXY_CP@
    }
    # 只放行单个 POST。
    location ~ ^/api/v1/(bills/[^/]+/settle|provisioning/[^/]+/release|resources/[^/]+/release)$ {
      limit_except POST { deny all; }
      @PROXY_CP@
    }
    # 只读。billing/anomalies 是账务明细页的对账异常列表（按租户范围返回，需 ledger.read）。
    location ~ ^/api/v1/(usage|accounts|ledger|billing/anomalies|payments|bills|credits|quotas|skus|catalog|bundles|bundle-scenarios|sku-mappings|provisioning|resources|tools|billing-guide|price-plans/effective)(/.*)?$ {
      limit_except GET { deny all; }
      @PROXY_CP@
    }

    # 6) 页面与静态资源。页面本身不含权限，权限在接口上。
    location ^~ /assets/ {
      limit_except GET { deny all; }
      @PROXY_CP@
    }
    location = / {
      limit_except GET { deny all; }
      @PROXY_CP@
    }
    location = /portal/login {
      limit_except GET { deny all; }
      @PROXY_CP@
    }
    location ~ ^/(home|forbidden|account/(password|invites|email)|tokens|models|batch|studio/[a-z]+|billing-details|billing-guide|playground|api-guide|account-center|recharges|catalog|provisioning|resources|knowledge-bases|agents|kyc|inbox|notify-subscriptions|notify-deliveries|usage|quotas|budgets|ledger|accounts|credits|payments|cashier/.+|orders|bills|invoices|members|bundles)/?$ {
      limit_except GET { deny all; }
      @PROXY_CP@
    }

    location / { return 404; }
  }
EOF
}

# 控制台入口：只绑办公网或 VPN 可达的地址。/internal/、/agent/ 和 /v1 都不出去。
ngx_console_servers() {
  NGX_ALLOW=$(ngx_allow "$CONSOLE_ALLOW" "$CONSOLE_BIND")

  NGX_LISTEN="listen ${CONSOLE_BIND}:${CONSOLE_PORT} default_server;"
  NGX_NAMES="_"
  ngx_render <<'EOF'
  server {
    @LISTEN@
    server_name @NAMES@;
    @ALLOW@
    location = /healthz {
      proxy_pass http://127.0.0.1:8081/healthz;
    }
    location / { return 404; }
  }
EOF

  NGX_LISTEN="listen ${CONSOLE_BIND}:${CONSOLE_PORT};"
  NGX_NAMES="$CONSOLE_HOST"
  ngx_render <<'EOF'
  server {
    @LISTEN@
    server_name @NAMES@;
    @ALLOW@
    client_max_body_size @UPLOAD_MAX@;
    location ^~ /internal/ { return 404; }
    location ^~ /agent/ { return 404; }
    location ^~ /v1/ { return 404; }
    location = /metrics { return 404; }
    location = /api/v1/provisioning/events {
      @PROXY_SSE@
    }
    location / {
      @PROXY_CP@
    }
  }
EOF
}

# 集群入口：只放行集群出口网段。代理领任务、回写，采集器上报库存。
ngx_cluster_servers() {
  NGX_ALLOW=$(ngx_allow "$CLUSTER_ALLOW" "$CLUSTER_BIND")
  NGX_LISTEN="listen ${CLUSTER_BIND}:${CLUSTER_PORT} default_server;"
  NGX_NAMES="_"
  ngx_render <<'EOF'
  server {
    @LISTEN@
    server_name @NAMES@;
    @ALLOW@
    client_max_body_size 8m;
    location ^~ /agent/v1/ {
      limit_except POST { deny all; }
      @PROXY_CP@
    }
    location = /v1/inventory {
      limit_except POST { deny all; }
      @PROXY_INV@
    }
    location = /healthz {
      proxy_pass http://127.0.0.1:8081/healthz;
    }
    location / { return 404; }
  }
EOF
}

write_nginx_split() {
  {
    cat <<'EOF'
worker_processes 1;
error_log /var/log/nginx/error.log warn;
pid /tmp/nginx.pid;
events { worker_connections 1024; }
http {
  server_tokens off;
  client_max_body_size 1m;
  map $http_upgrade $connection_upgrade {
    default upgrade;
    '' close;
  }
  # 公网负载均衡必须覆盖（而不是追加）X-Forwarded-For，网关按该头最左侧的地址做 Key 的来源白名单。
  # 没有该头时（本机探活、集群直连）用对端地址。
  map $http_x_forwarded_for $fwd_for {
    default $http_x_forwarded_for;
    '' $remote_addr;
  }
EOF
    ngx_edge_servers
    ngx_console_servers
    ngx_cluster_servers
    echo "}"
  } > "$NGINX_CONF"
}

write_nginx() {
  if [[ "$EDGE_MODE" == split ]]; then
    write_nginx_split
  else
    write_nginx_legacy
  fi
}

wait_http() {
  local url=$1 tries=${2:-60} i
  for i in $(seq 1 "$tries"); do
    if curl -fsS "$url" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  echo "超时: $url" >&2
  return 1
}

start_deps() {
  echo "==> MySQL / Redis / Kafka（只绑 127.0.0.1）"
  # 口令经环境变量交给 Compose。MySQL 口令只在数据卷第一次初始化时生效。
  MYSQL_ROOT_PASSWORD="$MYSQL_ROOT_PASSWORD" REDIS_PASSWORD="$REDIS_PASSWORD" \
    docker compose -f "$ROOT/docker-compose.yml" up -d
  local i
  local -a redis_auth=()
  [[ -z "$REDIS_PASSWORD" ]] || redis_auth=(-e "REDISCLI_AUTH=${REDIS_PASSWORD}")
  for i in $(seq 1 60); do
    # 用口令真实登录一次：mysqladmin ping 在口令错误时也返回 0，不能证明连接串可用。
    if docker exec -e "MYSQL_PWD=${MYSQL_ROOT_PASSWORD}" token-gw-mysql mysql -uroot -h127.0.0.1 -e 'select 1' >/dev/null 2>&1 \
      && docker exec ${redis_auth[@]+"${redis_auth[@]}"} token-gw-redis redis-cli ping 2>/dev/null | grep -q PONG; then
      echo "依赖已就绪"
      return 0
    fi
    sleep 2
  done
  die "MySQL 或 Redis 在 2 分钟内没有就绪，或口令与已有数据卷不一致。已有数据卷要换口令，先在库内 ALTER USER，再改 deploy/server.env（见 README）。"
}

build_web() {
  echo "==> 构建页面（网关地址 ${API_ORIGIN}）"
  (cd "$ROOT/web" && npm ci && VITE_GATEWAY_URL="$API_ORIGIN" VITE_IDLE_TIMEOUT_MIN="${VITE_IDLE_TIMEOUT_MIN:-0}" npm run build)
  chmod -R a+rX "$ROOT/web/dist"
}

build_go() {
  echo "==> 编译 Go 程序"
  mkdir -p "$ROOT/bin"
  local name
  for name in "${SERVICES[@]}"; do
    CGO_ENABLED=0 go build -C "$ROOT" -o "$ROOT/bin/$name" "./cmd/$name"
    echo "[build] $name"
  done
}

write_unit() {
  local name=$1 pre=${2:-} after=${3:-}
  local unit="/etc/systemd/system/token-${name}.service"
  {
    echo "[Unit]"
    echo "Description=token ${name}"
    echo "After=network-online.target docker.service ${after}"
    echo "Wants=network-online.target"
    echo
    echo "[Service]"
    echo "Type=simple"
    echo "User=token"
    echo "Group=token"
    echo "WorkingDirectory=${ROOT}"
    echo "Environment=TZ=Asia/Shanghai"
    echo "TimeoutStartSec=120"
    if [[ -n "$pre" ]]; then
      echo "ExecStartPre=${pre}"
    fi
    echo "ExecStart=${ROOT}/bin/${name}"
    echo "Restart=on-failure"
    echo "RestartSec=3"
    echo "LimitNOFILE=65535"
    echo
    echo "[Install]"
    echo "WantedBy=multi-user.target"
  } > "$unit"
}

install_units() {
  id token >/dev/null 2>&1 || useradd --system --home "$ROOT" --shell /usr/sbin/nologin token
  mkdir -p "$ROOT/data/objects" "$ROOT/bin"
  chown token:token "$LOCAL_ENV" "$ROOT/bin" "$ROOT/data" "$ROOT/data/objects"
  chmod 640 "$LOCAL_ENV"
  chmod 755 "$ROOT/bin/"*

  local wait_mysql='/bin/bash -c "for ((i=1;i<=60;i++)); do (: >/dev/tcp/127.0.0.1/3307) >/dev/null 2>&1 && (: >/dev/tcp/127.0.0.1/6379) >/dev/null 2>&1 && exit 0; sleep 1; done; exit 1"'
  local wait_cp='/bin/bash -c "for ((i=1;i<=60;i++)); do curl -fsS http://127.0.0.1:8081/healthz >/dev/null 2>&1 && exit 0; sleep 1; done; exit 1"'
  local wait_compute='/bin/bash -c "for ((i=1;i<=60;i++)); do curl -fsS http://127.0.0.1:8084/healthz >/dev/null 2>&1 && exit 0; sleep 1; done; exit 1"'
  local wait_gw='/bin/bash -c "for ((i=1;i<=60;i++)); do curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1 && exit 0; sleep 1; done; exit 1"'

  write_unit controlplane "$wait_mysql"
  write_unit billing "$wait_cp" token-controlplane.service
  write_unit metering "$wait_cp" token-controlplane.service
  write_unit compute "$wait_cp" token-controlplane.service
  write_unit gateway "$wait_cp" token-controlplane.service
  write_unit aiplatform "$wait_gw" token-gateway.service
  write_unit inference "$wait_compute" token-compute.service
  systemctl disable --now token-fakeupstream.service >/dev/null 2>&1 || true
  systemctl daemon-reload

  local name
  for name in controlplane billing metering compute gateway inference aiplatform; do
    systemctl enable "token-${name}.service" >/dev/null
  done
}

start_units() {
  echo "==> 启动业务进程"
  systemctl restart token-controlplane
  wait_http http://127.0.0.1:8081/healthz 90 || die "控制面未就绪，查看 journalctl -u token-controlplane"
  systemctl restart token-billing token-metering token-compute
  wait_http http://127.0.0.1:8083/healthz 60 || die "计费未就绪"
  wait_http http://127.0.0.1:8082/healthz 60 || die "计量未就绪"
  wait_http http://127.0.0.1:8084/healthz 60 || die "算力未就绪"
  systemctl restart token-inference
  wait_http http://127.0.0.1:18090/healthz 60 || die "推理未就绪"
  systemctl restart token-gateway
  wait_http http://127.0.0.1:8080/healthz 30 || die "网关未就绪"
  wait_http http://127.0.0.1:8080/readyz 60 || die "网关没有载入配置快照，查看 journalctl -u token-gateway"
  systemctl restart token-aiplatform
  wait_http http://127.0.0.1:8085/healthz 60 || die "AI 平台未就绪"
}

# 先用同一镜像检查生成的配置，通过后才替换正在运行的入口。
validate_nginx() {
  local image
  image=$(docker compose -f "$EDGE_COMPOSE" config --images 2>/dev/null | head -n 1 || true)
  [[ -n "$image" ]] || return 0
  docker run --rm --entrypoint nginx -v "$NGINX_CONF:/etc/nginx/nginx.conf:ro" "$image" -t >/dev/null 2>&1 \
    || { docker run --rm --entrypoint nginx -v "$NGINX_CONF:/etc/nginx/nginx.conf:ro" "$image" -t >&2 || true; die "生成的入口配置没有通过 nginx -t：$NGINX_CONF"; }
}

# 入口自检用的地址：split 形态绑定在内网地址上，回环不通。
edge_probe_host() {
  if [[ "$EDGE_MODE" == split ]]; then printf '%s' "$EDGE_BIND"; else printf '127.0.0.1'; fi
}

start_edge() {
  if [[ "$EDGE_MODE" == split ]]; then
    echo "==> 入口（公网 ${EDGE_BIND}:${EDGE_PORT}，控制台 ${CONSOLE_BIND}:${CONSOLE_PORT}，集群 ${CLUSTER_BIND}:${CLUSTER_PORT}）"
  else
    echo "==> 入口 :${EDGE_PORT}"
  fi
  write_nginx
  validate_nginx
  docker rm -f token-gw-edge >/dev/null 2>&1 || true
  docker compose -f "$EDGE_COMPOSE" up -d
  if [[ "$EDGE_MODE" == split ]]; then
    # 公网入口探活不带 X-Forwarded-For，可以通过；控制台入口按域名探。
    wait_http "http://$(edge_probe_host):${EDGE_PORT}/healthz" 30 || die "公网入口未就绪"
    wait_http "http://${CONSOLE_BIND}:${CONSOLE_PORT}/healthz" 30 || die "控制台入口未就绪"
    wait_http "http://${CLUSTER_BIND}:${CLUSTER_PORT}/healthz" 30 || die "集群入口未就绪"
  else
    wait_http "http://127.0.0.1:${EDGE_PORT}/healthz" 30 || die "入口未就绪"
  fi
}

fix_owner() {
  chown token:token "$LOCAL_ENV" "$ROOT/bin" "$ROOT/data" "$ROOT/data/objects" "$ROOT/bin/"* 2>/dev/null || true
  chmod 640 "$LOCAL_ENV"
  chmod 755 "$ROOT/bin/"*
  chown -R token:token "$ROOT/data"
}

do_install() {
  load_server_env
  write_local_env
  start_deps
  build_web
  build_go
  install_units
  fix_owner
  start_units
  start_edge
  do_check
  cat <<EOF

部署完成。
  控制台  ${CONSOLE_ORIGIN}/login
  门户    ${PORTAL_ORIGIN}/portal/login
  调用    ${API_ORIGIN}/v1
  管理员  admin
  密码    $(kv "$LOCAL_ENV" ADMIN_BOOTSTRAP_PASSWORD)
密码只在数据库还没有用户时用来创建 admin。请登录后立即修改。
数据库口令为 deploy/server.env 的 MYSQL_ROOT_PASSWORD（未填写为 token）。不要执行 docker compose down -v。
EOF
  if [[ "$EDGE_MODE" == split ]]; then
    cat <<EOF

入口监听（负载均衡与防火墙按此配置）：
  公网入口   ${EDGE_BIND}:${EDGE_PORT}  来源 ${EDGE_ALLOW}  （门户 ${PORTAL_HOST}、API ${API_HOST}）
  控制台入口 ${CONSOLE_BIND}:${CONSOLE_PORT}  来源 ${CONSOLE_ALLOW}  （${CONSOLE_HOST}）
  集群入口   ${CLUSTER_BIND}:${CLUSTER_PORT}  来源 ${CLUSTER_ALLOW}  （/agent/v1、POST /v1/inventory）
支付回调地址 ${PSP_NOTIFY_BASE}
公网形态下，实际可达性还要从公网、办公网、集群三边各测一遍，见 docs/公网暴露落地方案.md 第 7 节。
EOF
  fi
}

do_check() {
  load_server_env
  local name port path code pass
  local -a checks=(
    "8081 /healthz"
    "8080 /healthz"
    "8080 /readyz"
    "8082 /healthz"
    "8083 /healthz"
    "8084 /healthz"
    "8085 /healthz"
    "18090 /healthz"
  )
  for name in "${checks[@]}"; do
    port=${name%% *}
    path=${name#* }
    wait_http "http://127.0.0.1:${port}${path}" 5 \
      && echo "OK   ${port}${path}" \
      || echo "DOWN ${port}${path}"
  done
  pass=$(kv "$LOCAL_ENV" ADMIN_BOOTSTRAP_PASSWORD)
  if [[ -n "$pass" ]]; then
    code=$(curl -sS -o /dev/null -w '%{http_code}' \
      -H 'Content-Type: application/json' \
      -d "{\"name\":\"admin\",\"password\":\"${pass}\",\"entry\":\"console\"}" \
      http://127.0.0.1:8081/api/v1/auth/login || true)
    echo "登录 ${code}（200 表示管理员密码可用）"
  fi
  if [[ "$EDGE_MODE" == split ]]; then
    check_split_edges
  elif curl -fsS "http://127.0.0.1:${EDGE_PORT}/login" >/dev/null 2>&1; then
    echo "OK   入口 /login"
  else
    echo "DOWN 入口 :${EDGE_PORT}/login"
  fi
}

# status_of 打印一次请求的状态码。第 1 个参数是 curl 的目标，其余原样传给 curl。
status_of() {
  curl -sS -o /dev/null -m 5 -w '%{http_code}' "$@" 2>/dev/null || printf '000'
}

# expect_code 说明 期望码 实际码。期望码可以用 | 列出多个。
expect_code() {
  if [[ "|$2|" == *"|$3|"* ]]; then
    echo "OK   $1 -> $3"
  else
    echo "DOWN $1 -> $3（期望 $2）"
  fi
}

# 第 7 节阻断项里能在本机判断的几条：公网入口无默认站点、门户与 API 站点只放行白名单、
# 控制台和集群入口各自的边界、门户上 entry=console 被拒绝。
check_split_edges() {
  local edge="http://${EDGE_BIND}:${EDGE_PORT}" console="http://${CONSOLE_BIND}:${CONSOLE_PORT}" cluster="http://${CLUSTER_BIND}:${CLUSTER_PORT}"
  local body='{"name":"nobody","password":"nobody","entry":"console"}'
  echo "-- 公网入口 ${edge}"
  expect_code "无 Host 访问 /" 404 "$(status_of "$edge/")"
  expect_code "无 Host 访问 /login" 404 "$(status_of "$edge/login")"
  expect_code "门户 /login" 404 "$(status_of -H "Host: ${PORTAL_HOST}" "$edge/login")"
  expect_code "门户 /internal/v1/config/snapshot" 404 "$(status_of -H "Host: ${PORTAL_HOST}" "$edge/internal/v1/config/snapshot")"
  expect_code "门户 /agent/v1/heartbeat" 404 "$(status_of -H "Host: ${PORTAL_HOST}" -X POST "$edge/agent/v1/heartbeat")"
  expect_code "门户 /metrics" 404 "$(status_of -H "Host: ${PORTAL_HOST}" "$edge/metrics")"
  expect_code "门户 /api/v1/channels" 404 "$(status_of -H "Host: ${PORTAL_HOST}" "$edge/api/v1/channels")"
  expect_code "门户 /api/v1/iam/users" 404 "$(status_of -H "Host: ${PORTAL_HOST}" "$edge/api/v1/iam/users")"
  expect_code "门户 /portal/login" 200 "$(status_of -H "Host: ${PORTAL_HOST}" "$edge/portal/login")"
  expect_code "门户登录带 entry=console" 403 "$(status_of -H "Host: ${PORTAL_HOST}" -H 'Content-Type: application/json' -d "$body" "$edge/api/v1/auth/login")"
  expect_code "API / " 404 "$(status_of -H "Host: ${API_HOST}" "$edge/")"
  expect_code "API /api/v1/auth/me" 404 "$(status_of -H "Host: ${API_HOST}" "$edge/api/v1/auth/me")"
  expect_code "API /metrics" 404 "$(status_of -H "Host: ${API_HOST}" "$edge/metrics")"
  expect_code "API /v1/models 无 Key" 401 "$(status_of -H "Host: ${API_HOST}" "$edge/v1/models")"
  expect_code "客户流量 /healthz（带 X-Forwarded-For）" 404 "$(status_of -H "Host: ${API_HOST}" -H 'X-Forwarded-For: 203.0.113.9' "$edge/healthz")"
  echo "-- 控制台入口 ${console}"
  expect_code "控制台 /login" 200 "$(status_of -H "Host: ${CONSOLE_HOST}" "$console/login")"
  expect_code "控制台 /internal/v1/config/snapshot" 404 "$(status_of -H "Host: ${CONSOLE_HOST}" "$console/internal/v1/config/snapshot")"
  expect_code "控制台 /v1/models" 404 "$(status_of -H "Host: ${CONSOLE_HOST}" "$console/v1/models")"
  expect_code "无 Host 访问 /login" 404 "$(status_of "$console/login")"
  echo "-- 集群入口 ${cluster}"
  expect_code "集群 /agent/v1/heartbeat 无令牌（503 表示集群任务通道未启用）" "401|503" "$(status_of -X POST "$cluster/agent/v1/heartbeat")"
  expect_code "集群 /v1/inventory 无令牌" 401 "$(status_of -X POST "$cluster/v1/inventory")"
  expect_code "集群 /login" 404 "$(status_of "$cluster/login")"
  echo "（以上只验证入口规则。公网、办公网、集群三边的实际可达性要从各自网段再测一遍。）"
}

do_stop() {
  systemctl stop token-aiplatform token-gateway token-inference token-fakeupstream token-compute token-metering token-billing token-controlplane >/dev/null 2>&1 || true
  docker compose -f "$EDGE_COMPOSE" stop >/dev/null 2>&1 || true
  docker compose -f "$ROOT/docker-compose.yml" stop
  echo "已停止业务和依赖容器，数据卷仍保留。"
}

main() {
  local cmd=${1:-install}
  case "$cmd" in
    -h|--help|help) usage ;;
    install|upgrade|check|stop) ;;
    *) usage ;;
  esac
  ensure_os
  ensure_root "$@"
  cd "$ROOT"
  case "$cmd" in
    install|upgrade) do_install ;;
    check) do_check ;;
    stop) do_stop ;;
  esac
}

main "$@"
