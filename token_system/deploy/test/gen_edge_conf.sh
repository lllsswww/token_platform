#!/usr/bin/env bash
# 用 install.sh 里的生成函数输出一份 split 形态的 nginx 配置，不需要 Docker、root 或集群。
# 用法：bash deploy/test/gen_edge_conf.sh [输出文件]
# 只用于本机检查生成结果。
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
INSTALL="$HERE/../install.sh"
OUT=${1:-/dev/stdout}

# 去掉最后的 main 调用，只加载函数。
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
sed '$d' "$INSTALL" > "$tmp"
# shellcheck disable=SC1090
source "$tmp"

export PUBLIC_SCHEME=https PORTAL_HOST=portal.example.com API_HOST=api.example.com CONSOLE_HOST=console.internal.example.com
export EDGE_PORT=8088 EDGE_BIND=10.0.0.5 EDGE_ALLOW=10.0.1.0/24,10.0.1.9
export CONSOLE_BIND=10.0.0.5 CONSOLE_ALLOW=172.16.0.0/16
export CLUSTER_BIND=10.0.0.5 CLUSTER_ALLOW=10.8.0.0/16
export PUBLIC_HOST= PUBLIC_PORT= CONSOLE_PORT= CLUSTER_PORT=
export EDGE_UPLOAD_MAX=20m EDGE_API_BODY_MAX=20m
EDGE_MODE=split
NGINX_CONF=$OUT
# detect_ip 在没有网络的机器上可能为空，这里不需要它。
setup_edge_mode
write_nginx_split
