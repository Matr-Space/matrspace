#!/usr/bin/env bash
# 在 v02-hub 上装 OCM v1.4.0 的 cluster-manager，同时启用 csr 与 grpc 两种注册驱动。
# gRPC 服务按 hostname 方式暴露，主机名 v02-grpc（写进它的服务端证书）；另建一个 NodePort 供网关替身转发。
source "$(dirname "$0")/env.sh"

clusteradm init --kubeconfig "${KUBE_DIR}/${HUB}.kubeconfig" \
  --bundle-version "${OCM_VERSION#v}" \
  --registration-drivers csr,grpc \
  --grpc-server "${GRPC_HOST}" --grpc-endpoint-type hostname \
  --output-join-command-file "${STATE_DIR}/join-command.txt" \
  --wait 2>&1 | grep -v -i "token" || true
chmod 600 "${STATE_DIR}/join-command.txt"

log "等 cluster-manager 的各 Deployment 就绪"
for i in $(seq 1 60); do
  if kc "${HUB}" -n open-cluster-management-hub get deploy cluster-manager-grpc-server >/dev/null 2>&1; then break; fi
  sleep 5
done
kc "${HUB}" -n open-cluster-management-hub wait --for=condition=Available deploy --all --timeout=300s

# gRPC 服务的 NodePort（只在 hub 节点容器的网络里监听）。
sel=$(kc "${HUB}" -n open-cluster-management-hub get svc cluster-manager-grpc-server -o jsonpath='{.spec.selector}')
port=$(kc "${HUB}" -n open-cluster-management-hub get svc cluster-manager-grpc-server -o jsonpath='{.spec.ports[0].targetPort}')
python3 - "${sel}" "${port}" "${GRPC_NODEPORT}" > "${STATE_DIR}/grpc-nodeport.yaml" <<'PY'
import json, sys
sel = json.loads(sys.argv[1]); tp = sys.argv[2]; np = int(sys.argv[3])
tp = int(tp) if tp.isdigit() else tp
print(json.dumps({"apiVersion": "v1", "kind": "Service",
  "metadata": {"name": "v02-grpc-nodeport", "namespace": "open-cluster-management-hub"},
  "spec": {"type": "NodePort", "selector": sel,
           "ports": [{"name": "grpc", "port": 8090, "targetPort": tp, "nodePort": np}]}}))
PY
kc "${HUB}" apply -f "${STATE_DIR}/grpc-nodeport.yaml"

# gRPC 服务端证书的 CA（clusteradm join 默认也从这里取）。
kc "${HUB}" -n open-cluster-management-hub get cm ca-bundle-configmap -o jsonpath='{.data.ca-bundle\.crt}' \
  > "${PKI_DIR}/grpc-ca.crt"
# 引导令牌：clusteradm 默认用 hub 上 open-cluster-management 命名空间里 cluster-bootstrap 这个 ServiceAccount 的令牌。
clusteradm get token --kubeconfig "${KUBE_DIR}/${HUB}.kubeconfig" 2>/dev/null \
  | sed -n 's/.*--hub-token \([^ ]*\).*/\1/p' | head -1 > "${STATE_DIR}/hub-token"
chmod 600 "${STATE_DIR}/hub-token"
[[ -s "${STATE_DIR}/hub-token" ]] || { echo "没取到引导令牌" >&2; exit 1; }
log "hub 侧 OCM 就绪"
kc "${HUB}" -n open-cluster-management-hub get deploy,svc
