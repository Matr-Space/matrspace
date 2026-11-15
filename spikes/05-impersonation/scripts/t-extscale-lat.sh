#!/usr/bin/env bash
# RFC 0003 §8.7 第 2 条的延迟部分，交错测：两个 agent 同时在跑（基线只有 2 个身份，候选 A 有 42 个），
# 每轮先对基线打 60 秒、再对候选 A 打 60 秒，共 ROUNDS 轮；样本在 agent 里跨轮累计，最后各取一次统计。
# 先跑过 t-extscale.sh（身份与 agent-ext.kubeconfig 已建好）。
#   [EXT_CLUSTER=v05-m1] [ROUNDS=5] [USERS=500] t-extscale-lat.sh
# USERS 是负载里的用户数。RFC 0003 §8.7 没有写这个数，500 是本项自定的；它决定基线命中 10 秒缓存的比例
# （复核意见 r05-3），所以作为参数单列。
source "$(dirname "$0")/env.sh"
source "$RUN/cluster-ids.env"
ROUNDS="${ROUNDS:-5}"
AGENT_KC="${AGENT_KC:-$KUBE/agent-ext.kubeconfig}"   # agent 用的 kubeconfig（ext-agent 身份）
TAG="${TAG:-}"
USERS="${USERS:-500}"
ids() {
  local s="console=imp-console,mcp=imp-mcp" e
  for ((e=0; e<$1; e++)); do s="$s,$(printf 'ext:ext%02d:console=imp-ext%02d-console,ext:ext%02d:mcp=imp-ext%02d-mcp' $e $e $e $e)"; done
  echo "$s"
}
start() { # <名字> <端口> <扩展数>
  if [ -f "$RUN/$1.pid" ]; then kill "$(cat "$RUN/$1.pid")" 2>/dev/null || true; fi; sleep 1
  nohup "$BIN" agent -cluster-id "$ID_M1" -pki "$RUN/pki" -inner-listen "127.0.0.1:$2" -kubeconfig "$AGENT_KC" \
    -namespace matr-scale -identities "$(ids "$3")" -mode constrained -path member > "$RUN/$1.log" 2>&1 &
  echo $! > "$RUN/$1.pid"
}
stats() { curl -s --noproxy "*" --cacert "$RUN/pki/ca.crt" --cert "$RUN/pki/tunnel-client.crt" --key "$RUN/pki/tunnel-client.key" \
  --resolve "$ID_M1.agent.matr.invalid:$1:127.0.0.1" "https://$ID_M1.agent.matr.invalid:$1/debug/stats${2:-}"; }
start agent-base 20515 0
start agent-a 20516 20
sleep 8
stats 20515 "?reset=1" >/dev/null; stats 20516 "?reset=1" >/dev/null
for ((r=1; r<=ROUNDS; r++)); do
  echo "第 $r/$ROUNDS 轮"
  "$BIN" extscale -pki "$RUN/pki" -cluster-id "$ID_M1" -agent 127.0.0.1:20515 -qps 50 -duration 60s -groups 64 -list 1000 -users "$USERS" \
    -extensions 20 -callback-share 0 -reset=false -seed "$r" -out "$RUN/extlat-base-$r.json" >/dev/null
  "$BIN" extscale -pki "$RUN/pki" -cluster-id "$ID_M1" -agent 127.0.0.1:20516 -qps 50 -duration 60s -groups 64 -list 1000 -users "$USERS" \
    -extensions 20 -callback-share 0.5 -reset=false -seed "$r" -out "$RUN/extlat-a-$r.json" >/dev/null
done
stats 20515 > "$OUT/extlat-base$TAG.json"
stats 20516 > "$OUT/extlat-a$TAG.json"
kill "$(cat "$RUN/agent-base.pid")" "$(cat "$RUN/agent-a.pid")" 2>/dev/null
python3 - "$OUT/extlat-base$TAG.json" "$OUT/extlat-a$TAG.json" <<'PY'
import json, sys
b = json.load(open(sys.argv[1])); a = json.load(open(sys.argv[2]))
def row(name, s): print(f"{name:28s} n={s['count']:6d} p50={s['p50_ms']:8.2f} p90={s['p90_ms']:8.2f} p99={s['p99_ms']:8.2f} mean={s['mean_ms']:8.2f}")
row("基线 直接请求", b["latency"]["all:direct"])
row("候选 A 直接请求", a["latency"]["all:direct"])
row("候选 A 回调请求", a["latency"]["all:callback"])
print("回调 P99 − 基线 P99 =", round(a["latency"]["all:callback"]["p99_ms"] - b["latency"]["all:direct"]["p99_ms"], 2), "ms")
print("RSS（MiB）基线", round(b["rssMiB"], 1), "候选 A", round(a["rssMiB"], 1), "差", round(a["rssMiB"] - b["rssMiB"], 1))
PY
