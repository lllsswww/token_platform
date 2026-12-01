#!/usr/bin/env bash
# 在 Linux 服务器上部署 token_system：依赖容器、编译、systemd、统一入口。
# 用法（在 token_system 目录，或任意目录用绝对路径）：
#   sudo bash deploy/install.sh
#   sudo bash deploy/install.sh upgrade
#   sudo bash deploy/install.sh check
#   sudo bash deploy/install.sh stop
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

origin_of() {
  local host=$1
  [[ -n "$host" ]] || host=$PUBLIC_HOST
  if { [[ "$PUBLIC_SCHEME" == http && "$EDGE_PORT" == 80 ]] || [[ "$PUBLIC_SCHEME" == https && "$EDGE_PORT" == 443 ]]; }; then
    printf '%s://%s' "$PUBLIC_SCHEME" "$host"
  else
    printf '%s://%s:%s' "$PUBLIC_SCHEME" "$host" "$EDGE_PORT"
  fi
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
  ADMIN_BOOTSTRAP_PASSWORD=${ADMIN_BOOTSTRAP_PASSWORD:-}
  INFERENCE_BACKEND_URL=${INFERENCE_BACKEND_URL:-}
  INFERENCE_MODELS=${INFERENCE_MODELS:-demo-gpu}
  AI_CHAT_MODEL=${AI_CHAT_MODEL:-demo-gpu}
  # 这些开关的空值留到 write_local_env：server.env 优先，否则沿用已有 local.env，最后才用默认。
  # 默认与进程内置一致（legacy / node / local / 关闭匿名上报），升级不会改掉已经选过的值。

  if [[ -z "$PUBLIC_HOST" ]]; then
    PUBLIC_HOST=$(detect_ip)
    [[ -n "$PUBLIC_HOST" ]] || die "无法判断本机 IP，请在 deploy/server.env 填写 PUBLIC_HOST"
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
  [[ -n "$internal" ]] || internal=$(rand_hex 24)
  [[ -n "$psp" ]] || psp=$(rand_hex 24)
  [[ -n "$inventory" ]] || inventory=$(rand_hex 24)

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
  if [[ "$INVENTORY_ALLOW_UNAUTH" == true ]]; then
    echo "提示: INVENTORY_ALLOW_UNAUTH=true，任何人都能向 /v1/inventory 上报。生产请保持 false。"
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
MYSQL_DSN=root:token@tcp(127.0.0.1:3307)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true
LOCAL_SECRET_KEY=${secret}
ADMIN_BOOTSTRAP_PASSWORD=${ADMIN_BOOTSTRAP_PASSWORD}
AI_INTERNAL_KEY=${internal}
PSP_HMAC_SECRET=${psp}
PSP_SANDBOX=true
ALLOW_TEST_TOPUP=false
AUTH_TEST_IDP=false
PORTAL_EXPOSE_VERIFY_TOKEN=false
AUTH_PUBLIC_BASE=${console_origin}
AUTH_SSO_REDIRECT=${console_origin}/api/v1/auth/sso/callback
PSP_NOTIFY_BASE=${console_origin}/api/v1/payments/callback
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
      proxy_pass http://127.0.0.1:8080;
EOF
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

write_nginx() {
  cat > "$NGINX_CONF" <<EOF
worker_processes 1;
error_log /var/log/nginx/error.log warn;
pid /tmp/nginx.pid;
events { worker_connections 1024; }
http {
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
  echo "==> MySQL / Redis / Kafka"
  docker compose -f "$ROOT/docker-compose.yml" up -d
  local i
  for i in $(seq 1 60); do
    if docker exec token-gw-mysql mysqladmin ping -h 127.0.0.1 -ptoken --silent >/dev/null 2>&1 \
      && docker exec token-gw-redis redis-cli ping 2>/dev/null | grep -q PONG; then
      echo "依赖已就绪"
      return 0
    fi
    sleep 2
  done
  die "MySQL 或 Redis 在 2 分钟内没有就绪"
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

start_edge() {
  echo "==> 入口 :${EDGE_PORT}"
  write_nginx
  docker rm -f token-gw-edge >/dev/null 2>&1 || true
  docker compose -f "$EDGE_COMPOSE" up -d
  wait_http "http://127.0.0.1:${EDGE_PORT}/healthz" 30 || die "入口未就绪"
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
数据库口令与 docker-compose.yml 一致，当前为 token。不要执行 docker compose down -v。
EOF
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
  if curl -fsS "http://127.0.0.1:${EDGE_PORT}/login" >/dev/null 2>&1; then
    echo "OK   入口 /login"
  else
    echo "DOWN 入口 :${EDGE_PORT}/login"
  fi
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
