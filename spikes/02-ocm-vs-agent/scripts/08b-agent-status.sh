#!/usr/bin/env bash
# 注册之后的现状：ManagedCluster 条件、成员侧 OCM agent 的报错摘要、网关替身访问日志的统计。
# 用法：08b-agent-status.sh <成员集群>
source "$(dirname "$0")/env.sh"
CLUSTER="${1:?成员集群}"
NS=open-cluster-management-agent

echo "== $(date -u +%FT%TZ) ${CLUSTER}，网关替身形态 $(cat "${STATE_DIR}/gw-mode")"
echo "-- hub 上 ManagedCluster ${CLUSTER}"
kc "${HUB}" get managedcluster "${CLUSTER}" -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}{"\n"}{end}'
echo "-- 成员侧 OCM Deployment"
kc "${CLUSTER}" get deploy -A --no-headers | grep klusterlet
for d in klusterlet-registration-agent klusterlet-work-agent klusterlet-agent; do
  kc "${CLUSTER}" -n "${NS}" get deploy "${d}" >/dev/null 2>&1 || continue
  echo "-- ${d} 最近 10 分钟的日志（去重）"
  kc "${CLUSTER}" -n "${NS}" logs "deploy/${d}" --since=10m 2>&1 \
    | grep -oE 'is forbidden: User [^ ]* cannot [a-z]* resource [^ ]*|code = [A-Za-z]+ desc = [^"]*|grpc is connected[^\n]*' \
    | sort | uniq -c || echo "      （没有报错行）"   # 没有匹配行时 grep 返回 1，不能让 pipefail 中断调用方
done
echo "-- 网关替身访问日志"
case "$(cat "${STATE_DIR}/gw-mode")" in
  l7)
    docker logs "${GW_NAME}" 2>/dev/null | grep -oE 'HTTP/[0-9.]+" [0-9]{3}' | sort | uniq -c
    docker logs "${GW_NAME}" 2>/dev/null | grep -oE 'client_cert="CN=[^,]*' | sort | uniq -c ;;
  l7fp|l7gw)   # 状态码 × 证书校验结果 × 转交的用户
    docker logs "${GW_NAME}" 2>/dev/null \
      | sed -nE 's/.*HTTP\/[0-9.]+" ([0-9]{3}) .* verify=([^ ]*) fp_user="([^"]*)".*/\1 verify=\2 fp_user="\3"/p' \
      | sed -E 's/(fp_user="[^"]*:)[a-z0-9]{5}"/\1<随机>"/' | sort | uniq -c ;;
  *)
    docker logs "${GW_NAME}" 2>/dev/null | grep -oE 'sni="[^"]*" -> [0-9.:]+' | sort | uniq -c ;;
esac
