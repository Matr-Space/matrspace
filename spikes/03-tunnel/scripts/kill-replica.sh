#!/usr/bin/env bash
# 杀掉一个随机的网关副本（kill -9），由 supervise 在 5 秒后重启。(b) 时同一个“Pod”里的 proxy-server 一起杀。
# 用法：kill-replica.sh <RUN> <a|b>；输出被杀的副本 ID。
RUN=$1; impl=$2
r=$((RANDOM % 3 + 1))
kill -9 "$(cat "$RUN/pids/gw-$r.pid")" 2>/dev/null
[[ $impl == b ]] && kill -9 "$(cat "$RUN/pids/ps-$r.pid")" 2>/dev/null
echo "gw-$r"
