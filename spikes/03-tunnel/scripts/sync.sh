#!/usr/bin/env bash
# 在开发机上运行：把工作树同步到验证服务器的 ~/validations/v03/src/。
# 连接信息取自环境变量 MATR_LAB_SSH（user@host）与 MATR_LAB_KEY（私钥路径）。
set -euo pipefail
: "${MATR_LAB_SSH:?set MATR_LAB_SSH=user@host}"
key=${MATR_LAB_KEY:-$HOME/.ssh/matrspace-lab_ed25519}
root=$(cd "$(dirname "$0")/../../.." && pwd)
ssh_cmd="ssh -i $key -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=10"
$ssh_cmd "$MATR_LAB_SSH" 'mkdir -p ~/validations/v03/src'
rsync -az --delete --exclude .git --exclude node_modules --exclude 'bin/' --exclude '.kube/' \
  -e "$ssh_cmd" "$root/" "$MATR_LAB_SSH:validations/v03/src/"
