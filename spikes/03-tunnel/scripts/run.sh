#!/usr/bin/env bash
# 一次完整的压测（总体设计 11.1 第 3 项；RFC 0002 §9.2 第 1–5 条）。
#
# 用法：run.sh <a|b> [full|race]
#   环境变量：N（集群数，默认 500）、DUR（主负载时长，默认 60m）、WATCH_ONLY（只有 watch 的阶段，默认 5m）、
#             BENCH_AT（主负载开始后多少秒做一次负载下的开销测量，默认 1920；0 为不做）、
#             PROF（每次快照时取网关与模拟 agent 的堆与协程剖析，默认 1）、PROF_AT（主负载开始后这些秒数
#             各取一次快照与剖析，空格分隔，默认 "900 2700"）。
#
# 拓扑（全部在本机回环上，端口都在 20300–20399）：
#   v03-lb 20300（hub 入口的替身，四层直通）→ 3 个网关副本 20301–20303
#   (a) 网关内嵌 remotedialer（第二版：只用会话层，peering 由包装层做）；peer 端口 20311–20313，
#       副本之间直接双向 TLS（第一版的回环 peer 转发 20314–20316 与共享令牌不再使用）
#   (b) 每个副本另有一个 proxy-server（agent 端口 20361–20363，frontend 20371–20373），网关在 20301–20303
#       上接住 agent 的 gRPC 流并改写标识后转给 proxy-server（(b1)）；每集群一个 proxy-agent 进程
#   网关面向用户的前端 20321–20323（h2c），管理端口 20331–20333；模拟 agent 的管理端口 20345
#   成员集群 apiserver（member.sh）127.0.0.1:20344
set -uo pipefail
. "$(dirname "$0")/env.sh"
IMPL=${1:?a or b}; MODE=${2:-full}
N=${N:-500}; DUR=${DUR:-60m}; WATCH_ONLY=${WATCH_ONLY:-5m}; BENCH_AT=${BENCH_AT:-1920}
B=$BIN; [[ $MODE == race ]] && B=$BIN/race
B=${BINDIR:-$B}   # 例如打过补丁的 -race 构建：BINDIR=$BIN/race-patched
RUN=${RUN:-$V03/run/$IMPL-$MODE-$(date +%m%d-%H%M)}
export RUN
mkdir -p "$RUN"
. "$(dirname "$0")/common.sh"
log() { echo "$(date '+%F %T') $*" | tee -a "$RUN/run.log"; }
trap 'stop_all' EXIT

if [[ $MODE == race ]]; then
  mkdir -p "$RUN/race"
  export GORACE="log_path=$RUN/race/report halt_on_error=0"
fi
[[ -f $PKI/agents/cl-0500.crt ]] || "$BIN/v03-pki" -out "$PKI" -clusters 500
kubectl --kubeconfig "$V03/member.kubeconfig" get --raw /readyz >/dev/null || { log "member apiserver not ready; run member.sh"; exit 1; }
KC=$V03/member.kubeconfig
log "run $IMPL $MODE N=$N DUR=$DUR bin=$B dir=$RUN"
cat >"$RUN/params.txt" <<P
impl=$IMPL mode=$MODE clusters=$N duration=$DUR watchOnly=$WATCH_ONLY benchAt=$BENCH_AT
remotedialer=v0.6.2 apiserver-network-proxy=v0.37.1 konnectivity-client=v0.37.1 go=$(go version)
P

supervise lb "$B/v03-lb" -listen 127.0.0.1:20300 -backends 127.0.0.1:20301,127.0.0.1:20302,127.0.0.1:20303 -admin 127.0.0.1:20397
for r in 1 2 3; do
  common=(-id gw-$r -pki "$PKI" -listen 127.0.0.1:2030$r -frontend 127.0.0.1:2032$r -admin 127.0.0.1:2033$r -direct-kubeconfig "$KC")
  if [[ $IMPL == a ]]; then
    peers=(); for o in 1 2 3; do [[ $o == "$r" ]] || peers+=("gw-$o=127.0.0.1:2031$o"); done
    supervise gw-$r "$B/v03-gateway" -impl a "${common[@]}" -peer-listen 127.0.0.1:2031$r \
      -peers "$(IFS=,; echo "${peers[*]}")"
  else
    supervise ps-$r "$B/proxy-server" --mode=grpc --server-id=ps-$r --server-count=3 \
      --server-port=2037$r --server-bind-address=127.0.0.1 \
      --server-cert="$PKI/proxy-server.crt" --server-key="$PKI/proxy-server.key" --server-ca-cert="$PKI/gateway-ca.crt" \
      --agent-port=2036$r --agent-bind-address=127.0.0.1 \
      --cluster-cert="$PKI/proxy-server.crt" --cluster-key="$PKI/proxy-server.key" --cluster-ca-cert="$PKI/gateway-ca.crt" \
      --admin-port=2038$r --admin-bind-address=127.0.0.1 --health-port=2039$r --health-bind-address=127.0.0.1 \
      --proxy-strategies=destHost --uds-name= -v=0
    supervise gw-$r "$B/v03-gateway" -impl b "${common[@]}" \
      -proxy-servers 127.0.0.1:20371,127.0.0.1:20372,127.0.0.1:20373 \
      -proxy-server-agent-ports 127.0.0.1:20361,127.0.0.1:20362,127.0.0.1:20363 -agent-port 20350
  fi
done
sleep 5
setsid bash "$(dirname "$0")/sample.sh" "$RUN" >/dev/null 2>&1 &
echo $! >"$RUN/pids/sampler.sup"
for r in 1 2 3; do jget http://127.0.0.1:2033$r/debug/stats >"$RUN/gw-$r-0sessions.json"; done
[[ $IMPL == b ]] && for r in 1 2 3; do grep VmRSS "/proc/$(cat "$RUN/pids/ps-$r.pid")/status" >"$RUN/ps-$r-0agents.txt"; done

# agent 一侧
if [[ $IMPL == a ]]; then
  supervise agents "$B/v03-agents" -impl a -from 1 -to "$N" -entry 127.0.0.1:20300 -pki "$PKI" \
    -admin 127.0.0.1:20345 -kubeconfig "$KC" -k8s-clusters 10 -ramp 60s -events "$RUN/agent-events.log"
else
  supervise agents "$B/v03-agents" -impl b -from 1 -to "$N" -pki "$PKI" -admin 127.0.0.1:20345 \
    -kubeconfig "$KC" -k8s-clusters 10 -port 20350
  { echo "127.0.0.1 localhost"; for i in $(seq 1 "$N"); do printf '127.3.%d.%d cl-%04d\n' $((i / 100)) $((i % 100 + 1)) "$i"; done; } >"$RUN/hosts"
  sleep 2
  sudo unshare -m --propagation private bash -c \
    "mount --bind '$RUN/hosts' /etc/hosts && exec setpriv --reuid=$(id -u) --regid=$(id -g) --init-groups bash '$(dirname "$(readlink -f "$0")")/proxy-agents.sh' '$RUN' '$N' '$B' '$PKI' 60" \
    >>"$RUN/logs/proxy-agents-launcher.log" 2>&1 &
  echo $! >"$RUN/pids/proxy-agents.sup"
fi

# 等全部集群经隧道可达：经三个前端逐个探测 /healthz
log "waiting for $N clusters"
t0=$(date +%s)
while :; do
  bad=0
  for i in $(seq 1 "$N"); do
    id=$(printf 'cl-%04d' "$i"); r=$((i % 3 + 1))
    c=$(curl -s -m 3 -o /dev/null -w '%{http_code}' "http://127.0.0.1:2032$r/clusters/$id/healthz")
    [[ $c == 200 ]] || bad=$((bad + 1))
  done
  [[ $bad == 0 ]] && break
  if (( $(date +%s) - t0 > 600 )); then log "timeout: $bad clusters unreachable"; break; fi
  sleep 5
done
log "all reachable after $(( $(date +%s) - t0 ))s; settling 60s"
sleep 60

snapshot() { # snapshot <标签>
  local tag=$1
  for r in 1 2 3; do jget http://127.0.0.1:2033$r/debug/stats >"$RUN/gw-$r-$tag.json"; done
  jget http://127.0.0.1:20345/debug/stats >"$RUN/agents-$tag.json"
  ps -o pid,rss,etimes,time,args -u "$(id -u)" | grep -E "v03-|proxy-" | grep -v grep | cut -c1-200 >"$RUN/ps-$tag.txt"
  if [[ ${PROF:-1} == 1 ]]; then # 复核意见 r03-2：把每会话内存拆成隧道库与原型网关两部分（scripts/memsplit.py）
    mkdir -p "$RUN/prof"
    for r in 1 2 3; do
      curl -s -m 60 -o "$RUN/prof/gw-$r-$tag.heap" "http://127.0.0.1:2033$r/debug/pprof/heap"
      curl -s -m 60 -o "$RUN/prof/gw-$r-$tag.goroutine" "http://127.0.0.1:2033$r/debug/pprof/goroutine"
      jget http://127.0.0.1:2033$r/debug/stats >"$RUN/prof/gw-$r-$tag.stats.json"
    done
    curl -s -m 60 -o "$RUN/prof/agents-$tag.heap" "http://127.0.0.1:20345/debug/pprof/heap"
  fi
}
bench() { # bench <标签> <target>
  local q="rps=100&dur=${BENCH_DUR:-60s}&target=$2&paths=/api/v1/namespaces/default/configmaps,/api/v1/namespaces/default/configmaps/cm-1,/api/v1/namespaces/kube-system/serviceaccounts,/version"
  q="$q&clusters=$(seq -f 'cl-%04g' 1 10 | paste -sd,)"
  curl -s -m 120 "http://127.0.0.1:20331/debug/bench?$q" >"$RUN/bench-$1-$2.json"
  log "bench $1 $2: $(cat "$RUN/bench-$1-$2.json")"
}
snapshot idle
bench idle direct; bench idle tunnel; bench idle tunnel-plain; bench idle2 direct
snapshot idle-after-bench
# DUR=0：只做开销测量。BENCH_REPEAT 组“直连、隧道”交替各测一次，用来看基线本身的波动。
if [[ $DUR == 0 ]]; then
  for k in $(seq 1 "${BENCH_REPEAT:-3}"); do bench rep$k direct; bench rep$k tunnel; done
  snapshot end
  log "done"
  exit 0
fi

LOADARGS=(-frontends 127.0.0.1:20321,127.0.0.1:20322,127.0.0.1:20323 -admins 127.0.0.1:20331,127.0.0.1:20332,127.0.0.1:20333
  -agent-admins 127.0.0.1:20345 -clusters "$N")
if [[ $WATCH_ONLY != 0 ]]; then
  log "watch-only phase $WATCH_ONLY"
  "$B/v03-load" "${LOADARGS[@]}" -interactive 0 -watches 10 -duration "$WATCH_ONLY" -chaos-pct 0 -out "$RUN/load-watchonly" >"$RUN/logs/load-watchonly.log" 2>&1
  snapshot watchonly
fi

cat >"$RUN/kill.sh" <<K
#!/usr/bin/env bash
exec bash '$(dirname "$(readlink -f "$0")")/kill-replica.sh' '$RUN' '$IMPL'
K
chmod +x "$RUN/kill.sh"
dur_s=$(python3 -I -c "import re,sys; m=re.fullmatch(r'(\d+)([smh]?)', sys.argv[1]); print(int(m.group(1))*{'':1,'s':1,'m':60,'h':3600}[m.group(2)])" "$DUR")
if [[ ${PROF:-1} == 1 ]]; then
  for at in ${PROF_AT:-900 2700}; do
    (( at < dur_s )) || continue
    ( sleep "$at"; snapshot "t$at" ) &
    echo $! >"$RUN/pids/prof-$at.sup"   # stop_all 收尾时杀掉，避免落到下一次运行上
  done
fi
bpid=
if [[ $BENCH_AT != 0 ]]; then
  ( sleep "$BENCH_AT"; snapshot load; bench load direct; bench load tunnel; bench load tunnel-plain; bench load2 direct; snapshot load-after-bench ) &
  bpid=$!
fi
log "main load $DUR"
"$B/v03-load" "${LOADARGS[@]}" -interactive 20 -watches 10 -duration "$DUR" -chaos-pct 10 -chaos-every 1m \
  -kill-every 10m -kill-cmd "$RUN/kill.sh" -out "$RUN/load" >"$RUN/logs/load.log" 2>&1
[[ -n $bpid ]] && wait "$bpid"
log "load finished; settling 60s"
sleep 60
snapshot end
grep -c "exited" "$RUN/logs/supervisor.log" | xargs -I{} log "supervisor exits: {}"
grep exited "$RUN/logs/supervisor.log" | awk '{print $2, $NF}' | sort | uniq -c >"$RUN/exits.txt"
log "done"
