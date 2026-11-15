#!/usr/bin/env bash
# 在私有的挂载命名空间里运行（run.sh 用 sudo unshare -m 进入，绑定挂载 $RUN/hosts 到 /etc/hosts，
# 再用 setpriv 降回普通用户）：/etc/hosts 把每个集群 ID 解析到它的 agent 端点所在的回环地址，
# 相当于 agent Pod 的 hostAliases（proxy-agent 按 DIAL_REQ 里的地址原样拨号）。
# 用法：proxy-agents.sh <RUN> <集群数> <二进制目录> <PKI 目录> <拉起总时长秒>
RUN=$1; N=$2; B=$3; PKI=$4; RAMP=${5:-60}
mkdir -p "$RUN/logs/pa"
for i in $(seq 1 "$N"); do
  id=$(printf 'cl-%04d' "$i"); ip="127.3.$((i / 100)).$((i % 100 + 1))"
  "$B/proxy-agent" --agent-id="$id" --agent-identifiers="host=$id" \
    --proxy-server-host=127.0.0.1 --proxy-server-port=20300 \
    --ca-cert="$PKI/gateway-ca.crt" --agent-cert="$PKI/agents/$id.crt" --agent-key="$PKI/agents/$id.key" \
    --health-server-host="$ip" --health-server-port=20398 \
    --admin-bind-address="$ip" --admin-server-port=20399 \
    --sync-interval=1s --sync-interval-cap=10s --probe-interval=1s -v=0 \
    >"$RUN/logs/pa/$id.log" 2>&1 &
  sleep "$(awk -v r="$RAMP" -v n="$N" 'BEGIN{printf "%.3f", r/n}')"
done
while true; do
  wait -n -p p; rc=$?
  [[ -z ${p:-} ]] && break
  echo "$(date +%s.%N) proxy-agent pid=$p exited rc=$rc" >>"$RUN/logs/supervisor.log"
  p=
done
