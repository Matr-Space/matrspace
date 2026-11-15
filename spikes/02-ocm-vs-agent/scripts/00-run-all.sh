#!/usr/bin/env bash
# 验证 2 的完整流程（在验证服务器上、本目录同步到 ~/validations/v02/spike 后执行）。
# 各步骤也可以单独跑；结果写进 ~/validations/v02/logs/。报告引用的日志编号与这里的步骤一一对应。
#
# 这是事后整理的顺序，与首轮实际运行有三处差别（复核意见 r02-03）：
#   1. 实际运行中有几步是分开手工执行、出错后重跑的。20a-rejoin-grpc-l4.log、23a-rejoin-singleton.log
#      是重跑时 09-unjoin.sh 与 06-join.sh 的输出；19-tenant-scale.keep.log 是 19 的一份副本，内容相同。
#   2. 首轮跑第 7 点（15-tenant-scale.sh）时还没有预先给 work agent 授 ResourceQuota 的写权限，
#      是运行到 T+644 秒时手工补的；现在的脚本开头已经预先授权，照本文件跑复现不出报告里那约 11 分钟的耽误。
#   3. 首轮第 7 点紧接在第 4 点第 2 轮之后、与它的观察窗口重叠（本文件里两步也是连着的）。
# 复核意见 r02-01 之后的补做（l7fp、l7gw 两种网关形态）在另一套集群上跑，见 30-review-round.sh。
source "$(dirname "$0")/env.sh"
S="$(dirname "$0")"
L="${LOG_DIR}"
H="${KUBE_DIR}/${HUB}.kubeconfig"

accept() { # 等 CSR 出现后由管理员接受
  for i in $(seq 1 60); do
    kc "${HUB}" get csr -l open-cluster-management.io/cluster-name="$1" 2>/dev/null | grep -q Pending && break; sleep 5
  done
  clusteradm accept --clusters "$1" --kubeconfig "${H}"
}

command -v clusteradm >/dev/null || "${S}/00-build-clusteradm.sh"
"${S}/01-clusters-up.sh"                    > "${L}/01-clusters-up.log" 2>&1
"${S}/02-gw-certs.sh"
docker pull -q "${GW_IMAGE}"
"${S}/03-gw.sh" l7
"${S}/04-probe-network.sh"                  > "${L}/04-probe-l7.log"
"${S}/05-ocm-hub.sh"                        > "${L}/05-ocm-hub.log" 2>&1
"${S}/03-gw.sh" l7                          # 拿到 gRPC CA 之后重启，带上 gRPC 路由
"${S}/07-addon-build.sh" "${M1}"

# A. 网关替身终结 TLS（判定第 1、2 点的形态）
"${S}/06-join.sh" "${M1}" csr && accept "${M1}"
sleep 120
"${S}/08b-agent-status.sh" "${M1}"          > "${L}/10-csr-l7-result.log" 2>&1
"${S}/08-creds.sh" "${M1}"                  > "${L}/08-creds-m1-csr-l7.log"
"${S}/09-unjoin.sh" "${M1}"
"${S}/03-gw.sh" l7
"${S}/06-join.sh" "${M1}" grpc && accept "${M1}"
sleep 60
{ "${S}/08b-agent-status.sh" "${M1}"; "${S}/08-creds.sh" "${M1}"; } > "${L}/11-grpc-l7-result.log" 2>&1
"${S}/10-addon-run.sh" "${M1}" "${L}/12-addon-grpc-l7.log"
"${S}/09-unjoin.sh" "${M1}"

# B. 对照组：网关替身按 SNI 四层直通
"${S}/03-gw.sh" l4
"${S}/04-probe-network.sh"                  > "${L}/04-probe-l4.log"
"${S}/06-join.sh" "${M1}" csr && accept "${M1}"
"${S}/10-addon-run.sh" "${M1}" "${L}/13-addon-csr-l4.log"
"${S}/08-creds.sh" "${M1}"                  > "${L}/14-creds-csr-l4.log"
{ "${S}/11-footprint.sh" "${M1}" "csr 驱动、空载"; "${S}/11-footprint.sh" "${HUB}" "hub、1 个成员"; } > "${L}/15-footprint-csr-idle.log"
"${S}/12-load-baseline.sh" "${M1}"          > "${L}/16-load-baseline.log" 2>&1
sleep 300
"${S}/11-footprint.sh" "${M1}" "csr 驱动、基准规模" > "${L}/15-footprint-csr-baseline.log"
"${S}/13-isolation.sh"                      > "${L}/17-isolation.log" 2>&1
GRACE=5m OBSERVE_MIN=15 "${S}/14-restore.sh" "${M1}" > "${L}/18-restore.log" 2>&1
GRACE=876000h OBSERVE_MIN=10 "${S}/14-restore.sh" "${M1}" > "${L}/18b-restore-no-evict.log" 2>&1
"${S}/15-tenant-scale.sh" "${M1}" 2000      > "${L}/19-tenant-scale.log" 2>&1
for w in $(kc "${HUB}" -n "${M1}" get manifestwork -l spike.v02.local/tenant -o name); do   # 撤下时保留成员上的对象，省去删除 2 万个对象
  kc "${HUB}" -n "${M1}" patch "${w}" --type=merge -p '{"spec":{"deleteOption":{"propagationPolicy":"Orphan"}}}' >/dev/null
done
"${S}/09-unjoin.sh" "${M1}"
"${S}/06-join.sh" "${M1}" grpc && accept "${M1}"
RESTART_MANAGER=1 "${S}/10-addon-run.sh" "${M1}" "${L}/20-addon-grpc-l4.log"
"${S}/08-creds.sh" "${M1}"                  > "${L}/21-creds-grpc-l4.log"
"${S}/11-footprint.sh" "${M1}" "grpc 驱动、默认模式" > "${L}/22-footprint-grpc.log"
"${S}/09-unjoin.sh" "${M1}"
SINGLETON=1 "${S}/06-join.sh" "${M1}" grpc && accept "${M1}"
RESTART_MANAGER=1 "${S}/10-addon-run.sh" "${M1}" "${L}/23-addon-grpc-singleton-l4.log"
"${S}/11-footprint.sh" "${M1}" "grpc 驱动、Singleton 模式" > "${L}/24-footprint-singleton.log"
"${S}/16-self-manage.sh"                    > "${L}/25-self-manage.log" 2>&1
"${S}/99-cleanup.sh"
