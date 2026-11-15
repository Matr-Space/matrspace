# 验证 2 的公共变量。各脚本 source 本文件。在验证服务器上运行。
# 集群、容器、网络名一律以 v02- 开头；宿主机端口只用 20200–20299（验证约定）。

set -o errexit
set -o nounset
set -o pipefail

export PATH="/usr/local/go/bin:${HOME}/validations/v02/bin:${PATH}"
export GOPROXY="https://goproxy.cn,direct" GOFLAGS="-mod=mod" GOWORK=off

V02_HOME="${V02_HOME:-${HOME}/validations/v02}"
SPIKE_DIR="${SPIKE_DIR:-${V02_HOME}/spike}"
KUBE_DIR="${V02_HOME}/kube"
LOG_DIR="${V02_HOME}/logs"
PKI_DIR="${V02_HOME}/pki"
STATE_DIR="${V02_HOME}/state"
mkdir -p "${KUBE_DIR}" "${LOG_DIR}" "${PKI_DIR}" "${STATE_DIR}"

# 两个互相隔离的 docker 网络：hub 一侧与成员一侧。只有网关替身 v02-gw 同时接在两边。
HUB_NET=v02-hubnet
HUB_SUBNET=172.31.200.0/24
MEM_NET=v02-memnet
MEM_SUBNET=172.31.201.0/24
GW_HUB_IP=172.31.200.250
GW_MEM_IP=172.31.201.250
GW_NAME=v02-gw
# 成员一侧经网关替身访问 OCM gRPC 服务时用的名字（成员集群的 CoreDNS 里把它解析到 GW_MEM_IP）。
GRPC_HOST=v02-grpc
# hub 上为 gRPC 服务另建的 NodePort（只在 hub 节点的容器网络里监听，不是宿主机端口）。
GRPC_NODEPORT=30290

HUB=v02-hub
M1=v02-m1
M2=v02-m2

# kind v0.33.0 发布说明里 Kubernetes 1.37 的节点镜像（与 matr-* 集群同一个，服务器上已有）。
KIND_NODE_IMAGE="kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5"

OCM_VERSION=v1.4.0
CLUSTER_PROXY_VERSION=v0.13.0

# 网关替身：现成的 nginx（官方 unprivileged 镜像，直接从 quay.io 按 digest 拉取）。
GW_IMAGE="quay.io/nginx/nginx-unprivileged:1.30.6-alpine@sha256:6b0610b60dff09248d642643a29393543a92eb355b00bbd1d12c7af562ef94c4"

# l7gw 形态下网关替身自己发给成员的引导令牌（只有网关替身认，hub 不认；02-gw-certs.sh 生成）。
GW_TOKEN_FILE="${STATE_DIR}/gw-token"

kc() { local c="$1"; shift; kubectl --kubeconfig "${KUBE_DIR}/${c}.kubeconfig" "$@"; }
log() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*"; }
node_ip() { docker inspect -f "{{(index .NetworkSettings.Networks \"$2\").IPAddress}}" "$1-control-plane"; }
