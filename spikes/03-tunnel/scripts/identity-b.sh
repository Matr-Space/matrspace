#!/usr/bin/env bash
# (b) 的会话身份与端口（RFC 0002 §9.2 第 7、8 条；§9.4 的 (b1) 与 (b2)）。不能与 run.sh 同时运行（端口相同）。
#
#   用例 1  (b1) 网关改写：持 cl-0001 证书的 proxy-agent 自报 cl-0002，经网关连入。期望：发往 cl-0002 的拨号
#           找不到 agent（503）；cl-0001 照常可达；网关的 rewritten 计数增加。
#   用例 2  (b1) 关掉改写（-b1-no-rewrite）：同一个 agent。看 proxy-server 是否把 cl-0002 的拨号交给它。
#   用例 3  (b2) 不经网关：proxy-server 直接以 agent CA 校验客户端证书（相当于入口按 SNI 分流到 proxy-server），
#           同一个 agent 直连。看 proxy-server 是否接受自报的 cl-0002。
#   用例 4  同一张证书两个 proxy-agent 同时经网关连入：看是否都被接受。
#   用例 5  共用端口：同一个网关监听上，拉取端点（HTTP/1.1 与 HTTP/2）与 agent 的 gRPC 流同时可用。
#
# 用例 2、3 里，恶意 agent 把 cl-0002 解析到自己的端点（它出示 cl-0001 的证书），网关的内层 TLS 应当拒绝。
set -uo pipefail
. "$(dirname "$0")/env.sh"
export RUN=$V03/run/identity-b
rm -rf "$RUN"; mkdir -p "$RUN"
. "$(dirname "$0")/common.sh"
trap 'stop_all' EXIT
out=$RUN/result.txt
say() { echo "$*" | tee -a "$out"; }
KC=$V03/member.kubeconfig

ps_start() { # ps_start <r> <cluster-ca>
  supervise ps-$1 "$BIN/proxy-server" --mode=grpc --server-id=ps-$1 --server-count=1 \
    --server-port=2037$1 --server-bind-address=127.0.0.1 \
    --server-cert="$PKI/proxy-server.crt" --server-key="$PKI/proxy-server.key" --server-ca-cert="$PKI/gateway-ca.crt" \
    --agent-port=2036$1 --agent-bind-address=127.0.0.1 \
    --cluster-cert="$PKI/proxy-server.crt" --cluster-key="$PKI/proxy-server.key" --cluster-ca-cert="$2" \
    --admin-port=2038$1 --admin-bind-address=127.0.0.1 --health-port=2039$1 --health-bind-address=127.0.0.1 \
    --proxy-strategies=destHost --uds-name= -v=2
}
gw_start() { # gw_start <r> [额外参数]
  local r=$1; shift
  supervise gw-$r "$BIN/v03-gateway" -impl b -id gw-$r -pki "$PKI" -listen 127.0.0.1:2030$r -frontend 127.0.0.1:2032$r \
    -admin 127.0.0.1:2033$r -proxy-servers 127.0.0.1:2037$r -proxy-server-agent-ports 127.0.0.1:2036$r -agent-port 20350 "$@"
}
# pa <名字> <证书集群> <自报 ID> <连接端口> <hosts 文件>：在私有挂载命名空间里起一个 proxy-agent
pa() {
  local name=$1 cert=$2 claim=$3 port=$4 hosts=$5
  sudo unshare -m --propagation private bash -c "mount --bind '$hosts' /etc/hosts && exec setpriv --reuid=$(id -u) --regid=$(id -g) --init-groups \
    '$BIN/proxy-agent' --agent-id='$claim' --agent-identifiers='host=$claim' --proxy-server-host=127.0.0.1 --proxy-server-port=$port \
    --ca-cert='$PKI/gateway-ca.crt' --agent-cert='$PKI/agents/$cert.crt' --agent-key='$PKI/agents/$cert.key' \
    --health-server-host=127.3.9.$((RANDOM % 200 + 2)) --health-server-port=20398 --admin-bind-address=127.3.9.$((RANDOM % 200 + 2)) --admin-server-port=20399 \
    --sync-interval=1s -v=3" >"$RUN/logs/$name.log" 2>&1 &
  echo $! >"$RUN/pids/$name.sudo"
}
pa_stop() { pkill -u "$(id -u)" -f "proxy-agent --agent-id" ; sleep 2; }
probe() { curl -s -m 10 -o "$RUN/body.txt" -w '%{http_code}' "http://127.0.0.1:$1/clusters/$2/healthz"; }

# 成员侧端点：cl-0001 在 127.3.0.2，cl-0002 在 127.3.0.3
supervise agents "$BIN/v03-agents" -impl b -from 1 -to 2 -pki "$PKI" -admin 127.0.0.1:20345 -port 20350
honest=$RUN/hosts-honest; evil=$RUN/hosts-evil
printf '127.0.0.1 localhost\n127.3.0.2 cl-0001\n127.3.0.3 cl-0002\n' >"$honest"
printf '127.0.0.1 localhost\n127.3.0.2 cl-0001\n127.3.0.2 cl-0002\n' >"$evil"   # 把 cl-0002 指向自己（cl-0001 的端点）

ps_start 1 "$PKI/gateway-ca.crt"
gw_start 1
sleep 3

say "== 用例 1 (b1) 改写开：cl-0001 的证书自报 cl-0002"
pa evil1 cl-0001 cl-0002 20301 "$evil"
sleep 6
say "cl-0002 -> $(probe 20321 cl-0002) $(head -c 200 "$RUN/body.txt")"
say "cl-0001 -> $(probe 20321 cl-0001) $(head -c 200 "$RUN/body.txt")"
say "gateway tunnel stats: $(jget http://127.0.0.1:20331/debug/stats | grep -o '"tunnel":{[^}]*}')"
say "agent DIAL_REQ lines: $(grep -c 'Received DIAL_REQ' "$RUN/logs/evil1.log") $(grep -o 'dialAddress="[^"]*"' "$RUN/logs/evil1.log" | sort | uniq -c | tr '\n' ' ')"
pa_stop

say "== 用例 2 (b1) 改写关"
kill -9 "$(cat "$RUN/pids/gw-1.pid")"; sleep 1
# 让 supervise 以新参数重启：停掉旧的守护循环，换一个
kill "$(cat "$RUN/pids/gw-1.sup")" 2>/dev/null; sleep 6
gw_start 1 -b1-no-rewrite
sleep 3
pa evil2 cl-0001 cl-0002 20301 "$evil"
sleep 6
say "cl-0002 -> $(probe 20321 cl-0002) $(head -c 300 "$RUN/body.txt")"
say "agent DIAL_REQ lines: $(grep -o 'dialAddress="[^"]*"' "$RUN/logs/evil2.log" | sort | uniq -c | tr '\n' ' ')"
pa_stop

say "== 用例 3 (b2) 直连 proxy-server（以 agent CA 校验客户端证书）"
ps_start 2 "$PKI/agent-ca.crt"
gw_start 2
sleep 3
pa evil3 cl-0001 cl-0002 20362 "$evil"
sleep 6
say "cl-0002 -> $(probe 20322 cl-0002) $(head -c 300 "$RUN/body.txt")"
say "agent DIAL_REQ lines: $(grep -o 'dialAddress="[^"]*"' "$RUN/logs/evil3.log" | sort | uniq -c | tr '\n' ' ')"
say "proxy-server ps-2 log (agent registration): $(grep -E 'Register backend|Agent connected' "$RUN/logs/ps-2.log" | tail -3 | cut -c1-240 | tr '\n' ' ')"
pa_stop

say "== 用例 4 同一张证书两个 proxy-agent 经网关（改写关的 gw-1 已换回改写开）"
kill "$(cat "$RUN/pids/gw-1.sup")" 2>/dev/null; kill -9 "$(cat "$RUN/pids/gw-1.pid")"; sleep 6
gw_start 1
sleep 3
pa dup1 cl-0001 cl-0001 20301 "$honest"
pa dup2 cl-0001 cl-0001 20301 "$honest"
sleep 8
say "gateway tunnel stats: $(jget http://127.0.0.1:20331/debug/stats | grep -o '"tunnel":{[^}]*}')"
say "ps-1 backends for cl-0001: $(curl -s http://127.0.0.1:20381/metrics | grep -E '^konnectivity_network_proxy_server_(ready_backend_connections|total_backend_count|backend_count)' | tr '\n' ' ')"
say "ps-1 log: $(grep -E 'Agent connected|Register backend' "$RUN/logs/ps-1.log" | tail -4 | cut -c1-200 | tr '\n' ' ')"
okc=0; for k in $(seq 1 20); do [[ $(probe 20321 cl-0001) == 200 ]] && okc=$((okc + 1)); done
say "cl-0001 probes ok: $okc/20; dials per agent: dup1=$(grep -c 'Received DIAL_REQ' "$RUN/logs/dup1.log") dup2=$(grep -c 'Received DIAL_REQ' "$RUN/logs/dup2.log")"

say "== 用例 5 共用端口：同一监听上的拉取端点"
for v in --http1.1 --http2; do
  say "pull $v: $(curl -s $v -m 5 --cacert "$PKI/gateway-ca.crt" --cert "$PKI/agents/cl-0002.crt" --key "$PKI/agents/cl-0002.key" \
    --resolve hub.v03.test:20301:127.0.0.1 https://hub.v03.test:20301/agent/v1/pull)"
done
say "agent stream on the same port still up: cl-0001 -> $(probe 20321 cl-0001)"
pa_stop
