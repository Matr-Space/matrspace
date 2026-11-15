#!/usr/bin/env bash
# 复核意见 r02-01 之后的补做（第二轮）。在一套新建的 v02-hub 与 v02-m1 上：
#   C. csr 驱动 + l7fp：网关替身终结 TLS，按 hub kube CA 校验证书，以 front-proxy 身份转交。
#      注册、ManifestWork（含平台 CRD 的状态反馈）、两个 addon、凭据核对、伪造请求头。
#   D. csr 驱动 + l7gw：hub 的 kube-apiserver-client 签发者改用另一个 CA（17-hub-signer.sh），
#      网关替身认证全部机器凭据（证书与网关自己发的引导令牌）后以 front-proxy 身份转交。同样几项。
# 结果写进 logs/3x-*.log。用法：30-review-round.sh（结束时清理全部资源）
source "$(dirname "$0")/env.sh"
S="$(dirname "$0")"
L="${LOG_DIR}"
H="${KUBE_DIR}/${HUB}.kubeconfig"

accept() {
  for i in $(seq 1 60); do
    kc "${HUB}" get csr -l open-cluster-management.io/cluster-name="$1" 2>/dev/null | grep -q Pending && break; sleep 5
  done
  clusteradm accept --clusters "$1" --kubeconfig "${H}"
}
wait_joined() {
  for i in $(seq 1 60); do
    j=$(kc "${HUB}" get managedcluster "$1" -o jsonpath='{.status.conditions[?(@.type=="ManagedClusterJoined")].status}' 2>/dev/null || true)
    a=$(kc "${HUB}" get managedcluster "$1" -o jsonpath='{.status.conditions[?(@.type=="ManagedClusterConditionAvailable")].status}' 2>/dev/null || true)
    [[ "${j}" == True && "${a}" == True ]] && { log "$1 Joined、Available（约 $((i*5)) 秒）"; return 0; }
    sleep 5
  done
  log "$1 5 分钟内没有 Joined/Available"
}
round() { # 形态 日志前缀编号...（已加入时传 JOINED=1 跳过加入）
  local mode="$1" n_status="$2" n_addon="$3" n_creds="$4" n_probe="$5"
  if [[ "${JOINED:-0}" != 1 ]]; then
    "${S}/03-gw.sh" "${mode}"
    "${S}/06-join.sh" "${M1}" csr && accept "${M1}"
    wait_joined "${M1}"
    sleep 30
  fi
  # 观察类步骤失败不中断后面的步骤
  "${S}/08b-agent-status.sh" "${M1}"            > "${L}/${n_status}-csr-${mode}-result.log" 2>&1 || true
  RESTART_MANAGER=1 "${S}/10-addon-run.sh" "${M1}" "${L}/${n_addon}-addon-csr-${mode}.log" || true
  "${S}/08-creds.sh" "${M1}"                    > "${L}/${n_creds}-creds-csr-${mode}.log" 2>&1 || true
  "${S}/18-gw-header-probe.sh" "${M1}"          > "${L}/${n_probe}-gw-header-probe-${mode}.log" 2>&1 || true
  { echo; echo "== addon 与 ManifestWork 之后再看一次"; "${S}/08b-agent-status.sh" "${M1}"; } \
                                                >> "${L}/${n_status}-csr-${mode}-result.log" 2>&1 || true
}

# FROM=C：集群与 OCM 已就绪、成员已按 l7fp 加入时，从 C 的观察步骤接着跑（首次运行在 08b 处因 pipefail 中断过）。
# FROM=D：C 已做完、成员已撤下时，从 D 接着跑（第二次运行在 17-hub-signer.sh 处因 docker cp 写不进 tmpfs 中断过）。
if [[ "${FROM:-}" == D ]]; then
  { echo "== 从 D 接着跑 $(date -u +%FT%TZ)"; uptime; } >> "${L}/30-env.log"
elif [[ "${FROM:-}" != C ]]; then
  { echo "== 开始 $(date -u +%FT%TZ)"; uptime; nproc; } > "${L}/30-env.log"
  "${S}/01-clusters-up.sh"                      > "${L}/30-clusters-up.log" 2>&1
  "${S}/02-gw-certs.sh"                         >> "${L}/30-clusters-up.log" 2>&1
  "${S}/03-gw.sh" l7
  "${S}/05-ocm-hub.sh"                          > "${L}/30-ocm-hub.log" 2>&1
  "${S}/07-addon-build.sh" "${M1}"              >> "${L}/30-ocm-hub.log" 2>&1
  round l7fp 31 32 33 34
else
  { echo "== 接着跑 C 的观察步骤 $(date -u +%FT%TZ)"; uptime; } >> "${L}/30-env.log"
  JOINED=1 round l7fp 31 32 33 34
fi
if [[ "${FROM:-}" != D ]]; then
  uptime >> "${L}/30-env.log"
  "${S}/09-unjoin.sh" "${M1}"                   >> "${L}/30-clusters-up.log" 2>&1
fi

# D
# 09-unjoin.sh 之后 klusterlet CR 还在，operator 会把 agent 命名空间重新建出来；先把它删干净再加入。
kc "${M1}" delete klusterlet klusterlet --wait=true --timeout=180s >/dev/null 2>&1 || true
kc "${M1}" delete ns open-cluster-management-agent open-cluster-management-agent-addon --wait=true --timeout=180s >/dev/null 2>&1 || true
"${S}/17-hub-signer.sh" split                   >> "${L}/35-hub-signer.log" 2>&1
round l7gw 36 37 38 39
{ echo "== 结束 $(date -u +%FT%TZ)"; uptime; } >> "${L}/30-env.log"

"${S}/99-cleanup.sh"                            > "${L}/30-cleanup.log" 2>&1
rm -f "${GW_TOKEN_FILE}" "${STATE_DIR}/hub-token" "${STATE_DIR}/join-command.txt" "${STATE_DIR}/gw/nginx.conf" \
  "${PKI_DIR}/fp-client.key" "${PKI_DIR}/apiclient-ca.key" "${STATE_DIR}/kcm.yaml" "${STATE_DIR}/kcm.yaml.orig"
rm -f "${KUBE_DIR}"/*.kubeconfig
log "补做结束"
