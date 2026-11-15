#!/usr/bin/env bash
# 开销基线用的成员集群 apiserver：仓库 envtest 资产里的 etcd 与 kube-apiserver（v1.37.0），直接以进程运行。
# 原计划用 kind 建 v03-member，但服务器上并行的 kind 集群已用满 inotify 实例（max_user_instances=512），
# 节点的 systemd 起不来；不改内核参数，改用这一做法。只监听 127.0.0.1:20342–20344。
# 用法：member.sh start|stop
set -euo pipefail
. "$(dirname "$0")/env.sh"
ASSETS=${ASSETS:-$HOME/src/matrspace/bin/k8s/1.37.0-linux-amd64}
M=$V03/member
case "${1:-start}" in
stop)
  # 先停 apiserver 再停 etcd：etcd 先没了，apiserver 的优雅退出会一直等下去。
  pkill -f "secure-port=20344" || true
  for _ in $(seq 1 20); do pgrep -f "secure-port=20344" >/dev/null || break; sleep 1; done
  pkill -9 -f "secure-port=20344" || true
  pkill -f "$M/etcd-data" || true
  exit 0 ;;
esac
mkdir -p "$M"
[[ -f $M/sa.key ]] || openssl genrsa -out "$M/sa.key" 2048 2>/dev/null
[[ -f $M/token ]] || head -c 24 /dev/urandom | base64 | tr -d '/+=' >"$M/token"
echo "$(cat "$M/token"),v03-admin,v03-admin,system:masters" >"$M/tokens.csv"
nohup "$ASSETS/etcd" --name v03 --data-dir "$M/etcd-data" \
  --listen-client-urls http://127.0.0.1:20342 --advertise-client-urls http://127.0.0.1:20342 \
  --listen-peer-urls http://127.0.0.1:20343 --initial-advertise-peer-urls http://127.0.0.1:20343 \
  --initial-cluster v03=http://127.0.0.1:20343 >"$M/etcd.log" 2>&1 &
sleep 2
nohup "$ASSETS/kube-apiserver" --bind-address=127.0.0.1 --secure-port=20344 \
  --etcd-servers=http://127.0.0.1:20342 --cert-dir="$M/certs" \
  --token-auth-file="$M/tokens.csv" --authorization-mode=RBAC \
  --service-account-key-file="$M/sa.key" --service-account-signing-key-file="$M/sa.key" \
  --service-account-issuer=https://v03-member.invalid --service-cluster-ip-range=10.96.0.0/16 \
  --disable-admission-plugins=ServiceAccount >"$M/apiserver.log" 2>&1 &
cat >"$V03/member.kubeconfig" <<K
apiVersion: v1
kind: Config
clusters:
- name: v03-member
  cluster:
    server: https://127.0.0.1:20344
    insecure-skip-tls-verify: true
users:
- name: v03-admin
  user:
    token: $(cat "$M/token")
contexts:
- name: v03
  context: {cluster: v03-member, user: v03-admin}
current-context: v03
K
for i in $(seq 1 60); do
  kubectl --kubeconfig "$V03/member.kubeconfig" get --raw /readyz >/dev/null 2>&1 && break; sleep 1
done
kubectl --kubeconfig "$V03/member.kubeconfig" get --raw /version | head -3
# 基线请求读的对象：default 命名空间里 50 个约 1 KiB 的 ConfigMap。
if ! kubectl --kubeconfig "$V03/member.kubeconfig" get cm cm-50 >/dev/null 2>&1; then
  for i in $(seq 1 50); do
    kubectl --kubeconfig "$V03/member.kubeconfig" create configmap cm-$i --from-literal=data="$(head -c 768 /dev/zero | tr '\0' x)" >/dev/null
  done
fi
echo member ready
