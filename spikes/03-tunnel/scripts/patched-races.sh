#!/usr/bin/env bash
# 补丁分支的可行性：把 rdpatch/wsconn.patch 打到 remotedialer v0.6.2 的一份副本上，用 replace 指向它，
# 再跑 rdrepro 的三个复现用例（-race）。输出 $V03/run/patched-races/summary.txt。
set -uo pipefail
. "$(dirname "$0")/env.sh"
out=$V03/run/patched-races
rm -rf "$out"; mkdir -p "$out/src" "$out/mod"
cp -r "$(go env GOMODCACHE)/github.com/rancher/remotedialer@v0.6.2/." "$out/src/"
chmod -R u+w "$out/src"
( cd "$out/src" && patch -p1 <"$SPIKE/rdpatch/wsconn.patch" ) >"$out/patch.log" 2>&1 || { cat "$out/patch.log"; exit 1; }
cp "$SPIKE/rdrepro/repro_test.go" "$out/mod/"
( cd "$out/mod" && go mod init spike.local/rdrepro >/dev/null 2>&1 \
    && go mod edit -require=github.com/rancher/remotedialer@v0.6.2 -replace=github.com/rancher/remotedialer="$out/src" \
    && go mod tidy >/dev/null 2>&1 )
for t in TestIssue269PingCancel TestIssue254ConnErr TestPingPongWriteDeadline; do
  ( cd "$out/mod" && V03_UPSTREAM_REPRO=1 timeout 300 go test -race -count=1 -run "^$t\$" -v . ) >"$out/$t.log" 2>&1
  echo "patched-v0.6.2 $t exit=$? races=$(grep -c 'WARNING: DATA RACE' "$out/$t.log")" | tee -a "$out/summary.txt"
done
# 同一份补丁下，跑 rdtunnel 的单元压测（包装层 + 打过补丁的库）。用 -modfile，不改提交里的 go.mod。
cp "$SPIKE/go.mod" "$out/spike.mod"; cp "$SPIKE/go.sum" "$out/spike.sum"
( cd "$SPIKE" && go mod edit -modfile="$out/spike.mod" -replace=github.com/rancher/remotedialer="$out/src" \
    && V03_STRESS_DURATION=${STRESS:-120s} V03_STRESS_CHAOS_EVERY=500ms timeout 400 \
       go test -modfile="$out/spike.mod" -race -count=1 -v ./rdtunnel/ ) >"$out/rdtunnel-stress.log" 2>&1
echo "patched-v0.6.2 rdtunnel(all tests) exit=$? races=$(grep -c 'WARNING: DATA RACE' "$out/rdtunnel-stress.log") $(grep -o 'V03_STRESS.*' "$out/rdtunnel-stress.log")" | tee -a "$out/summary.txt"
