#!/bin/sh
# 第二段的 preKubeadmCommands（RemoteMachine 经 SSH 以 sudo 执行）。在第一段的基础上多做一件事：
# 按这台 Machine 应有的 Kubernetes 版本切换主机上的 kubeadm、kubelet、kubectl（/opt/v01/k8s/<版本>/）。
# RemoteMachine 不把 Machine.spec.version 传到主机，CABPK 的 join 数据里也没有版本，所以按角色取：
#  - 工作节点：KubeadmConfigTemplate 的 files 写下 /etc/v01/k8s-version（每个版本一个模板，换版本即换模板）；
#  - 首台控制面：init 配置里的 kubernetesVersion（CABPK 取自 Machine.spec.version）；
#  - 其余控制面：集群里 kubeadm-config 的 kubernetesVersion（KubeadmControlPlane 在 rollout 开始时把它改为
#    自己的 spec.version；kubeadm join 部署静态 Pod 用的也是它）。用 join 配置里的引导令牌读取，CA 按
#    caCertHashes 核对，与 kubeadm join 的发现过程相同。
#    这样控制面换版本不需要改 kubeadmConfigSpec（改了会让就地升级之后的 Machine 被判为过期，RFC 0004 §12.4）。
set -eu
export PATH=/usr/local/sbin:/usr/local/bin:${PATH}
VIP=10.70.1.5
INIT=/run/kubeadm/kubeadm.yaml
JOIN=/run/kubeadm/kubeadm-join-config.yaml
IFACE="$(ip -4 route show default | awk '{print $5; exit}')"
ADDR="$(ip -4 -o addr show dev "${IFACE}" scope global | awk '{print $4}' | cut -d/ -f1 | grep -vx "${VIP}" | head -n 1)"
for f in "${INIT}" "${JOIN}"; do
  if [ -f "${f}" ]; then sed -i "s#__V01_ADDR__#${ADDR}#g" "${f}"; fi
done

if [ -f /etc/v01/k8s-version ]; then
  WANT="$(cat /etc/v01/k8s-version)"
  SRC=file
elif [ -f "${INIT}" ]; then
  WANT="$(awk '$1=="kubernetesVersion:"{print $2; exit}' "${INIT}")"
  SRC=init
else
  EP="$(awk '$1=="apiServerEndpoint:"{print $2; exit}' "${JOIN}")"
  TOKEN="$(awk '$1=="token:"{print $2; exit}' "${JOIN}")"
  HASH="$(awk '$1=="caCertHashes:"{getline; print $2; exit}' "${JOIN}")"
  t="$(mktemp -d)"
  curl -fsSk "https://${EP}/api/v1/namespaces/kube-public/configmaps/cluster-info" -o "${t}/ci.json"
  grep -o 'certificate-authority-data: [A-Za-z0-9+/=]*' "${t}/ci.json" | head -n 1 | awk '{print $2}' | base64 -d >"${t}/ca.crt"
  GOT="sha256:$(openssl x509 -in "${t}/ca.crt" -noout -pubkey | openssl pkey -pubin -outform der | sha256sum | cut -d' ' -f1)"
  if [ "${GOT}" != "${HASH}" ]; then echo "cluster-info 的 CA 与 caCertHashes 不符" >&2; exit 1; fi
  curl -fsS --cacert "${t}/ca.crt" -H "Authorization: Bearer ${TOKEN}" \
    "https://${EP}/api/v1/namespaces/kube-system/configmaps/kubeadm-config" -o "${t}/kc.json"
  WANT="$(grep -o 'kubernetesVersion: v[0-9.]*' "${t}/kc.json" | head -n 1 | awk '{print $2}')"
  rm -rf "${t}"
  SRC=kubeadm-config
fi
[ -n "${WANT}" ] || { echo "取不到目标版本" >&2; exit 1; }
v01-use-k8s "${WANT}"

if [ -f /etc/v01/kube-vip.yaml ]; then
  sed -i "s#__V01_IFACE__#${IFACE}#g" /etc/v01/kube-vip.yaml
  if [ -f "${INIT}" ]; then
    # 首台控制面：kubeadm ≥ 1.29 在 init 完成前 admin.conf 没有权限，kube-vip 临时用 super-admin.conf
    mkdir -p /etc/kubernetes/manifests
    sed 's#path: /etc/kubernetes/admin.conf#path: /etc/kubernetes/super-admin.conf#' /etc/v01/kube-vip.yaml \
      >/etc/kubernetes/manifests/kube-vip.yaml
  fi
fi
echo "$(date -u +%FT%TZ) pre-kubeadm addr=${ADDR} iface=${IFACE} k8s=${WANT}（来源 ${SRC}）" >>/var/log/v01-bootstrap.log
