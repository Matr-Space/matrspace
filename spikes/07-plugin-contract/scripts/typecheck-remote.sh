#!/usr/bin/env bash
# Copyright 2026 The MatrSpace Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# 在验证服务器（Linux）上重复类型分发的检查：把 out/typecheck-run（不含 node_modules）与 typecheck-dist.sh 拷到
# ~/validations/v07/，在那里从公共 npm 源安装并运行 tsc。连接信息只从环境变量读取：
#   MATR_LAB_SSH=user@host（必填），MATR_LAB_KEY（默认 ~/.ssh/matrspace-lab_ed25519）。
# 先在本机运行 scripts/typecheck-dist.sh pack。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
: "${MATR_LAB_SSH:?set MATR_LAB_SSH=user@host}"
KEY="${MATR_LAB_KEY:-$HOME/.ssh/matrspace-lab_ed25519}"
SSH=(ssh -i "$KEY" -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=10)
REMOTE_DIR='validations/v07/spike'

"${SSH[@]}" "$MATR_LAB_SSH" "rm -rf ~/$REMOTE_DIR && mkdir -p ~/$REMOTE_DIR/scripts ~/$REMOTE_DIR/out"
rsync -a -e "${SSH[*]}" "$ROOT/scripts/typecheck-dist.sh" "$MATR_LAB_SSH:$REMOTE_DIR/scripts/"
rsync -a --exclude node_modules --exclude '*.log' --exclude 'typecheck-*.txt' -e "${SSH[*]}" "$ROOT/out/typecheck-run" "$MATR_LAB_SSH:$REMOTE_DIR/out/"
"${SSH[@]}" "$MATR_LAB_SSH" "bash -lc 'cd ~/$REMOTE_DIR && bash scripts/typecheck-dist.sh run'"
mkdir -p "$ROOT/out/logs"
rsync -a -e "${SSH[*]}" "$MATR_LAB_SSH:$REMOTE_DIR/out/typecheck-run/typecheck-linux.txt" "$ROOT/out/logs/"
