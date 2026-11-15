#!/usr/bin/env python3
"""RFC 0002 §3.1 第 7 点：把 2,000 个环境命名空间的租户内容装进 ManifestWork。

内容的形状按 RFC 0002 §6.4 的容量估算：每个环境命名空间一个 Namespace（带归属与 Pod 安全标签）、
6 个 RoleBinding（引用在 hub 上展平后的 ClusterRole，§7.1 候选 (a)）、1 个 ResourceQuota、2 条 NetworkPolicy；
另加 6 个展平后的 ClusterRole。按整个命名空间装箱，每个 ManifestWork 的清单不超过 LIMIT 字节
（OCM work webhook 的默认上限是 500 KiB，留一点余量）。
同时算出同样内容按 §6.4 的自研做法（规范化 JSON、gzip）的体积，作为对照。
用法：gen-tenant-mw.py <输出目录> <集群命名空间> [命名空间数] [名字前缀]
"""
import gzip
import json
import os
import sys

out, cluster = sys.argv[1], sys.argv[2]
N = int(sys.argv[3]) if len(sys.argv) > 3 else 2000
PREFIX = sys.argv[4] if len(sys.argv) > 4 else "v02-env"
LIMIT = 480 * 1024
ROLES = ["admin", "operator", "developer", "viewer", "auditor", "ai-reader"]
os.makedirs(out, exist_ok=True)

cluster_roles = [{
    "apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole",
    "metadata": {"name": f"matr:role:{r}", "labels": {"spike.v02.local/tenant": "true"}},
    "rules": [{"apiGroups": ["", "apps", "batch"], "resources": ["pods", "deployments", "jobs", "services", "configmaps"],
               "verbs": ["get", "list", "watch"] + (["create", "update", "patch", "delete"] if r in ("admin", "operator", "developer") else [])}],
} for r in ROLES]


def ns_objects(i):
    ns = f"{PREFIX}-{i:04d}"
    ws, proj = f"ws-{i % 40:02d}", f"proj-{i % 400:03d}"
    labels = {"tenant.matrspace.com/workspace": ws, "tenant.matrspace.com/project": proj,
              "tenant.matrspace.com/environment": ns, "pod-security.kubernetes.io/enforce": "baseline",
              "pod-security.kubernetes.io/warn": "restricted"}
    objs = [{"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": ns, "labels": labels}}]
    for r in ROLES:
        objs.append({"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
                     "metadata": {"name": f"matr:{r}", "namespace": ns, "labels": {"spike.v02.local/tenant": "true"}},
                     "roleRef": {"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": f"matr:role:{r}"},
                     "subjects": [{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": f"matr:project:{proj}:{r}"}]})
    objs.append({"apiVersion": "v1", "kind": "ResourceQuota", "metadata": {"name": "matr-quota", "namespace": ns},
                 "spec": {"hard": {"requests.cpu": "8", "requests.memory": "16Gi", "limits.cpu": "16", "limits.memory": "32Gi", "pods": "100"}}})
    objs.append({"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": {"name": "matr-default-deny", "namespace": ns},
                 "spec": {"podSelector": {}, "policyTypes": ["Ingress"]}})
    objs.append({"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": {"name": "matr-allow-same-ns", "namespace": ns},
                 "spec": {"podSelector": {}, "ingress": [{"from": [{"podSelector": {}}]}], "policyTypes": ["Ingress"]}})
    return objs


works, cur, cur_size = [], [], 0


def flush():
    global cur, cur_size
    if cur:
        works.append(cur)
    cur, cur_size = [], 0


all_objs = list(cluster_roles)
cur = list(cluster_roles)
cur_size = len(json.dumps(cluster_roles))
for i in range(N):
    objs = ns_objects(i)
    all_objs += objs
    size = len(json.dumps(objs))
    if cur_size + size > LIMIT:
        flush()
    cur += objs
    cur_size += size
flush()

for k, manifests in enumerate(works):
    mw = {"apiVersion": "work.open-cluster-management.io/v1", "kind": "ManifestWork",
          "metadata": {"name": f"{PREFIX}-tenant-{k:03d}", "namespace": cluster, "labels": {"spike.v02.local/tenant": PREFIX}},
          "spec": {"workload": {"manifests": manifests}}}
    with open(os.path.join(out, f"mw-{k:03d}.json"), "w") as f:
        json.dump(mw, f)

canon = json.dumps(sorted(all_objs, key=lambda o: (o["kind"], o["metadata"].get("namespace", ""), o["metadata"]["name"])),
                   sort_keys=True, separators=(",", ":")).encode()
summary = {
    "namespaces": N, "objects": len(all_objs), "manifestworks": len(works),
    "manifests_bytes_total": sum(len(json.dumps(w)) for w in works),
    "max_manifests_bytes_per_work": max(len(json.dumps(w)) for w in works),
    "selfdev_canonical_json_bytes": len(canon),
    "selfdev_gzip_bytes": len(gzip.compress(canon, 9)),
}
json.dump(summary, open(os.path.join(out, "summary.json"), "w"), indent=1)
print(json.dumps(summary, ensure_ascii=False))
