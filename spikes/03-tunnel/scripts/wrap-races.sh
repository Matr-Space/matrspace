#!/usr/bin/env bash
# 复核意见 r03-1：包装层规避 ping/pong 写超时竞争（rdtunnel 第二版）的回归用例，-race 下运行。
#   1. 对照：保留库的处理函数（V03_LIBRARY_HANDLERS=1），TestPingPongNoRace 应当报出竞争。
#   2. 换掉处理函数：TestPingPongNoRace、TestPingPongNoRacePeer 各 3 次（15 秒），另各 1 次 75 秒
#      （超过 PingWaitDuration 的 60 秒，核对读超时照常延长、会话不断开）。
#   3. rdtunnel 的全部用例，含 120 秒的单元压测（TestStressConcurrentDisconnect）与写超时用例。
# 输出 $V03/run/wrap-races/summary.txt 与各次的日志。
set -uo pipefail
. "$(dirname "$0")/env.sh"
out=$V03/run/wrap-races
rm -rf "$out"; mkdir -p "$out"
cd "$SPIKE"
t() { # t <名字> <环境...> -- <go test 参数...>
  local name=$1; shift
  local envs=()
  while [[ $1 != -- ]]; do envs+=("$1"); shift; done; shift
  env "${envs[@]}" timeout 900 go test -race -count=1 -v "$@" ./rdtunnel/ >"$out/$name.log" 2>&1
  local rc=$?
  echo "$name exit=$rc races=$(grep -c 'WARNING: DATA RACE' "$out/$name.log") $(grep -hoE 'streams=[0-9]+ dur=[^ ]+ read=[0-9]+ corrupt=[0-9]+ writeErrs=[0-9]+|V03_STRESS.*|write error [^:]*' "$out/$name.log" | tr '\n' ' ')" | tee -a "$out/summary.txt"
}
t control-library-handlers V03_LIBRARY_HANDLERS=1 -- -run '^TestPingPongNoRace$'
for i in 1 2 3; do
  t override-direct-$i V03_X=1 -- -run '^TestPingPongNoRace$'
  t override-peer-$i V03_X=1 -- -run '^TestPingPongNoRacePeer$'
done
t override-direct-75s V03_PINGPONG_DUR=75s -- -run '^TestPingPongNoRace$'
t override-peer-75s V03_PINGPONG_DUR=75s -- -run '^TestPingPongNoRacePeer$'
t all-120s V03_STRESS_DURATION=${STRESS:-120s} V03_STRESS_CHAOS_EVERY=500ms -- -timeout 20m
