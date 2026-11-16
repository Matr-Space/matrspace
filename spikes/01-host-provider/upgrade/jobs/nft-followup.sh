#!/usr/bin/env bash
# jobs/nft.sh 之后的补充（同一个集群，netprobe 的两个 DaemonSet 仍在运行）。在验证服务器上后台运行。
#  A. 扩缩：jobs/nft.sh 里 3 → 1 被准入拒绝（maxSurge 为 0 时缩容要求副本数至少 3），这里先把 maxSurge 改为 1，
#     再 3 → 1 → 3，最后改回 0。缩到 1 时在两台空闲主机上跑 hostcheck，看 nftables 数据面清理后的残留。
#  B. 升级期间看到一次“拒绝组意外放行”（刚重入的节点上新 echo Pod Ready 约 5 s 后）。在不重入的情况下反复重建
#     echo Pod，看新 Pod 起来时拒绝组能否短暂访问：先在 nftables 数据面上做，再把 kube-proxy 与 Calico 切回 iptables
#     做同样次数，作对照。
set -o nounset -o pipefail
D="$(cd "$(dirname "$0")/.." && pwd)"
. "${D}/../run/lib.sh"
R="$1"
ROUNDS="${ROUNDS:-12}"
NS="v01-${R}"
C="wl-${R}"
. "${D}/hosts.${R}"
LOGD="${V01}/logs/p2-${R}"
WK="${V01}/kubeconfig-${C}"
k() { KUBECONFIG="${WK}" kubectl "$@"; }
step() { echo "JOBSTEP $1 rc=$2 $(date -u +%FT%TZ)"; }
ip_of() { echo "${cp},${md}" | tr ',' '\n' | grep "^$1=" | cut -d= -f2; }

bash "${D}/netprobe.sh" "${R}" podwatch start

# A. 扩缩
kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p '{"spec":{"rollout":{"strategy":{"rollingUpdate":{"maxSurge":1}}},"replicas":1}}'
sleep 20
bash "${D}/run.sh" "${R}" wait-stable 1800
step "scale-cp 1" $?
for h in $(kubectl -n "${NS}" get pooledremotemachines.infrastructure.cluster.x-k8s.io -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.status.reserved}{"\n"}{end}' | awk '$2!="true"{print $1}'); do
  echo "## 空闲主机 ${h} 清理后"
  hc "$(ip_of "${h}")" | grep -E '^## |残留|无 /|kubelet:|容器|接口|iptables|nft 表|VIP'
done
kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p '{"spec":{"replicas":3}}'
sleep 20
bash "${D}/run.sh" "${R}" wait-stable 2400
step "scale-cp 3" $?
kubectl -n "${NS}" patch kcp "${C}-cp" --type merge -p '{"spec":{"rollout":{"strategy":{"rollingUpdate":{"maxSurge":0}}}}}'
bash "${D}/run.sh" "${R}" etcd | grep -E 'started|etcdserver'

# B. 反复重建 echo Pod
recreate() {
  local mode="$1" i n
  for i in $(seq 1 "${ROUNDS}"); do
    if [ $((i % 2)) = 1 ]; then n="$(echo "${cp}" | cut -d, -f1 | cut -d= -f1)"; else n="$(echo "${md}" | cut -d= -f1)"; fi
    echo "RECREATE ${mode} ${n} $(date +%s)"
    k -n v01-net delete pod -l "app=echo,node=${n}" --wait=false >/dev/null
    sleep 30
  done
}
sleep 30
recreate nft
step "recreate nft" $?

# 切回 iptables：kube-proxy 改 mode，Calico 关掉 nftables 数据面
k -n kube-system get cm kube-proxy -o json |
  python3 -I -c 'import json,re,sys; d=json.load(sys.stdin); c=d["data"]["config.conf"]; n,k=re.subn(r"(?m)^mode: .*$", "mode: iptables", c); assert k==1; d["data"]["config.conf"]=n; print(json.dumps(d))' |
  k replace -f - >/dev/null
k -n kube-system rollout restart ds kube-proxy >/dev/null
k -n kube-system set env ds/calico-node FELIX_NFTABLESMODE=Disabled >/dev/null
k -n kube-system rollout status ds/kube-proxy --timeout=600s
k -n kube-system rollout status ds/calico-node --timeout=900s
step "switch iptables" $?
sleep 60
for ip in $(echo "${cp},${md}" | tr ',' '\n' | cut -d= -f2); do
  printf '%s ' "${ip}"
  vmssh "${ip}" 'sudo sh -c "echo nft 表 \$(nft list tables | grep -c -E \"kube-proxy|calico\") 个, iptables KUBE-/cali- 规则 \$(iptables-save 2>/dev/null | grep -c -E \"KUBE-|cali-\")"'
done
recreate iptables
step "recreate iptables" $?
sleep 10
bash "${D}/netprobe.sh" "${R}" podwatch stop
bash "${D}/netprobe.sh" "${R}" collect

# 每次重建后 30 s 内：拒绝组对这个节点的意外放行次数；允许组从删除到第一次成功的时间
python3 -I - "${LOGD}" <<'EOF'
import collections, glob, os, re, sys
logd = sys.argv[1]
rounds = []
for line in open(os.path.join(logd, "job.followup.out"), errors="replace"):
    m = re.match(r"^RECREATE (\S+) (\S+) (\d+)$", line.strip())
    if m:
        rounds.append((m.group(1), m.group(2), int(m.group(3))))
rows = []
for path in glob.glob(os.path.join(logd, "net", "*", "v01-net", "*.log")):
    role = os.path.basename(path).split("-", 1)[0]
    for line in open(path, errors="replace"):
        f = line.split()
        if len(f) == 6:
            rows.append((int(f[0]), role, f[1], f[2], f[3], f[5]))
summary = collections.defaultdict(lambda: [0, 0, 0])
for mode, node, t in rounds:
    win = [r for r in rows if r[3] == node and t <= r[0] < t + 30]
    deny_ok = sorted(r[0] - t for r in win if r[1] == "deny" and r[5] == "OK")
    ok = sorted(r[0] - t for r in win if r[1] == "allow" and r[5] == "OK" and r[4] == "pod")
    first_ok = next((x for x in ok if x > 2), None)
    print(f"{mode:8s} {node:14s} 删除后 {('%ds' % first_ok) if first_ok is not None else '-':>4s} 允许组恢复；拒绝组意外放行 {len(deny_ok)} 次 {deny_ok}")
    s = summary[mode]
    s[0] += 1
    s[1] += 1 if deny_ok else 0
    s[2] += len(deny_ok)
for mode, (n, hit, cnt) in summary.items():
    print(f"== {mode}：重建 {n} 次，其中 {hit} 次出现意外放行，共 {cnt} 个样本")
EOF
echo "FOLLOWUPDONE $(date -u +%FT%TZ)"
