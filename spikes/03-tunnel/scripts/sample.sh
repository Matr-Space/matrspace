#!/usr/bin/env bash
# 每 15 秒记录一次各进程的 RSS（KiB）与累计 CPU 时间（秒），以及 proxy-agent 的汇总与系统负载。
# 输出 $RUN/samples.tsv：时间戳 名字 pid RSS_KiB CPU秒
RUN=$1
HZ=$(getconf CLK_TCK)
out=$RUN/samples.tsv
while [[ ! -f $RUN/stop ]]; do
  ts=$(date +%s)
  for f in "$RUN"/pids/*.pid; do
    [[ -f $f ]] || continue
    n=$(basename "$f" .pid); p=$(cat "$f")
    [[ -r /proc/$p/status ]] || continue
    rss=$(awk '/^VmRSS:/{print $2}' /proc/$p/status)
    cpu=$(awk -v hz="$HZ" '{print ($14+$15)/hz}' /proc/$p/stat 2>/dev/null)
    echo -e "$ts\t$n\t$p\t$rss\t$cpu" >>"$out"
  done
  # proxy-agent：个数、RSS 合计/最大/中位、CPU 合计
  pids=$(pgrep -u "$(id -u)" -f "proxy-agent --agent-id")
  if [[ -n $pids ]]; then
    for p in $pids; do
      echo "$(awk '/^VmRSS:/{print $2}' /proc/$p/status 2>/dev/null) $(awk -v hz="$HZ" '{print ($14+$15)/hz}' /proc/$p/stat 2>/dev/null)"
    done | sort -n | awk -v ts="$ts" '$1!=""{r[NR]=$1; s+=$1; c+=$2; n=NR} END{printf "%s\tproxy-agents\tn=%d\t%d\tcpu=%.1f\tmax=%d\tmedian=%d\n", ts, n, s, c, r[n], r[int((n+1)/2)]}' >>"$out"
  fi
  echo -e "$ts\tloadavg\t-\t$(cut -d' ' -f1-3 /proc/loadavg | tr ' ' ',')\t-" >>"$out"
  sleep 15
done
