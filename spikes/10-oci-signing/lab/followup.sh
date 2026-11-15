#!/bin/bash
# 验证 10 复核后的补充实验（复核意见 r10-01、r10-02）。在验证服务器上运行，工具与钥匙沿用 matrix.sh setup 的产物。
# 用法：WORK=~/validations/v10 followup.sh <阶段>...   阶段：up zotreval helmrepeat egress down
#   up          从空数据起 v10-zot（v2.1.23）、v10-zot21（v2.1.21）、v10-dist（3.1.2）、v10-reg2（2.8.3）等（up-registries.sh）
#   zotreval    ⑥ 续：上传公钥之前已有的签名何时重新判定。v2.1.23 与 v2.1.21 并行，各自从空仓库开始；
#               上传 pub1 后观察 15 分钟，其间给其中一个 index 补推一个 pub2（未上传）的签名，最后重启 zot 再看
#   helmrepeat  ④ 续：Helm 按指向 index 的标签拉取，同一仓库重复多次各得到哪个 chart
#   egress      ③ 的出网探测补一次可复现的版本：隔离网络与 --network none 里按域名、按 IP 各连一次，并打印路由表
#               （第一次运行里 results/egress-ip.txt 是手工命令的输出，没有进分支）
#   down        删除本项的容器与网络
# 输出写到 $OUT（默认 $WORK/out/followup），与 matrix.sh 的 out/matrix 分开。
set -uo pipefail
WORK=${WORK:-$HOME/validations/v10}
export OUT=${OUT:-$WORK/out/followup}
HERE=$(cd "$(dirname "$0")" && pwd)
# 借用 matrix.sh 的变量与函数（REG、OCISIGN、COSIGN、HELM、csign、zq、jq_、log）；source 时不带参数，免得它把本脚本的阶段当作自己的阶段
ARGS=("$@"); set --
source "$HERE/matrix.sh"
set -- "${ARGS[@]}"

up() { log "followup up"; "$HERE/up-registries.sh" | tee -a "$OUT/run.log"; }

down() {
  docker rm -f $(docker ps -aq --filter name=v10-) >/dev/null 2>&1
  docker network rm v10-net v10-offline >/dev/null 2>&1
  echo "down: $(docker ps -a --filter name=v10- -q | wc -l) containers left"
}

# 一个镜像上各个签名是否可信，按 zot 返回的顺序写成 T/F 串（“-”表示没有签名信息）
zr_q() { # <reg> <image>
  zq "$1" "{Image(image:\"$2\"){IsSigned SignatureInfo{Tool IsTrusted}}}" | python3 -c '
import sys, json
d = json.load(sys.stdin)
img = (d.get("data") or {}).get("Image") or {}
print("".join("T" if s["IsTrusted"] else "F" for s in img.get("SignatureInfo") or []) or "-")'
}

zotreval_one() { # <reg 名：zot 或 zot21>
  local r=$1 reg=${REG[$1]} f="$OUT/zotreval-$1.txt" t0 i
  local imgs="ext/widgets:0.6.0 ext/widgets:0.6.1 ext/catalog:index ext/catalog:revocations"
  : > "$f"
  echo "# $r ($(docker inspect -f '{{.Config.Image}}' v10-$r)); 每行：距上传 pub1 的秒数、事件、各镜像上签名的可信串（T 可信，F 不可信）" >> "$f"
  $OCISIGN build -reg "$reg" -prefix ext -name widgets -versions 0.6.0,0.6.1 > "$OUT/zotreval-build-$r.json" 2>&1
  for v in 0.6.0 0.6.1; do csign "$reg" ext/widgets $v pub1 "" >/dev/null; done
  for v in index revocations; do csign "$reg" ext/catalog $v pub1 "" >/dev/null; done
  snap() { local line; line="t=$(( $(date +%s) - t0 ))s $1"; for i in $imgs; do line+=" $i=$(zr_q "$reg" "$i")"; done; echo "$line" >> "$f"; }
  sleep 5
  t0=$(date +%s); snap "all-signed-with-pub1,before-upload"
  echo "t=$(( $(date +%s) - t0 ))s upload pub1: $(curl -s -o /dev/null -w '%{http_code}' --data-binary @"$WORK/keys/pub1.pub" -X POST "http://$reg/v2/_zot/ext/cosign")" >> "$f"
  t0=$(date +%s)
  sleep 30; snap "after-upload"
  sleep 30
  csign "$reg" ext/widgets 0.6.0 pub2 "" >/dev/null
  echo "t=$(( $(date +%s) - t0 ))s pushed a new pub2 signature (pub2 not uploaded) for ext/widgets:0.6.0" >> "$f"
  sleep 10; snap "after-new-signature"
  while [ $(( $(date +%s) - t0 )) -lt 900 ]; do sleep 60; snap "poll"; done
  docker restart "v10-$r" > /dev/null
  for i in $(seq 1 60); do curl -sf -o /dev/null "http://$reg/v2/" && break; sleep 1; done
  echo "t=$(( $(date +%s) - t0 ))s restarted v10-$r, /v2/ answers" >> "$f"
  for i in $(seq 1 7); do snap "after-restart"; sleep 10; done
  docker logs "v10-$r" 2>&1 | grep -iE 'signature|validity|trust' | grep -viE 'search' | tail -40 > "$OUT/zotreval-$r-log.txt"
  echo "zotreval $r: $(grep -c . "$f") lines; last: $(tail -1 "$f")" | tee -a "$OUT/run.log"
}
zotreval() {
  log "zotreval"
  zotreval_one zot & zotreval_one zot21 & wait
}

chart_name() { tar -xzOf "$1" --wildcards '*/Chart.yaml' 2>/dev/null | sed -n 's/^name: //p' | head -1; }
counts() { sed -n "s/^$1 .*name=//p" "$2" | sort | uniq -c | awk '{printf "%s×%s ", $2, $1}'; }
HELM_N=${HELM_N:-20}
helmrepeat_one() { # <标签> <reg>
  local label=$1 reg=$2 f="$OUT/helmrepeat-$1.txt" d="$OUT/helmrepeat/$1" i w rc
  rm -rf "$d"; mkdir -p "$d"; : > "$f"
  export HELM_CONFIG_HOME=$d/config HELM_DATA_HOME=$d/data
  # zot 上的 ext/widgets 由 zotreval 构建（不重复推送，免得干扰它的观察）；其余仓库在这里构建，构建是确定的
  for i in $(seq 1 60); do $OCISIGN inspect -reg "$reg" -repo ext/widgets -ref 0.6.0 >/dev/null 2>&1 && break
    [[ $label == zot* ]] || { $OCISIGN build -reg "$reg" -prefix ext -name widgets -versions 0.6.0 >/dev/null 2>&1; continue; }
    sleep 2; done
  local idx hub agent; idx=$($OCISIGN inspect -reg "$reg" -repo ext/widgets -ref 0.6.0)
  hub=$(echo "$idx" | jq_ '[m["digest"] for m in d["manifest"]["manifests"] if m["annotations"]["com.matrspace.extension.part"]=="hub-chart"][0]')
  agent=$(echo "$idx" | jq_ '[m["digest"] for m in d["manifest"]["manifests"] if m["annotations"]["com.matrspace.extension.part"]=="agent-chart"][0]')
  echo "# $label $reg index=$(echo "$idx" | jq_ 'd["descriptor"]["digest"]') hub-chart=$hub agent-chart=$agent helm=$($HELM version --short 2>/dev/null)" >> "$f"
  # 1. helm pull 按标签，每次用空的缓存目录（相当于每次在一台新机器上）
  for i in $(seq 1 "$HELM_N"); do
    w=$d/pull-tag-$i; mkdir -p "$w"
    (cd "$w" && HELM_CACHE_HOME=$w/cache $HELM pull "oci://$reg/ext/widgets" --version 0.6.0 --plain-http >/dev/null 2>>"$f"); rc=$?
    echo "pull-tag $i rc=$rc name=$(chart_name "$w/widgets-0.6.0.tgz")" >> "$f"
  done
  # 2. helm pull 按子项 digest，对照
  for c in "hub $hub" "agent $agent"; do
    set -- $c
    for i in 1 2 3 4 5; do
      w=$d/pull-$1-$i; mkdir -p "$w"
      (cd "$w" && HELM_CACHE_HOME=$w/cache $HELM pull "oci://$reg/ext/widgets@$2" --plain-http >/dev/null 2>>"$f"); rc=$?
      echo "pull-$1 $i rc=$rc name=$(chart_name "$(ls "$w"/*.tgz | head -1)")" >> "$f"
    done
  done
  # 3. helm show chart 按标签：每次空缓存；再在同一个缓存目录里连续做（show 与 install 走 DownloadToCache，会写缓存）
  for i in $(seq 1 10); do
    echo "show-fresh $i name=$(HELM_CACHE_HOME=$d/show-$i $HELM show chart "oci://$reg/ext/widgets" --version 0.6.0 --plain-http 2>>"$f" | sed -n 's/^name: //p')" >> "$f"
  done
  for i in $(seq 1 10); do
    echo "show-shared $i name=$(HELM_CACHE_HOME=$d/shared $HELM show chart "oci://$reg/ext/widgets" --version 0.6.0 --plain-http 2>>"$f" | sed -n 's/^name: //p')" >> "$f"
  done
  ls -R "$d/shared/content" >> "$f" 2>&1
  echo "helmrepeat $label: pull-tag $(counts pull-tag "$f")| pull-hub $(counts pull-hub "$f")| pull-agent $(counts pull-agent "$f")| show-fresh $(counts show-fresh "$f")| show-shared $(counts show-shared "$f")" | tee -a "$OUT/run.log"
}
helmrepeat() {
  log "helmrepeat"
  helmrepeat_one zot "${REG[zot]}"
  helmrepeat_one zot21 "${REG[zot21]}"
  helmrepeat_one dist "${REG[dist]}"
  helmrepeat_one reg2 "${REG[reg2]}"
}

egress() {
  log egress
  local f="$OUT/egress-ip.txt" net; : > "$f"
  for net in v10-offline none; do
    echo "### --network $net" >> "$f"
    docker run --rm --name v10-egress-probe --network "$net" --entrypoint sh $OFFLINE_IMG -c \
      'wget -q -T 5 -O /dev/null https://tuf-repo-cdn.sigstore.dev/ 2>&1; echo "egress-dns rc=$?"; wget -q -T 5 -O /dev/null http://223.5.5.5/ 2>&1; echo "egress-ip rc=$?"; echo "routes:"; ip route' >> "$f" 2>&1
  done
  cat "$f" | tee -a "$OUT/run.log"
}

for phase in "$@"; do
  case $phase in
    up) up;; zotreval) zotreval;; helmrepeat) helmrepeat;; egress) egress;; down) down;;
    *) echo "unknown phase $phase"; exit 2;;
  esac
done
