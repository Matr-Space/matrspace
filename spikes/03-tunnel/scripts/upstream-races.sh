#!/usr/bin/env bash
# 在只含上游库的临时 module 里，对 remotedialer v0.6.1 与 v0.6.2 各跑一遍 rdrepro 的三个复现用例（-race）。
# 输出：$V03/run/upstream-races/<版本>/<用例>.log 与 summary.txt。
set -uo pipefail
. "$(dirname "$0")/env.sh"
out=$V03/run/upstream-races
rm -rf "$out"; mkdir -p "$out"
for ver in v0.6.1 v0.6.2; do
  d=$out/$ver; mkdir -p "$d/mod"
  cp "$SPIKE/rdrepro/repro_test.go" "$d/mod/"
  ( cd "$d/mod" && go mod init spike.local/rdrepro >/dev/null 2>&1 \
      && go get github.com/rancher/remotedialer@$ver >/dev/null 2>&1 && go mod tidy >/dev/null 2>&1 )
  for t in TestIssue269PingCancel TestIssue254ConnErr TestPingPongWriteDeadline; do
    ( cd "$d/mod" && V03_UPSTREAM_REPRO=1 timeout 300 go test -race -count=1 -run "^$t\$" -v . ) >"$d/$t.log" 2>&1
    rc=$?
    races=$(grep -c "WARNING: DATA RACE" "$d/$t.log")
    # 每个竞争报告的第一帧（读或写所在的函数），去重
    sites=$(grep -A2 -E "^(Read|Write|Previous read|Previous write) at" "$d/$t.log" | grep -oE "remotedialer\.[^ ]+\(\)|websocket\.[^ ]+\(\)" | sort | uniq -c | tr '\n' ';')
    echo "$ver $t exit=$rc races=$races sites=$sites" | tee -a "$out/summary.txt"
  done
done
