#!/bin/bash
# 验证 10 的矩阵（RFC 0003 §17）：仓库 × 镜像方式，每格六项，另测代码签名用途与证书身份。
# 在验证服务器上运行；仓库由 up-registries.sh、harbor.sh、up-sync.sh 起好。
# 用法：WORK=~/validations/v10 matrix.sh <阶段>...   阶段：setup publish direct offsign mirror sync harbor eku attest zottrust zottrust2 helm offline
# 每个阶段的原始输出写到 $OUT 下的 JSON / 日志，summarize.py 汇总成表。
set -uo pipefail
WORK=${WORK:-$HOME/validations/v10}
OUT=${OUT:-$WORK/out/matrix}
BIN=$WORK/bin
OCISIGN=$BIN/ocisign
COSIGN=$BIN/cosign
HELM=$WORK/helm432/helm
GW=$(docker network inspect bridge -f '{{range .IPAM.Config}}{{.Gateway}}{{end}}')
HARBOR=$GW:21080
HPASS=$(cat "$WORK/harbor-admin-password" 2>/dev/null || true)
export OCISIGN_USER=admin OCISIGN_PASSWORD=$HPASS     # 只对 Harbor 的地址生效（按 host:port 匹配）
export COSIGN_PASSWORD=spike-test                     # 测试用私钥的口令
export COSIGN_HOME=$WORK/cosign-home TUF_ROOT=$WORK/cosign-home/tuf
mkdir -p "$OUT" "$COSIGN_HOME"
cd "$WORK"

declare -A REG=([zot]=127.0.0.1:21000 [zot2]=127.0.0.1:21006 [zot21]=127.0.0.1:21001 [dist]=127.0.0.1:21003
                [reg2]=127.0.0.1:21004 [harbor]=$HARBOR [zotsync]=127.0.0.1:21002 [zotsync21]=127.0.0.1:21005)
# 隔离网络里看到的地址（Harbor 仍用宿主机地址，由 OCISIGN_DIAL_MAP 改拨到入口容器）
declare -A IREG=([zot]=v10-zot:5000 [zot2]=v10-zot2:5000 [zot21]=v10-zot21:5000 [dist]=v10-dist:5000
                 [reg2]=v10-reg2:5000 [harbor]=$HARBOR [zotsync]=v10-zotsync:5000 [zotsync21]=v10-zotsync21:5000)
DIALMAP="$HARBOR=v10-harbor-nginx:8080"

log() { echo "== $*" | tee -a "$OUT/run.log"; }
jq_() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }

# dgof <reg> <repo> <tag>：标签指向的 digest
dgof() { $OCISIGN inspect -reg "$1" -repo "$2" -ref "$3" | jq_ 'd["descriptor"]["digest"]'; }

# csign <reg> <repo> <tag> <钥匙名> [证书名] [额外参数...]：用 cosign v3.1.4 命令行签顶层 digest，不上传透明日志
csign() {
  local reg=$1 repo=$2 tag=$3 key=$4 cert=${5:-}; shift 5 2>/dev/null || shift $#
  local dg; dg=$(dgof "$reg" "$repo" "$tag") || return 1
  local extra=()
  [ -n "$cert" ] && extra+=(--certificate "$WORK/pki/leaf-$cert.pem")
  [ "$reg" = "$HARBOR" ] && extra+=(--registry-username admin --registry-password "$HPASS")
  $COSIGN sign -y --key "$WORK/keys/$key.key" "${extra[@]}" "$@" \
    --signing-config "$WORK/keys/signing-config-offline.json" \
    --allow-http-registry --allow-insecure-registry "$reg/$repo@$dg" >>"$OUT/cosign.log" 2>&1
  local rc=$?
  echo "cosign sign $reg/$repo:$tag ($dg) key=$key cert=$cert rc=$rc" | tee -a "$OUT/cosign.log"
  return $rc
}

# 发布者的一次发布：构建两个版本与目录制品，公钥签全部顶层，私有 CA 证书再签 0.6.1
publish_to() { # <reg> <prefix> <tag>
  local reg=$1 p=$2 t=$3
  $OCISIGN build -reg "$reg" -prefix "$p" -name widgets -versions 0.6.0,0.6.1 > "$OUT/build-$t.json" 2>"$OUT/build-$t.err" || { echo "build $t failed"; cat "$OUT/build-$t.err"; return 1; }
  for v in 0.6.0 0.6.1; do csign "$reg" "$p/widgets" "$v" pub1 ""; done
  csign "$reg" "$p/widgets" 0.6.1 leaf-codesign codesign
  for v in index revocations; do csign "$reg" "$p/catalog" "$v" pub1 ""; done
}

setup() {
  log setup
  mkdir -p keys pki trust
  [ -f pki/root.pem ] || $OCISIGN pki -out pki
  for k in pub1 pub2; do [ -f keys/$k.key ] || (cd keys && $COSIGN generate-key-pair --output-key-prefix $k >/dev/null 2>&1); done
  for l in codesign serverauth noeku anyeku other expired dnsonly rogue; do
    [ -f keys/leaf-$l.key ] || $COSIGN import-key-pair -y --key pki/leaf-$l.key --output-key-prefix keys/leaf-$l >/dev/null 2>&1
  done
  [ -f keys/signing-config-offline.json ] || $COSIGN signing-config create --out keys/signing-config-offline.json
  printf 'keys:\n- pem: keys/pub1.pub\n' > trust/key-pub1.yaml
  printf 'keys:\n- pem: keys/pub2.pub\n' > trust/key-pub2.yaml
  printf 'keys:\n- pem: keys/pub2.pub\n- pem: keys/pub1.pub\n' > trust/key-pub2-pub1.yaml
  printf 'keys:\n- pem: keys/pub1.pub\n  notAfter: "2026-11-01T00:00:00Z"\n' > trust/key-pub1-expired.yaml
  printf 'keys:\n- pem: keys/pub1.pub\n  notBefore: "2026-01-01T00:00:00Z"\n  notAfter: "2027-11-01T00:00:00Z"\n' > trust/key-pub1-window.yaml
  printf 'certificateAuthorities:\n- root: pki/root.pem\n  intermediates: [pki/intermediate.pem]\nidentities:\n- san: release@acme.example\n' > trust/ca.yaml
  printf 'certificateAuthorities:\n- root: pki/root.pem\nidentities:\n- san: release@acme.example\n' > trust/ca-noint.yaml
  printf 'certificateAuthorities:\n- root: pki/root.pem\n  intermediates: [pki/intermediate.pem]\nidentities:\n- sanRegExp: ".*@acme\\\\.example|release\\\\.acme\\\\.example"\n' > trust/ca-sanre.yaml
  printf 'certificateAuthorities:\n- root: pki/root.pem\n  intermediates: [pki/intermediate.pem]\nidentities:\n- subjectRegExp: "CN=acme codesign,O=Acme Spike"\n' > trust/ca-subject.yaml
  printf 'certificateAuthorities:\n- root: pki/root.pem\n  intermediates: [pki/intermediate.pem]\nidentities:\n- san: someone-else@acme.example\n' > trust/ca-wrongid.yaml
  ls keys pki trust >> "$OUT/run.log"
}

# 源仓库里的“已发布”扩展：ext/widgets（0.6.0、0.6.1）与 ext/catalog（index、revocations）
publish() { log publish; publish_to "${REG[zot]}" ext src; }

# ①：每种仓库直接推送、签名、读回（不经镜像）
direct() {
  for r in zot zot21 dist reg2 harbor; do
    local reg=${REG[$r]}
    log "direct $r ($reg)"
    publish_to "$reg" direct "direct-$r" || continue
    for t in 0.6.0 0.6.1; do $OCISIGN inspect -reg "$reg" -repo direct/widgets -ref $t > "$OUT/direct-$r-inspect-$t.json"; done
    for t in index revocations; do $OCISIGN inspect -reg "$reg" -repo direct/catalog -ref $t > "$OUT/direct-$r-inspect-cat-$t.json"; done
    $OCISIGN verify -reg "$reg" -repo direct/widgets -ref 0.6.0 -trust trust/key-pub1.yaml > "$OUT/direct-$r-verify-key.json"
    $OCISIGN verify -reg "$reg" -repo direct/widgets -ref 0.6.1 -trust trust/ca.yaml > "$OUT/direct-$r-verify-ca.json"
    $OCISIGN verify -reg "$reg" -repo direct/catalog -ref index -trust trust/key-pub1.yaml > "$OUT/direct-$r-verify-cat.json"
    $OCISIGN tagspage -reg "$reg" -repo direct/widgets -n 1 > "$OUT/direct-$r-tagspage.json" 2>&1
    $OCISIGN tags -reg "$reg" -repo direct/widgets > "$OUT/direct-$r-tags.json" 2>&1
  done
}

# 镜像方式之一：`matrctl ext mirror` 的最小形态（ocisign mirror）
mirror1() { # <名字> <源 reg 或 layout:目录> <目标 reg 或 layout:目录> <源前缀> <目标前缀>
  local name=$1 s=$2 d=$3 sp=$4 dp=$5 sa da
  if [[ $s == layout:* ]]; then sa=(-src-layout "${s#layout:}"); else sa=(-src-reg "$s"); fi
  if [[ $d == layout:* ]]; then da=(-dst-layout "${d#layout:}"); else da=(-dst-reg "$d"); fi
  log "mirror $name"
  $OCISIGN mirror "${sa[@]}" "${da[@]}" -repos "$sp/widgets=$dp/widgets,$sp/catalog=$dp/catalog" > "$OUT/mirror-$name.json" 2> "$OUT/mirror-$name.log"
  echo "rc=$?" >> "$OUT/mirror-$name.log"
  $OCISIGN compare "${sa[@]}" "${da[@]}" -repos "$sp/widgets=$dp/widgets,$sp/catalog=$dp/catalog" > "$OUT/compare-mirror-$name.json" 2>&1
  echo "compare $name allOK=$(jq_ 'd.get("allOK")' < "$OUT/compare-mirror-$name.json" 2>/dev/null)" | tee -a "$OUT/run.log"
}

mirror() {
  rm -rf "$WORK/layout"; mkdir -p "$WORK/layout"
  mirror1 zot-zot2   "${REG[zot]}" "${REG[zot2]}"  ext ext
  mirror1 zot-zot21  "${REG[zot]}" "${REG[zot21]}" ext ext
  mirror1 zot-dist   "${REG[zot]}" "${REG[dist]}"  ext ext
  mirror1 zot-reg2   "${REG[zot]}" "${REG[reg2]}"  ext ext
  mirror1 zot-harbor "${REG[zot]}" "${REG[harbor]}" ext ext
  mirror1 zot-layout "${REG[zot]}" "layout:$WORK/layout" ext ext
  # 离线包的回程与链式：回退标签的源 → 有 API 的目标；layout → 只有回退标签的目标
  mirror1 dist-zot21   "${REG[dist]}" "${REG[zot21]}" ext fromdist
  mirror1 layout-reg2  "layout:$WORK/layout" "${REG[reg2]}" ext fromlayout
  mirror1 harbor-dist  "${REG[harbor]}" "${REG[dist]}" ext fromharbor
}

# 镜像方式之二：zot 自带同步（v10-zotsync = v2.1.23，v10-zotsync21 = v2.1.21）
sync() {
  log "sync: start zot sync instances"
  "$WORK/src/spike/lab/up-sync.sh" | tee -a "$OUT/run.log"
  local start=$(date +%s) done=0
  while [ $(( $(date +%s) - start )) -lt 420 ]; do
    done=1
    for r in zotsync zotsync21; do
      for repo in ext/widgets ext/catalog fromdist/ext/widgets fromdist/ext/catalog; do
        $OCISIGN tags -reg "${REG[$r]}" -repo $repo 2>/dev/null | grep -q '"0.6.1"\|"revocations"' || done=0
      done
    done
    [ $done = 1 ] && break
    sleep 15
  done
  echo "sync tags present after $(( $(date +%s) - start ))s (all=$done)" | tee -a "$OUT/run.log"
  sleep 90   # 再等三个同步周期，给 referrer 留时间
  for r in zotsync zotsync21; do
    $OCISIGN compare -src-reg "${REG[zot]}" -dst-reg "${REG[$r]}" -repos "ext/widgets=ext/widgets,ext/catalog=ext/catalog" > "$OUT/compare-sync-zot-$r.json" 2>&1
    $OCISIGN compare -src-reg "${REG[dist]}" -dst-reg "${REG[$r]}" -repos "ext/widgets=fromdist/ext/widgets,ext/catalog=fromdist/ext/catalog" > "$OUT/compare-sync-dist-$r.json" 2>&1
    for f in zot dist; do echo "compare sync-$f-$r allOK=$(jq_ 'd.get("allOK")' < "$OUT/compare-sync-$f-$r.json" 2>/dev/null)" | tee -a "$OUT/run.log"; done
    docker logs "v10-$r" > "$OUT/sync-$r.log" 2>&1
  done
}

# 镜像方式之三：Harbor 自带复制（拉取：zot → Harbor；推送：Harbor → distribution、zot）
hapi() { curl -s -u "admin:$HPASS" -H 'Content-Type: application/json' "$@"; }
harbor_repl() {
  log "harbor replication"
  local H=http://$HARBOR/api/v2.0
  for spec in "src-zot http://v10-zot:5000" "dst-dist http://v10-dist:5000" "dst-zot21 http://v10-zot21:5000"; do
    set -- $spec
    hapi -X POST "$H/registries" -d "{\"name\":\"$1\",\"type\":\"docker-registry\",\"url\":\"$2\",\"insecure\":true}" -o /dev/null -w "registry $1: %{http_code}\n"
  done
  rid() { hapi "$H/registries?q=name%3D$1" | jq_ 'd[0]["id"]'; }
  local zsrc ddist dzot; zsrc=$(rid src-zot); ddist=$(rid dst-dist); dzot=$(rid dst-zot21)
  # 拉取：ext/** → repl/**；推送：Harbor 的 ext/** → fromharborrepl/**
  hapi -X POST "$H/replication/policies" -d "{\"name\":\"pull-zot\",\"src_registry\":{\"id\":$zsrc},\"dest_namespace\":\"repl\",\"dest_namespace_replace_count\":1,\"filters\":[{\"type\":\"name\",\"value\":\"ext/**\"}],\"trigger\":{\"type\":\"manual\"},\"enabled\":true,\"override\":true,\"speed\":-1}" -o /dev/null -w "policy pull-zot: %{http_code}\n"
  hapi -X POST "$H/replication/policies" -d "{\"name\":\"push-dist\",\"dest_registry\":{\"id\":$ddist},\"dest_namespace\":\"fromharborrepl\",\"dest_namespace_replace_count\":1,\"filters\":[{\"type\":\"name\",\"value\":\"ext/**\"}],\"trigger\":{\"type\":\"manual\"},\"enabled\":true,\"override\":true,\"speed\":-1}" -o /dev/null -w "policy push-dist: %{http_code}\n"
  hapi -X POST "$H/replication/policies" -d "{\"name\":\"push-zot21\",\"dest_registry\":{\"id\":$dzot},\"dest_namespace\":\"fromharborrepl\",\"dest_namespace_replace_count\":1,\"filters\":[{\"type\":\"name\",\"value\":\"ext/**\"}],\"trigger\":{\"type\":\"manual\"},\"enabled\":true,\"override\":true,\"speed\":-1}" -o /dev/null -w "policy push-zot21: %{http_code}\n"
  for pol in pull-zot push-dist push-zot21; do
    local pid; pid=$(hapi "$H/replication/policies?name=$pol" | jq_ '[p["id"] for p in d if p["name"]=="'$pol'"][0]')
    hapi -X POST "$H/replication/executions" -d "{\"policy_id\":$pid}" -o /dev/null -w "execute $pol: %{http_code}\n"
    local eid st
    for i in $(seq 1 60); do
      sleep 5
      eid=$(hapi "$H/replication/executions?policy_id=$pid" | jq_ 'd[0]["id"]')
      st=$(hapi "$H/replication/executions/$eid" | jq_ 'd["status"]')
      [ "$st" = InProgress ] || break
    done
    hapi "$H/replication/executions/$eid" > "$OUT/harbor-exec-$pol.json"
    hapi "$H/replication/executions/$eid/tasks?page_size=100" > "$OUT/harbor-tasks-$pol.json"
    for tid in $(jq_ '" ".join(str(t["id"]) for t in d)' < "$OUT/harbor-tasks-$pol.json"); do
      echo "--- task $tid" >> "$OUT/harbor-tasklogs-$pol.log"
      hapi "$H/replication/executions/$eid/tasks/$tid/log" >> "$OUT/harbor-tasklogs-$pol.log"
    done
    echo "harbor $pol: $st" | tee -a "$OUT/run.log"
  done
  $OCISIGN compare -src-reg "${REG[zot]}" -dst-reg "$HARBOR" -repos "ext/widgets=repl/widgets,ext/catalog=repl/catalog" > "$OUT/compare-harbor-pull.json" 2>&1
  $OCISIGN compare -src-reg "$HARBOR" -dst-reg "${REG[dist]}" -repos "ext/widgets=fromharborrepl/widgets,ext/catalog=fromharborrepl/catalog" > "$OUT/compare-harbor-push-dist.json" 2>&1
  $OCISIGN compare -src-reg "$HARBOR" -dst-reg "${REG[zot21]}" -repos "ext/widgets=fromharborrepl/widgets,ext/catalog=fromharborrepl/catalog" > "$OUT/compare-harbor-push-zot21.json" 2>&1
  for f in pull push-dist push-zot21; do echo "compare harbor-$f allOK=$(jq_ 'd.get("allOK")' < "$OUT/compare-harbor-$f.json" 2>/dev/null)" | tee -a "$OUT/run.log"; done
}

# ③：断网验签。验签进程跑在只接隔离网络（--internal）的容器里；layout 用 --network none
OFFLINE_IMG=registry:3.1.2   # 只借它的 busybox 跑静态链接的 ocisign
offline_run() { # <网络> <名字> <ocisign 参数...>
  local net=$1 name=$2; shift 2
  docker run --rm --name "v10-verify-$name" --network "$net" --entrypoint /w/bin/ocisign-run \
    -e OCISIGN_DIAL_MAP="$DIALMAP" -e OCISIGN_USER=admin -e OCISIGN_PASSWORD="$HPASS" \
    -v "$BIN:/w/bin:ro" -v "$WORK/keys:/w/keys:ro" -v "$WORK/pki:/w/pki:ro" -v "$WORK/trust:/w/trust:ro" \
    -v "$WORK/layout:/w/layout:ro" -w /w $OFFLINE_IMG "$@"
}
# <标签> <目标> <仓库前缀>：每个目标上跑同一组验签（两种信任根、过期、错钥、两个 sigstore-go 版本）
offline_one() {
  local label=$1 target=$2 p=$3 net=v10-offline ep
  if [[ $target == layout ]]; then net=none; ep=(-layout /w/layout); else ep=(-reg "${IREG[$target]}"); fi
  local f="$OUT/offline-$label.txt"; : > "$f"
  for b in ocisign ocisign-sg130; do
    for c in "key-pub1 0.6.0 pass current" "key-pub1 0.6.1 pass current" "key-pub2-pub1 0.6.0 pass current" \
             "key-pub2 0.6.0 fail current" "key-pub1-expired 0.6.0 fail current" "key-pub1-expired 0.6.0 pass none" \
             "key-pub1-window 0.6.0 pass current" "ca 0.6.1 pass current" "ca 0.6.0 fail current" "ca-wrongid 0.6.1 fail current"; do
      set -- $c
      offline_run $net "$label" $b verify "${ep[@]}" -repo "$p/widgets" -ref $2 -trust trust/$1.yaml -time $4 -expect $3 > "$OUT/offline-$label-$b-$1-$2-$4.json" 2>>"$f"
      echo "$b trust=$1 ref=$2 time=$4 expect=$3 rc=$?" >> "$f"
    done
    for t in index revocations; do
      offline_run $net "$label" $b verify "${ep[@]}" -repo "$p/catalog" -ref $t -trust trust/key-pub1.yaml -expect pass > "$OUT/offline-$label-$b-cat-$t.json" 2>>"$f"
      echo "$b catalog=$t expect=pass rc=$?" >> "$f"
    done
  done
  # 证明这个容器确实出不去
  docker run --rm --name "v10-verify-$label-egress" --network $net --entrypoint sh $OFFLINE_IMG -c \
    'wget -q -T 5 -O /dev/null https://tuf-repo-cdn.sigstore.dev/ 2>&1; echo "egress-tuf rc=$?"; wget -q -T 5 -O /dev/null https://ghcr.io/v2/ 2>&1; echo "egress-ghcr rc=$?"' >> "$f" 2>&1
  local bad; bad=$(grep -c 'rc=[1-9]' "$f" | head -1)
  echo "offline $label: $(grep -c 'expect=.* rc=0' "$f") ok, $(grep -c 'expect=.* rc=[1-9]' "$f") unexpected; $(grep egress "$f" | tr '\n' ' ')" | tee -a "$OUT/run.log"
}
offline() {
  # 静态链接的 ocisign 直接作为入口
  printf '#!/bin/sh\nexec /w/bin/"$@"\n' > "$BIN/ocisign-run"; chmod +x "$BIN/ocisign-run"
  offline_one src-zot zot ext
  offline_one mirror-zot2 zot2 ext
  offline_one mirror-zot21 zot21 ext
  offline_one mirror-dist dist ext
  offline_one mirror-reg2 reg2 ext
  offline_one mirror-harbor harbor ext
  offline_one mirror-layout layout ext
  offline_one mirror-dist-zot21 zot21 fromdist
  offline_one mirror-layout-reg2 reg2 fromlayout
  offline_one mirror-harbor-dist dist fromharbor
  for r in zotsync zotsync21; do
    offline_one sync-zot-$r $r ext
    offline_one sync-dist-$r $r fromdist/ext
  done
  offline_one harbor-pull harbor repl
  offline_one harbor-push-dist dist fromharborrepl
  offline_one harbor-push-zot21 zot21 fromharborrepl
}

# 代码签名用途与证书身份（不进矩阵）：每类证书签一个独立仓库，免得互相干扰
eku() {
  local reg=${REG[zot]}
  log "eku"
  for l in codesign serverauth noeku anyeku other expired dnsonly rogue; do
    $OCISIGN build -reg "$reg" -prefix "eku-$l" -name widgets -versions 0.6.1 > /dev/null
    if ! csign "$reg" "eku-$l/widgets" 0.6.1 "leaf-$l" "$l"; then
      # cosign 拒绝签时改用 sigstore-go 直接签（形状相同）
      $OCISIGN sign -reg "$reg" -repo "eku-$l/widgets" -ref 0.6.1 -key "pki/leaf-$l.key" -cert "pki/leaf-$l.pem" >> "$OUT/cosign.log" 2>&1
      echo "fallback ocisign sign eku-$l rc=$?" | tee -a "$OUT/cosign.log"
    fi
  done
  # bundle 里放证书链（cosign --certificate-chain）
  $OCISIGN build -reg "$reg" -prefix eku-chain -name widgets -versions 0.6.1 > /dev/null
  csign "$reg" eku-chain/widgets 0.6.1 leaf-codesign codesign --certificate-chain "$WORK/pki/chain.pem"
  local f="$OUT/eku.txt"; : > "$f"
  for b in ocisign ocisign-sg130; do
    for l in codesign serverauth noeku anyeku other expired dnsonly rogue chain; do
      for mode in "ca plain" "ca eku" "ca sigstoreid" "ca-sanre plain" "ca-subject plain" "ca-noint plain" "ca allowchain" "ca-noint allowchain"; do
        set -- $mode
        local extra=()
        case $2 in eku) extra=(-controller-eku);; sigstoreid) extra=(-identity-mode sigstore);; allowchain) extra=(-allow-chain);; esac
        $BIN/$b verify -reg "$reg" -repo "eku-$l/widgets" -ref 0.6.1 -trust trust/$1.yaml "${extra[@]}" -expect pass > "$OUT/eku-$b-$l-$1-$2.json" 2>/dev/null
        echo "$b leaf=$l trust=$1 mode=$2 verified=$(jq_ 'd["verified"]' < "$OUT/eku-$b-$l-$1-$2.json") err=$(jq_ '(d.get("bundles") or [{}])[0].get("error","")' < "$OUT/eku-$b-$l-$1-$2.json")" >> "$f"
      done
    done
  done
  grep '^ocisign ' "$f" | tee -a "$OUT/run.log"
}

# 离线发布：cosign 在只接隔离网络的容器里签名（签名时不访问任何公网服务）
offsign() {
  log offsign
  local reg=${REG[zot]} dg
  $OCISIGN build -reg "$reg" -prefix offsign -name widgets -versions 0.6.1 > /dev/null
  dg=$(dgof "$reg" offsign/widgets 0.6.1)
  docker run --rm --name v10-offsign --network v10-offline --entrypoint /w/bin/cosign \
    -e COSIGN_PASSWORD -e COSIGN_HOME=/tmp/ch -e TUF_ROOT=/tmp/ch/tuf \
    -v "$BIN:/w/bin:ro" -v "$WORK/keys:/w/keys:ro" registry:3.1.2 \
    sign -y --key /w/keys/pub1.key --signing-config /w/keys/signing-config-offline.json \
    --allow-http-registry --allow-insecure-registry "v10-zot:5000/offsign/widgets@$dg" > "$OUT/offsign.log" 2>&1
  echo "offline cosign sign rc=$?" | tee -a "$OUT/offsign.log" "$OUT/run.log"
  $OCISIGN verify -reg "$reg" -repo offsign/widgets -ref 0.6.1 -trust trust/key-pub1.yaml > "$OUT/offsign-verify.json"
  echo "verify offline-signed rc=$?" | tee -a "$OUT/offsign.log" "$OUT/run.log"
}

# 同一把钥匙签的 in-toto 声明（cosign attest）也以 index 为 subject：验签路径不能把它当作签名
attest() {
  log attest
  local reg=${REG[zot]} dg
  $OCISIGN build -reg "$reg" -prefix attest -name widgets -versions 0.6.1 > /dev/null
  dg=$(dgof "$reg" attest/widgets 0.6.1)
  echo '{"note":"spike predicate"}' > "$OUT/attest-predicate.json"
  $COSIGN attest -y --key "$WORK/keys/pub1.key" --type https://example.com/spike-sbom/v1 --predicate "$OUT/attest-predicate.json" \
    --signing-config "$WORK/keys/signing-config-offline.json" --allow-http-registry --allow-insecure-registry "$reg/attest/widgets@$dg" > "$OUT/attest.log" 2>&1
  echo "cosign attest rc=$?" | tee -a "$OUT/run.log"
  $OCISIGN verify -reg "$reg" -repo attest/widgets -ref 0.6.1 -trust trust/key-pub1.yaml -expect fail > "$OUT/attest-verify.json"
  echo "verify attestation-only (expect fail) rc=$?" | tee -a "$OUT/run.log"
}

# ⑥：zot 内置的签名校验（imagetrust 扩展）
zq() { curl -s -G --data-urlencode "query=$2" "http://$1/v2/_zot/ext/search"; }
zottrust() {
  log "zot trust"
  local f="$OUT/zottrust.txt"; : > "$f"
  for r in zot zot21; do
    local reg=${REG[$r]}
    echo "### $r before upload" >> "$f"
    for img in ext/widgets:0.6.0 ext/widgets:0.6.1 ext/catalog:index eku-codesign/widgets:0.6.1; do
      echo "$img $(zq $reg "{Image(image:\"$img\"){Digest MediaType IsSigned SignatureInfo{Tool IsTrusted Author}}}")" >> "$f"
    done
    echo "upload pub1: $(curl -s -o /dev/null -w '%{http_code}' --data-binary @keys/pub1.pub -X POST "http://$reg/v2/_zot/ext/cosign")" >> "$f"
    echo "upload CA root as key: $(curl -s -w ' %{http_code}' --data-binary @pki/root.pem -X POST "http://$reg/v2/_zot/ext/cosign")" >> "$f"
    sleep 20
    echo "### $r after uploading pub1" >> "$f"
    for img in ext/widgets:0.6.0 ext/widgets:0.6.1 ext/catalog:index eku-codesign/widgets:0.6.1; do
      echo "$img $(zq $reg "{Image(image:\"$img\"){Digest MediaType IsSigned SignatureInfo{Tool IsTrusted Author}}}")" >> "$f"
    done
    echo "upload leaf-codesign public key: $(curl -s -o /dev/null -w '%{http_code}' --data-binary @keys/leaf-codesign.pub -X POST "http://$reg/v2/_zot/ext/cosign")" >> "$f"
    sleep 20
    echo "### $r after uploading the leaf's public key" >> "$f"
    for img in ext/widgets:0.6.1 eku-codesign/widgets:0.6.1; do
      echo "$img $(zq $reg "{Image(image:\"$img\"){Digest MediaType IsSigned SignatureInfo{Tool IsTrusted Author}}}")" >> "$f"
    done
    echo "ImageList $(zq $reg '{ImageList(repo:"ext/widgets"){Results{Tag Digest MediaType IsSigned SignatureInfo{Tool IsTrusted Author}}}}')" >> "$f"
  done
  cat "$f" | tee -a "$OUT/run.log"
}

# ⑥ 续：公钥上传之后再推送的签名怎样判定；重启 zot 之后旧签名是否重新判定（zottrust 之后跑）
# 注意：“before restart”一行取决于 zottrust 之后 zot 有没有重启过（重启时 zot 会全量重判）。
# 要按时间观察旧签名何时重新判定，用 followup.sh zotreval。
zottrust2() {
  log "zot trust (after upload)"
  local reg=${REG[zot]} f="$OUT/zottrust2.txt" q
  : > "$f"
  q() { zq "$reg" "{Image(image:\"$1\"){IsSigned SignatureInfo{Tool IsTrusted}}}"; }
  for spec in "zt-key pub1 -" "zt-ca leaf-codesign codesign" "zt-ca-other leaf-other other"; do
    set -- $spec
    $OCISIGN build -reg "$reg" -prefix "$1" -name widgets -versions 0.6.1 > /dev/null
    if [ "$3" = - ]; then csign "$reg" "$1/widgets" 0.6.1 "$2" ""; else csign "$reg" "$1/widgets" 0.6.1 "$2" "$3"; fi
  done
  sleep 5
  for r in zt-key zt-ca zt-ca-other; do echo "signed after upload: $r/widgets:0.6.1 $(q $r/widgets:0.6.1)" >> "$f"; done
  echo "before restart: ext/widgets:0.6.0 $(q ext/widgets:0.6.0)" >> "$f"
  docker restart v10-zot > /dev/null
  for i in $(seq 1 30); do curl -sf -o /dev/null "http://$reg/v2/" && break; sleep 1; done
  sleep 20
  for img in ext/widgets:0.6.0 ext/widgets:0.6.1 zt-ca-other/widgets:0.6.1; do echo "after restart: $img $(q $img)" >> "$f"; done
  cat "$f" | tee -a "$OUT/run.log"
}

# ④：Helm 4 按 digest 拉取 index 下的 chart 子项
helm_one() { # <标签> <reg> <仓库>
  local label=$1 reg=$2 repo=$3 f="$OUT/helm-$1.txt" d="$OUT/helm/$1"
  rm -rf "$d"; mkdir -p "$d"; : > "$f"
  local idx; idx=$($OCISIGN inspect -reg "$reg" -repo "$repo" -ref 0.6.0)
  local hub agent
  hub=$(echo "$idx" | jq_ '[m["digest"] for m in d["manifest"]["manifests"] if m["annotations"]["com.matrspace.extension.part"]=="hub-chart"][0]')
  agent=$(echo "$idx" | jq_ '[m["digest"] for m in d["manifest"]["manifests"] if m["annotations"]["com.matrspace.extension.part"]=="agent-chart"][0]')
  export HELM_CONFIG_HOME=$WORK/helmhome/config HELM_CACHE_HOME=$WORK/helmhome/cache HELM_DATA_HOME=$WORK/helmhome/data
  if [ "$reg" = "$HARBOR" ]; then echo "$HPASS" | $HELM registry login "$reg" --plain-http -u admin --password-stdin >> "$f" 2>&1; fi
  for c in "hub $hub" "agent $agent"; do
    set -- $c
    (cd "$d" && $HELM pull "oci://$reg/$repo@$2" --plain-http >> "$f" 2>&1); echo "pull $1 by digest rc=$?" >> "$f"
    $HELM show chart "oci://$reg/$repo@$2" --plain-http >> "$f" 2>&1; echo "show $1 rc=$?" >> "$f"
  done
  (cd "$d" && $HELM pull "oci://$reg/$repo" --version 0.6.0 --plain-http >> "$f" 2>&1); echo "pull by tag (index) rc=$?" >> "$f"
  ls -la "$d" >> "$f"
  echo "helm $label: $(grep -E 'rc=' "$f" | tr '\n' ' ')" | tee -a "$OUT/run.log"
}
helm() {
  log helm
  $HELM version >> "$OUT/run.log" 2>&1
  helm_one src-zot "${REG[zot]}" ext/widgets
  helm_one zot21 "${REG[zot21]}" ext/widgets
  helm_one dist "${REG[dist]}" ext/widgets
  helm_one reg2 "${REG[reg2]}" ext/widgets
  helm_one harbor "$HARBOR" ext/widgets
  helm_one zotsync "${REG[zotsync]}" ext/widgets
  helm_one harbor-pull "$HARBOR" repl/widgets
}

for phase in "$@"; do
  case $phase in
    setup) setup;; publish) publish;; direct) direct;; mirror) mirror;; sync) sync;;
    harbor) harbor_repl;; offline) offline;; eku) eku;; offsign) offsign;; attest) attest;; zottrust) zottrust;; zottrust2) zottrust2;; helm) helm;;
    *) echo "unknown phase $phase"; exit 2;;
  esac
done
