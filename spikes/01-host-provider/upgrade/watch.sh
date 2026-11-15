#!/usr/bin/env bash
# 每 5 s 记录一次：Machine（版本、阶段、节点、删除时间、UpToDate）、RemoteMachine（认领的地址）、
# 工作负载集群的节点（kubelet 版本、Ready、UID）、各控制面主机本机 etcd 成员的 /version。
# 由 run.sh watch start 在后台启动，输出到 timeline.log。
# 用法：watch.sh <运行标记>
set -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"
R="$1"
NS="v01-${R}"
C="wl-${R}"
. "${SPIKE}/upgrade/hosts.${R}"
WK="${V01}/kubeconfig-${C}"
while true; do
  echo "== $(date -u +%FT%TZ)"
  kubectl -n "${NS}" get machines -o jsonpath='{range .items[*]}{"M "}{.metadata.name}{" "}{.spec.version}{" "}{.status.phase}{" node="}{.status.nodeRef.name}{" del="}{.metadata.deletionTimestamp}{" uptodate="}{.status.conditions[?(@.type=="UpToDate")].status}{"\n"}{end}' 2>&1
  kubectl -n "${NS}" get remotemachines.infrastructure.cluster.x-k8s.io -o jsonpath='{range .items[*]}{"RM "}{.metadata.name}{" "}{.spec.address}{" ready="}{.status.initialization.provisioned}{" del="}{.metadata.deletionTimestamp}{"\n"}{end}' 2>&1
  if [ -f "${WK}" ]; then
    KUBECONFIG="${WK}" kubectl get nodes --request-timeout=4s -o jsonpath='{range .items[*]}{"N "}{.metadata.name}{" "}{.status.nodeInfo.kubeletVersion}{" ready="}{.status.conditions[?(@.type=="Ready")].status}{" uid="}{.metadata.uid}{"\n"}{end}' 2>&1 | grep -v memcache
  fi
  for ip in $(echo "${cp}" | tr ',' '\n' | cut -d= -f2); do
    printf 'E %s ' "${ip}"
    vmssh "${ip}" 'sudo curl -s -m 2 --cacert /etc/kubernetes/pki/etcd/ca.crt --cert /etc/kubernetes/pki/etcd/healthcheck-client.crt --key /etc/kubernetes/pki/etcd/healthcheck-client.key https://127.0.0.1:2379/version 2>/dev/null || echo -' </dev/null 2>/dev/null || echo "ssh-fail"
    echo
  done
  sleep 5
done
