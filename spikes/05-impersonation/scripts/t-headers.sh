#!/usr/bin/env bash
# Audit-ID 与 impersonation 请求头的边界（RFC 0001 §3.3、§5.1；RFC 0002 §9.5）：
#   1. 外部传入的 Audit-ID 在网关入口被丢弃，成员集群审计里的 auditID 是网关生成的 jti；
#   2. 外部传入的 Impersonate-* 在网关入口被丢弃（硬约束 1）；
#   3. 经隧道到达 agent 的请求，Audit-ID 不等于断言的 jti 时被拒绝；带 Impersonate-* 时被拒绝。
source "$(dirname "$0")/env.sh"
set +e
CA="$RUN/pki/ca.crt"
GW=https://127.0.0.1:20500
echo "== 1、2：经网关"
r=$(curl -s -D - -o /dev/null --cacert "$CA" -H "Authorization: Bearer t-alice-console" -H "Audit-ID: forged-audit-id-0001" \
  -H "Impersonate-User: system:admin" -H "Impersonate-Group: system:masters" \
  "$GW/clusters/m1/api/v1/namespaces/shop-storefront/configmaps/app-config")
echo "$r" | grep -i -E "^HTTP|^audit-id"
id=$(echo "$r" | sed -n 's/^[Aa]udit-[Ii]d: *\(.*\)\r$/\1/p')
sudo cat "$V05_DIR/audit/v05-m1/audit.log" > "$RUN/audit-v05-m1.log"
echo "审计里 auditID=forged-audit-id-0001 的事件数：$(grep -c '"auditID":"forged-audit-id-0001"' "$RUN/audit-v05-m1.log")"
echo "审计里 auditID=$id 的事件："
"$BIN" audit -file "$RUN/audit-v05-m1.log" -id "$id" | python3 -c 'import json,sys
for l in sys.stdin:
  e=json.loads(l); print(" ", e["auditID"], e["requestURI"], "impersonatedUser=", e.get("impersonatedUser",{}).get("username"), "groups=", e.get("impersonatedUser",{}).get("groups"))'
echo "== 3：直接访问 agent 的内层端点（扮演网关，持隧道客户端证书）"
"$BIN" agentcall -pki "$RUN/pki" -agent 127.0.0.1:20511 -cluster-id "$(. "$RUN/cluster-ids.env"; echo $ID_M1)" -case mismatch-audit-id
"$BIN" agentcall -pki "$RUN/pki" -agent 127.0.0.1:20511 -cluster-id "$(. "$RUN/cluster-ids.env"; echo $ID_M1)" -case missing-audit-id
"$BIN" agentcall -pki "$RUN/pki" -agent 127.0.0.1:20511 -cluster-id "$(. "$RUN/cluster-ids.env"; echo $ID_M1)" -case impersonate-header
"$BIN" agentcall -pki "$RUN/pki" -agent 127.0.0.1:20511 -cluster-id "$(. "$RUN/cluster-ids.env"; echo $ID_M1)" -case ok
