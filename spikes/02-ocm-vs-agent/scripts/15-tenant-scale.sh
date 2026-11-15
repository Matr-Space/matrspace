#!/usr/bin/env bash
# RFC 0002 §3.1 第 7 点：2,000 个环境命名空间、每个 6 个角色的租户内容，经 ManifestWork 下发的体积与延迟。
# 用法：15-tenant-scale.sh <成员集群> [命名空间数] [名字前缀]
# 第一次运行时发现 work agent 默认没有 ResourceQuota 的写权限（它只绑了内置的 admin 角色），
# 所以先给它一个带 aggregate-to-work 标签的 ClusterRole（平台采用 OCM 时同样要做）。
source "$(dirname "$0")/env.sh"
CLUSTER="${1:?成员集群}"
N="${2:-2000}"
PREFIX="${3:-v02-env}"
OUT="${STATE_DIR}/tenant-mw-${PREFIX}"
rm -rf "${OUT}"

kc "${CLUSTER}" apply -f - >/dev/null <<EOF
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: v02-tenant:work-aggregate
  labels: {open-cluster-management.io/aggregate-to-work: "true"}
rules:
  - apiGroups: [""]
    resources: ["resourcequotas"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
EOF

python3 "${SPIKE_DIR}/tools/gen-tenant-mw.py" "${OUT}" "${CLUSTER}" "${N}" "${PREFIX}"
works=$(ls "${OUT}"/mw-*.json | wc -l)
start=$(date +%s.%N)
for f in "${OUT}"/mw-*.json; do
  kc "${HUB}" create -f "${f}" -o name >/dev/null
done
created=$(date +%s.%N)
log "${works} 个 ManifestWork 已在 hub 上创建（用时 $(python3 -c "print(round(${created}-${start},1))") 秒），等全部 Applied 与 Available"
last=""
while :; do
  read -r applied available < <(kc "${HUB}" -n "${CLUSTER}" get manifestwork -l spike.v02.local/tenant="${PREFIX}" -o json | python3 -c '
import json,sys
items=json.load(sys.stdin)["items"]
def ok(i,t): return any(c["type"]==t and c["status"]=="True" for c in i.get("status",{}).get("conditions",[]))
print(sum(ok(i,"Applied") for i in items), sum(ok(i,"Available") for i in items))')
  now=$(date +%s.%N)
  line="Applied ${applied}/${works}  Available ${available}/${works}"
  [[ "${line}" != "${last}" ]] && printf '  T+%6.1f 秒  %s\n' "$(python3 -c "print(${now}-${start})")" "${line}" && last="${line}"
  [[ "${available}" == "${works}" ]] && break
  if python3 -c "import sys; sys.exit(0 if ${now}-${start} > 3600 else 1)"; then echo "  一小时内没有全部可用，停止等待"; break; fi
  sleep 10
done
done_at=$(date +%s.%N)
echo "  从创建第一个 ManifestWork 到全部 Available：$(python3 -c "print(round(${done_at}-${start},1))") 秒"
echo "  成员集群上的环境命名空间：$(kc "${CLUSTER}" get ns --no-headers | grep -c "^${PREFIX}-") 个；其中的 RoleBinding：$(kc "${CLUSTER}" get rolebinding -A --no-headers | grep "^${PREFIX}-" | grep -c 'matr:') 个"
echo "-- 体积"
cat "${OUT}/summary.json"
kc "${HUB}" -n "${CLUSTER}" get manifestwork -l spike.v02.local/tenant="${PREFIX}" -o json | python3 -c '
import json,sys
items=json.load(sys.stdin)["items"]
spec=[len(json.dumps(i["spec"])) for i in items]; st=[len(json.dumps(i.get("status",{}))) for i in items]
tot=[len(json.dumps(i)) for i in items]
print(f"  hub 上 ManifestWork（含 status）：{len(items)} 个，合计 {sum(tot)/1048576:.2f} MiB；spec {sum(spec)/1048576:.2f} MiB，status {sum(st)/1048576:.2f} MiB；单个最大 {max(tot)/1024:.0f} KiB")'
kc "${CLUSTER}" get appliedmanifestwork -o json | python3 -c '
import json,sys
items=[i for i in json.load(sys.stdin)["items"] if i["spec"]["manifestWorkName"].startswith(sys.argv[1] + "-tenant-")]
print(f"  成员集群上 AppliedManifestWork：{len(items)} 个，合计 {sum(len(json.dumps(i)) for i in items)/1048576:.2f} MiB")' "${PREFIX}"
