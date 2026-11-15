#!/usr/bin/env bash
# 启动网关与 agent（后台进程，日志在 run/）。端口：网关 20500，(h1) 用的第二个网关 20501，
# agent 内层端点 20511（m1）、20512（m2）、20513（hub 的成员角色）。
#   start.sh main            网关 + m1、hub 两个 agent（主路径）
#   start.sh m2 <模式>       m2 的 agent：constrained | a2 | a1（回退档另开 mcp 过滤）
#   start.sh gw2             (h1)：以 m2 为 hub、hub 侧用 (a2) 形态的第二个网关
#   start.sh stop            全部停掉
source "$(dirname "$0")/env.sh"
source "$RUN/cluster-ids.env"
IDS="console=matr-impersonator-console,mcp=matr-impersonator-mcp,ext:demo:console=matr-impersonator-ext-demo-console,ext:demo:mcp=matr-impersonator-ext-demo-mcp"
GW="wss://127.0.0.1:20500/agent/v1/connect"

stop1() { # <名字>
  if [ -f "$RUN/$1.pid" ]; then kill "$(cat "$RUN/$1.pid")" 2>/dev/null || true; rm -f "$RUN/$1.pid"; sleep 0.5; fi
}
bg() { # <名字> <命令...>
  local name="$1"; shift
  stop1 "$name"
  nohup "$@" >"$RUN/$name.log" 2>&1 &
  echo $! > "$RUN/$name.pid"
  echo "启动 $name（pid $!）"
}

case "${1:-main}" in
  main)
    bg gateway "$BIN" gateway -listen 127.0.0.1:20500 -pki "$RUN/pki" -tokens "$RUN/tokens.json" \
      -clusters "${GW_CLUSTERS:-m1=$ID_M1,m2=$ID_M2,hub=$ID_HUB}" -hub-kubeconfig "$KUBE/gw-hub.kubeconfig" \
      -audit-log "$RUN/gateway-audit.jsonl" ${GW_EXTRA:-}
    sleep 1
    bg agent-m1 "$BIN" agent -cluster-id "$ID_M1" -gateway "$GW" -pki "$RUN/pki" -inner-listen 127.0.0.1:20511 \
      -kubeconfig "$KUBE/agent-m1.kubeconfig" -identities "$IDS" -mode constrained -path member ${AGENT_EXTRA:-}
    bg agent-hub "$BIN" agent -cluster-id "$ID_HUB" -gateway "$GW" -pki "$RUN/pki" -inner-listen 127.0.0.1:20513 \
      -kubeconfig "$KUBE/agent-hub.kubeconfig" -identities "console=matr-impersonator-console,mcp=matr-impersonator-mcp" \
      -mode constrained -path member -reject-platform-groups=${REJECT_PLATFORM:-true}
    ;;
  m2)
    mode="${2:-constrained}"
    extra=""
    if [ "$mode" != constrained ]; then extra="-mcp-readonly-filter"; fi
    bg agent-m2 "$BIN" agent -cluster-id "$ID_M2" -gateway "$GW" -pki "$RUN/pki" -inner-listen 127.0.0.1:20512 \
      -kubeconfig "$KUBE/agent-m2.kubeconfig" -identities "console=matr-impersonator-console,mcp=matr-impersonator-mcp" \
      -mode "$mode" -path member $extra
    ;;
  gw2)
    bg gateway2 "$BIN" gateway -listen 127.0.0.1:20501 -pki "$RUN/pki" -tokens "$RUN/tokens.json" \
      -hub-kubeconfig "$KUBE/gw-m2hub.kubeconfig" -hub-mode a2 -audit-log "$RUN/gateway2-audit.jsonl"
    ;;
  stop)
    for n in gateway gateway2 agent-m1 agent-m2 agent-hub agent-ext; do stop1 "$n"; done
    ;;
esac
