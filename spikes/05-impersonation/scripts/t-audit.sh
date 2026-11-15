#!/usr/bin/env bash
# 把网关审计与各集群 kube-apiserver 的审计日志按 jti / auditID 关联（RFC 0001 §3.3 候选 A）。
#   t-audit.sh <网关审计文件> <输出名> [集群=审计目录 ...]
source "$(dirname "$0")/env.sh"
GWLOG="$1"; NAME="$2"; shift 2
logs=""
for kv in "$@"; do
  c="${kv%%=*}"; d="${kv#*=}"
  sudo cat "$V05_DIR/audit/$d/audit.log" > "$RUN/audit-$d.log"
  logs="$logs,$c=$RUN/audit-$d.log"
done
"$BIN" correlate -gateway "$GWLOG" -logs "${logs#,}" -out "$OUT/$NAME.json"
