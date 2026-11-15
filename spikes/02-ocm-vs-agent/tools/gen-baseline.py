#!/usr/bin/env python3
"""生成 RFC 0002 §10.1 的基准规模对象：100 个节点、5,000 个 Pod、约 2 万个对象。

节点与 Pod 只是 API 对象：节点没有 kubelet，Pod 指定到这些节点上、容忍一切污点，
所以不会被调度器、驱逐与 PodGC 动到，也不占资源。用来看 OCM 成员侧组件的内存是否随对象数增长。
用法：gen-baseline.py <输出目录>
"""
import json
import os
import sys

out = sys.argv[1]
os.makedirs(out, exist_ok=True)

NODES, NAMESPACES, PODS = 100, 50, 5000


def dump(name, objs):
    with open(os.path.join(out, name + ".json"), "w") as f:
        json.dump({"apiVersion": "v1", "kind": "List", "items": objs}, f)


def ns_of(i):
    return f"v02-load-{i % NAMESPACES:02d}"


L = {"spike.v02.local/load": "true"}
dump("00-namespaces", [{"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": f"v02-load-{i:02d}", "labels": L}}
                       for i in range(NAMESPACES)])
dump("01-nodes", [{"apiVersion": "v1", "kind": "Node",
                   "metadata": {"name": f"v02-fake-{i:03d}", "labels": {**L, "kubernetes.io/hostname": f"v02-fake-{i:03d}"}},
                   "spec": {"taints": [{"key": "spike.v02.local/fake", "effect": "NoSchedule"}]}}
                  for i in range(NODES)])
dump("02-pods", [{"apiVersion": "v1", "kind": "Pod",
                  "metadata": {"name": f"p-{i:04d}", "namespace": ns_of(i), "labels": {**L, "app": f"a-{i % 100}"}},
                  "spec": {"nodeName": f"v02-fake-{i % NODES:03d}", "tolerations": [{"operator": "Exists"}],
                           "automountServiceAccountToken": False,
                           "containers": [{"name": "c", "image": "registry.k8s.io/pause:3.10"}]}}
                 for i in range(PODS)])
dump("03-configmaps", [{"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": f"cm-{i:04d}", "namespace": ns_of(i), "labels": L},
                        "data": {"k": "v" * 64}} for i in range(9000)])
dump("04-services", [{"apiVersion": "v1", "kind": "Service", "metadata": {"name": f"svc-{i:04d}", "namespace": ns_of(i), "labels": L},
                      "spec": {"clusterIP": "None", "selector": {"app": f"a-{i % 100}"}, "ports": [{"port": 80}]}} for i in range(1000)])
dump("05-serviceaccounts", [{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": {"name": f"sa-{i:04d}", "namespace": ns_of(i), "labels": L}}
                            for i in range(1000)])


def podspec():
    return {"tolerations": [{"operator": "Exists"}], "containers": [{"name": "c", "image": "registry.k8s.io/pause:3.10"}]}


dump("06-deployments", [{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": f"d-{i:03d}", "namespace": ns_of(i), "labels": L},
                         "spec": {"replicas": 0, "selector": {"matchLabels": {"d": str(i)}},
                                  "template": {"metadata": {"labels": {"d": str(i)}}, "spec": podspec()}}} for i in range(500)])
dump("07-statefulsets", [{"apiVersion": "apps/v1", "kind": "StatefulSet", "metadata": {"name": f"s-{i:03d}", "namespace": ns_of(i), "labels": L},
                          "spec": {"replicas": 0, "serviceName": f"svc-{i:04d}", "selector": {"matchLabels": {"s": str(i)}},
                                   "template": {"metadata": {"labels": {"s": str(i)}}, "spec": podspec()}}} for i in range(100)])
dump("08-jobs", [{"apiVersion": "batch/v1", "kind": "Job", "metadata": {"name": f"j-{i:03d}", "namespace": ns_of(i), "labels": L},
                  "spec": {"suspend": True, "template": {"spec": {**podspec(), "restartPolicy": "Never"}}}} for i in range(100)])
dump("09-cronjobs", [{"apiVersion": "batch/v1", "kind": "CronJob", "metadata": {"name": f"cj-{i:03d}", "namespace": ns_of(i), "labels": L},
                      "spec": {"suspend": True, "schedule": "0 0 1 1 *",
                               "jobTemplate": {"spec": {"template": {"spec": {**podspec(), "restartPolicy": "Never"}}}}}} for i in range(100)])
dump("10-networkpolicies", [{"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy",
                             "metadata": {"name": f"np-{i:03d}", "namespace": ns_of(i), "labels": L},
                             "spec": {"podSelector": {"matchLabels": {"app": f"a-{i % 100}"}}, "policyTypes": ["Ingress"]}} for i in range(500)])
dump("11-ingresses", [{"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": {"name": f"ing-{i:03d}", "namespace": ns_of(i), "labels": L},
                       "spec": {"defaultBackend": {"service": {"name": f"svc-{i:04d}", "port": {"number": 80}}}}} for i in range(200)])
dump("12-roles", [{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "Role", "metadata": {"name": f"r-{i:03d}", "namespace": ns_of(i), "labels": L},
                   "rules": [{"apiGroups": [""], "resources": ["pods"], "verbs": ["get", "list"]}]} for i in range(500)])
dump("13-rolebindings", [{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
                          "metadata": {"name": f"rb-{i:03d}", "namespace": ns_of(i), "labels": L},
                          "roleRef": {"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": f"r-{i:03d}"},
                          "subjects": [{"kind": "User", "name": f"u-{i}"}]} for i in range(500)])
dump("14-pvcs", [{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": {"name": f"pvc-{i:03d}", "namespace": ns_of(i), "labels": L},
                  "spec": {"accessModes": ["ReadWriteOnce"], "storageClassName": "v02-none", "resources": {"requests": {"storage": "1Gi"}}}}
                 for i in range(200)])
dump("15-hpas", [{"apiVersion": "autoscaling/v2", "kind": "HorizontalPodAutoscaler", "metadata": {"name": f"hpa-{i:03d}", "namespace": ns_of(i), "labels": L},
                  "spec": {"scaleTargetRef": {"apiVersion": "apps/v1", "kind": "Deployment", "name": f"d-{i:03d}"}, "minReplicas": 1, "maxReplicas": 2}}
                 for i in range(100)])
dump("16-pdbs", [{"apiVersion": "policy/v1", "kind": "PodDisruptionBudget", "metadata": {"name": f"pdb-{i:03d}", "namespace": ns_of(i), "labels": L},
                  "spec": {"minAvailable": 1, "selector": {"matchLabels": {"app": f"a-{i % 100}"}}}} for i in range(200)])
print("已生成", sorted(os.listdir(out)))
