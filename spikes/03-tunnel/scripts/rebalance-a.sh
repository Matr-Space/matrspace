#!/usr/bin/env bash
# (a) 扩容一个副本后的重新均衡（RFC 0002 §9.3；§17 本文追加的验证点 4）。
# 先只有 gw-1、gw-2 两个副本在入口后面，500 个 agent 连上后，起 gw-3 并加进入口（“扩容”）。
# gw-1、gw-2 按 §9.3 的规则（超出平均数 20% 以上时每分钟至多关闭 2% 的会话）主动关闭会话；agent 带抖动
# 重连，落点由入口的轮询决定。每 15 秒记录各副本的会话数。用法：rebalance-a.sh [观察时长秒，默认 1200]
set -uo pipefail
. "$(dirname "$0")/env.sh"
OBS=${1:-1200}
export RUN=$V03/run/rebalance-a-$(date +%m%d-%H%M)
mkdir -p "$RUN"
. "$(dirname "$0")/common.sh"
trap 'stop_all' EXIT
N=500
TOKEN=$(head -c 18 /dev/urandom | base64 | tr -d '/+=')
supervise lb "$BIN/v03-lb" -listen 127.0.0.1:20300 -backends 127.0.0.1:20301,127.0.0.1:20302 -admin 127.0.0.1:20397
gw() {
  local r=$1 peers=() admins=()
  for o in 1 2 3; do [[ $o == "$r" ]] || { peers+=("gw-$o=127.0.0.1:2031$o"); admins+=("127.0.0.1:2033$o"); }; done
  supervise gw-$r "$BIN/v03-gateway" -impl a -id gw-$r -pki "$PKI" -listen 127.0.0.1:2030$r -frontend 127.0.0.1:2032$r \
    -admin 127.0.0.1:2033$r -peer-listen 127.0.0.1:2031$r -peer-egress 127.0.0.1:2031$((r + 3)) \
    -peers "$(IFS=,; echo "${peers[*]}")" -peer-token "$TOKEN" -rebalance -peer-admins "$(IFS=,; echo "${admins[*]}")"
}
gw 1; gw 2
sleep 3
supervise agents "$BIN/v03-agents" -impl a -from 1 -to $N -entry 127.0.0.1:20300 -pki "$PKI" -admin 127.0.0.1:20345 -ramp 60s
until [[ $(jget http://127.0.0.1:20345/debug/stats | python3 -I -c 'import json,sys; print(json.load(sys.stdin)["connected"])' 2>/dev/null) == "$N" ]]; do sleep 5; done
sleep 30
counts() {
  local c=()
  for r in 1 2 3; do
    c+=("$(jget http://127.0.0.1:2033$r/debug/stats | python3 -I -c 'import json,sys; print(json.load(sys.stdin)["tunnel"]["localSessions"])' 2>/dev/null || echo -)")
  done
  echo "$(date +%s) ${c[*]}"
}
counts | tee -a "$RUN/counts.txt"
T0=$(date +%s); echo "$T0 scale-up" >>"$RUN/counts.txt"
gw 3
sleep 2
curl -s "http://127.0.0.1:20397/backends?set=127.0.0.1:20301,127.0.0.1:20302,127.0.0.1:20303" >>"$RUN/run.log"
while (( $(date +%s) - T0 < OBS )); do sleep 15; counts | tee -a "$RUN/counts.txt"; done
grep -h "rebalance:" "$RUN"/logs/gw-*.log >"$RUN/rebalance-actions.txt"
awk '{s+=$NF} END{print "sessions closed by rebalancing:", s}' FS='closed=' "$RUN/rebalance-actions.txt" | tee -a "$RUN/run.log"
