# 运行期的公共函数。先 source env.sh，并设好 RUN（本次运行的输出目录）。
: "${RUN:?RUN must be set}"
mkdir -p "$RUN/logs" "$RUN/pids"

# supervise <名字> <命令...>：像 kubelet 一样在进程退出后 5 秒重启它，退出码记进 logs/supervisor.log。
# 被 kill-replica.sh 杀掉的退出码是 137；其他非零退出码算“崩溃”。
supervise() {
  local name=$1; shift
  (
    while [[ ! -f $RUN/stop ]]; do
      "$@" >>"$RUN/logs/$name.log" 2>&1 &
      local child=$!
      echo "$child" >"$RUN/pids/$name.pid"
      echo "$(date +%s.%N) $name started pid=$child" >>"$RUN/logs/supervisor.log"
      wait "$child"; local rc=$?
      echo "$(date +%s.%N) $name exited pid=$child rc=$rc" >>"$RUN/logs/supervisor.log"
      [[ -f $RUN/stop ]] && break
      sleep "${RESTART_DELAY:-5}"
    done
  ) &
  echo $! >"$RUN/pids/$name.sup"
}

stop_all() {
  touch "$RUN/stop"
  for f in "$RUN"/pids/*.pid; do [[ -f $f ]] && kill "$(cat "$f")" 2>/dev/null; done
  pkill -u "$(id -u)" -f "proxy-agent --agent-id" 2>/dev/null || true
  sleep 3
  for f in "$RUN"/pids/*.pid "$RUN"/pids/*.sup; do [[ -f $f ]] && kill -9 "$(cat "$f")" 2>/dev/null; done
  pkill -9 -u "$(id -u)" -f "proxy-agent --agent-id" 2>/dev/null || true
  true
}

jget() { curl -s -m 10 "$@"; }
