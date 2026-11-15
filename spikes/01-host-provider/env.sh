# 验证 1 第一段（安装与基本运维）的公共变量。在验证服务器上 source。
# 服务器地址、用户名不写在这里；本文件只用相对于 $V01 的路径。

V01="${V01:-$HOME/validations/v01}"
SPIKE="${V01}/spike"
export KUBECONFIG="${V01}/kubeconfig-mgmt"
export PATH="${V01}/bin:${PATH}"
export CLUSTERCTL_DISABLE_VERSIONCHECK=true
export GOPROXY=https://goproxy.cn,direct

# 管理集群
MGMT_NAME=v01-mgmt
MGMT_DOCKER_NET=v01-kind
MGMT_API_PORT=20100
KIND_NODE_IMAGE='kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5'

# 上游组件（来源与校验见报告“环境与版本”）
CAPI_VERSION=v1.14.4
K0SMOTRON_VERSION=v2.3.1
CERT_MANAGER_VERSION=v1.21.3

# 工作负载集群
K8S_VERSION="${K8S_VERSION:-v1.37.2}"
K8S_VERSIONS_STAGED="${K8S_VERSIONS_STAGED:-v1.36.6 v1.37.2}"
# 第二段（升级）另用 v1.35.10 作单控制面就地升级的测试起点（RFC 0004 §12.4 判定标准 2）
K8S_VERSIONS_EXTRA="v1.35.10"
CONTAINERD_VERSION=2.3.7
RUNC_VERSION=v1.4.4
CNI_PLUGINS_VERSION=v1.10.0
CRICTL_VERSION=v1.37.0
KUBE_VIP_IMAGE='ghcr.io/kube-vip/kube-vip:v1.3.1'
CALICO_VERSION=v3.33.0

# 虚拟机网络（hack/lab 的 matr-lab）
LAB_NET_CIDR=10.70.1.0/24
VIP=10.70.1.5
POD_CIDR=192.168.0.0/16
SVC_CIDR=10.96.0.0/12

# 平台入网专用的一把 SSH 密钥（只放在服务器的 v01 工作目录与管理集群的 Secret 里）
SSH_KEY="${V01}/keys/v01-capi_ed25519"
SSH_USER=matr

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*"; }
