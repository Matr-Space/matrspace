#!/usr/bin/env bash
# 在 Mac 上运行：把原型同步到验证服务器的 ~/validations/v05/src。
# 连接信息来自环境变量 MATR_LAB_SSH（user@host）与 MATR_LAB_KEY（私钥路径）。
set -euo pipefail
: "${MATR_LAB_SSH:?设 MATR_LAB_SSH=user@host}"
KEY="${MATR_LAB_KEY:-$HOME/.ssh/matrspace-lab_ed25519}"
SSH="ssh -i $KEY -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=10"
HERE="$(cd "$(dirname "$0")/.." && pwd)"
$SSH "$MATR_LAB_SSH" 'mkdir -p ~/validations/v05/src'
rsync -a --delete --exclude results/ -e "$SSH" "$HERE/" "$MATR_LAB_SSH:validations/v05/src/"
