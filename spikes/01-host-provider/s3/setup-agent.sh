#!/usr/bin/env bash
# 在验证服务器上运行：为主机建“任务对象”（ConfigMap hosttask-<名>，命名空间 v01-hosts）与只能读写它的身份，
# 再经 SSH 把 agent.sh 装到主机上（这是 SSH 唯一的一次用途，对应“SSH 仅引导”）。
# 用法：setup-agent.sh <名>=<地址>...
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../run/lib.sh"

NSP=v01-hosts
kubectl get ns "${NSP}" >/dev/null 2>&1 || kubectl create ns "${NSP}"
# 管理集群的 apiserver：kind 只在服务器的 127.0.0.1:${MGMT_API_PORT} 上发布，docker 又挡住了从虚拟机网段
# 直接访问容器地址，所以在虚拟机网段的网关地址 10.70.1.1:20101 上起一个 TCP 转发（relay.py，不终止 TLS）。
# agent 用证书里有的名字 kubernetes 访问，经 curl --resolve 指到转发地址。
RELAY_PORT=20101
if ! ss -tln | grep -q "10.70.1.1:${RELAY_PORT} "; then
  nohup python3 -I "${SPIKE}/s3/relay.py" 10.70.1.1 "${RELAY_PORT}" 127.0.0.1 "${MGMT_API_PORT}" \
    >"${V01}/logs/relay.log" 2>&1 </dev/null &
  sleep 1
fi
SERVER="https://kubernetes:${RELAY_PORT}"
RESOLVE="kubernetes:${RELAY_PORT}:10.70.1.1"
CA="$(kubectl config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d)"

for item in "$@"; do
  name="${item%%=*}"
  ip="${item#*=}"
  cm="hosttask-${name}"
  kubectl -n "${NSP}" apply -f - <<EOF
apiVersion: v1
kind: ServiceAccount
metadata:
  name: hostagent-${name}
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: ${cm}
data:
  op: none
  seq: "0"
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: hostagent-${name}
rules:
- apiGroups: [""]
  resources: [configmaps]
  resourceNames: [${cm}]
  verbs: [get, patch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: hostagent-${name}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: hostagent-${name}
subjects:
- kind: ServiceAccount
  name: hostagent-${name}
  namespace: ${NSP}
EOF
  token="$(kubectl -n "${NSP}" create token "hostagent-${name}" --duration=48h)"
  vmssh "${ip}" "sudo mkdir -p /etc/v01-hostagent && sudo chmod 0700 /etc/v01-hostagent"
  printf '%s' "${CA}" | vmssh "${ip}" "sudo tee /etc/v01-hostagent/ca.crt >/dev/null"
  printf '%s' "${token}" | vmssh "${ip}" "sudo tee /etc/v01-hostagent/token >/dev/null"
  printf '%s' "${SERVER}" | vmssh "${ip}" "sudo tee /etc/v01-hostagent/server >/dev/null"
  printf '%s' "${cm}" | vmssh "${ip}" "sudo tee /etc/v01-hostagent/name >/dev/null"
  printf '%s' "${RESOLVE}" | vmssh "${ip}" "sudo tee /etc/v01-hostagent/resolve >/dev/null"
  vmssh "${ip}" "sudo install -m 0755 /dev/stdin /usr/local/sbin/v01-hostagent.sh" <"${SPIKE}/s3/agent.sh"
  vmssh "${ip}" "sudo install -m 0755 /dev/stdin /usr/local/sbin/v01-cleanup.sh" <"${SPIKE}/manifests/files/v01-cleanup.sh"
  vmssh "${ip}" "sudo tee /etc/systemd/system/v01-hostagent.service >/dev/null" <<'EOF'
[Unit]
Description=v01 host agent prototype (outbound task polling)
After=network-online.target
[Service]
ExecStart=/usr/local/sbin/v01-hostagent.sh
Restart=always
[Install]
WantedBy=multi-user.target
EOF
  vmssh "${ip}" "sudo systemctl daemon-reload && sudo systemctl enable v01-hostagent && sudo systemctl restart v01-hostagent && sleep 4 && systemctl is-active v01-hostagent && sudo ss -tn | grep -c ':${RELAY_PORT}' || true"
  log "${name}（${ip}）：agent 已装，出站到 ${SERVER}"
done
