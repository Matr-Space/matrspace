#!/usr/bin/env bash
# 第 3 点：OCM 在成员集群（与 hub）一侧的镜像数、镜像体积与常驻内存。
# 内存取 kubelet summary API 的容器 workingSetBytes；镜像体积取节点上 crictl images 的值（解压前的内容大小）。
# 用法：11-footprint.sh <集群> <标签>
source "$(dirname "$0")/env.sh"
CLUSTER="${1:?集群名}"
LABEL="${2:?标签}"
NODE="${CLUSTER}-control-plane"

case "${CLUSTER}" in
  "${HUB}") NSS="open-cluster-management open-cluster-management-hub" ;;
  *)        NSS="open-cluster-management open-cluster-management-agent open-cluster-management-agent-addon" ;;
esac
NSS="${FP_NSS:-${NSS}}"

tmp="$(mktemp -d "${STATE_DIR}/fp.XXXX")"; trap 'rm -rf "${tmp}"' EXIT
kc "${CLUSTER}" get --raw "/api/v1/nodes/${NODE}/proxy/stats/summary" > "${tmp}/summary.json"
kc "${CLUSTER}" get pods -A -o json > "${tmp}/pods.json"
docker exec "${NODE}" crictl images -o json > "${tmp}/images.json"
kc "${CLUSTER}" get pods -A --no-headers | wc -l > "${tmp}/podcount"
kc "${CLUSTER}" get nodes --no-headers | wc -l > "${tmp}/nodecount"

python3 - "${tmp}" "${NSS}" "${CLUSTER}" "${LABEL}" <<'PY'
import json, os, sys
d, nss, cluster, label = sys.argv[1], sys.argv[2].split(), sys.argv[3], sys.argv[4]
summary = json.load(open(os.path.join(d, "summary.json")))
pods = json.load(open(os.path.join(d, "pods.json")))["items"]
images = json.load(open(os.path.join(d, "images.json")))["images"]
size_by_ref = {}
for im in images:
    for ref in (im.get("repoTags") or []) + (im.get("repoDigests") or []):
        size_by_ref[ref] = int(im["size"])
mem = {}
for p in summary.get("pods", []):
    for c in p.get("containers", []):
        mem[(p["podRef"]["namespace"], p["podRef"]["name"], c["name"])] = c.get("memory", {}).get("workingSetBytes", 0)
print(f"== {label}：{cluster}，节点 {open(os.path.join(d,'nodecount')).read().strip()} 个，Pod 共 {open(os.path.join(d,'podcount')).read().strip()} 个")
print(f"{'命名空间/Pod/容器':<92} {'工作集 MiB':>10}  镜像")
uniq, total = {}, 0
for p in pods:
    ns = p["metadata"]["namespace"]
    if ns not in nss:
        continue
    for c in p["spec"]["containers"]:
        key = (ns, p["metadata"]["name"], c["name"])
        m = mem.get(key, 0) / 1048576
        total += m
        img = c["image"]
        st = next((s for s in p["status"].get("containerStatuses", []) if s["name"] == c["name"]), {})
        imgid = st.get("imageID", "")
        size = size_by_ref.get(img) or size_by_ref.get(imgid.split("://")[-1]) or 0
        uniq[img] = (imgid, size)
        print(f"{ns+'/'+p['metadata']['name']+'/'+c['name']:<92} {m:>10.1f}  {img}")
print(f"合计工作集 {total:.1f} MiB；不同镜像 {len(uniq)} 个：")
for img, (imgid, size) in sorted(uniq.items()):
    print(f"  {img}  {imgid.split('@')[-1] if '@' in imgid else imgid}  {size/1048576:.1f} MiB")
PY
