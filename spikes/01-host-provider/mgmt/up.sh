#!/usr/bin/env bash
# 在验证服务器上建管理用 kind 集群，装 Cluster API core、kubeadm 两个 provider 与 k0smotron 的
# infrastructure provider（RemoteMachine）。可以重复执行。
#
# 制品事先放进 $V01/repo/<provider>/<version>/（clusterctl 的本地仓库布局），
# sha256 与 GitHub release 公布的 digest 核对（见 fetch-check.sh）。
set -o errexit -o nounset -o pipefail
. "$(dirname "$0")/../env.sh"

# 1. docker 网络：kind 节点放在单独的 v01-kind 网络里，以便只为它放行到虚拟机网段的转发。
if ! docker network inspect "${MGMT_DOCKER_NET}" >/dev/null 2>&1; then
  docker network create --driver bridge --subnet 172.31.101.0/24 "${MGMT_DOCKER_NET}"
fi
SUBNET="$(docker network inspect "${MGMT_DOCKER_NET}" -f '{{(index .IPAM.Config 0).Subnet}}')"

# 2. 转发：libvirt 的 LIBVIRT_FWI 拒绝从别的网段新建到 matr-lab 的连接。只为 v01-kind → matr-lab
#    加一条放行（ACCEPT，不挡任何流量），放在 FORWARD 最前面。管理集群里的控制器要经它 SSH 到
#    虚拟机、访问工作负载集群的 apiserver（VIP）。
RULE=(-s "${SUBNET}" -d "${LAB_NET_CIDR}" -m comment --comment v01-kind-to-matr-lab -j ACCEPT)
if ! sudo iptables -C FORWARD "${RULE[@]}" 2>/dev/null; then
  sudo iptables -I FORWARD 1 "${RULE[@]}"
fi
sudo iptables -S FORWARD | head -n 3

# 3. kind 集群
cat >"${V01}/kind-v01-mgmt.yaml" <<EOF
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
name: ${MGMT_NAME}
networking:
  apiServerAddress: 127.0.0.1
  apiServerPort: ${MGMT_API_PORT}
nodes:
- role: control-plane
  image: ${KIND_NODE_IMAGE}
EOF
if ! kind get clusters 2>/dev/null | grep -qx "${MGMT_NAME}"; then
  KIND_EXPERIMENTAL_DOCKER_NETWORK="${MGMT_DOCKER_NET}" \
    kind create cluster --config "${V01}/kind-v01-mgmt.yaml" --kubeconfig "${KUBECONFIG}" --wait 120s
fi
kubectl get nodes -o wide

# 4. clusterctl 本地仓库
cat >"${V01}/clusterctl.yaml" <<EOF
providers:
  - name: cluster-api
    url: file://${V01}/repo/cluster-api/${CAPI_VERSION}/core-components.yaml
    type: CoreProvider
  - name: kubeadm
    url: file://${V01}/repo/bootstrap-kubeadm/${CAPI_VERSION}/bootstrap-components.yaml
    type: BootstrapProvider
  - name: kubeadm
    url: file://${V01}/repo/control-plane-kubeadm/${CAPI_VERSION}/control-plane-components.yaml
    type: ControlPlaneProvider
  - name: k0sproject-k0smotron
    url: file://${V01}/repo/infrastructure-k0sproject-k0smotron/${K0SMOTRON_VERSION}/infrastructure-components.yaml
    type: InfrastructureProvider
cert-manager:
  url: file://${V01}/repo/cert-manager/${CERT_MANAGER_VERSION}/cert-manager.yaml
  version: ${CERT_MANAGER_VERSION}
EOF

if ! kubectl get ns capi-system >/dev/null 2>&1; then
  clusterctl init --config "${V01}/clusterctl.yaml" \
    --core "cluster-api:${CAPI_VERSION}" \
    --bootstrap "kubeadm:${CAPI_VERSION}" \
    --control-plane "kubeadm:${CAPI_VERSION}" \
    --infrastructure "k0sproject-k0smotron:${K0SMOTRON_VERSION}" \
    --wait-providers 2>&1 | tee "${V01}/logs/clusterctl-init.log"
fi

kubectl get providers.clusterctl.cluster.x-k8s.io -A
kubectl get pods -A -o wide
kubectl get pods -A -o jsonpath='{range .items[*]}{range .status.containerStatuses[*]}{.image}{" "}{.imageID}{"\n"}{end}{end}' | sort -u
