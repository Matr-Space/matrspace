#!/usr/bin/env bash
# Copyright 2026 The MatrSpace Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# 对一个已装好的 hub 做端到端冒烟（v0.3.0-alpha.1 的验收脚本，也随离线包提供，安装后可再跑一次）。
# 只经网关，用浏览器同样的凭据（会话 cookie 加 CSRF 双重提交）走一遍：
#   登录 → userinfo → hub 平台资源（/apis）→ 建企业空间与项目 → 环境命名空间就绪 → 在环境里建 Deployment
#   → 列 Pod、看日志、扩缩 → 预期的拒绝（hub 系统命名空间不可写、Secret 全集群不可读、成员路径上的平台
#   API 组、缺 CSRF、外部 impersonation 头）→ 清理 → 登出后 401。
#
# 用法：hack/smoke-hub.sh --url https://<hub>:30443 --user admin --password-file <文件> [--cacert <ca.crt>]
#       [--connect-to <主机>:<端口>] [--image <镜像>] [--keep]
# --connect-to 把 --url 的主机与端口改连到别的地址（证书按 --url 的主机名校验），例如 kind 节点的地址。
# --image 是测试 Deployment 用的镜像，默认 registry.matrspace.invalid/matrspace/matr-apiserver 的同版本镜像
#   不合适（它不是长期运行的容器），所以默认用离线包里一定有的 pause 镜像。
# 依赖：bash、curl、grep、sed。不依赖 jq。

set -o errexit
set -o nounset
set -o pipefail

URL="" USER_NAME="admin" PASSWORD_FILE="" CACERT="" CONNECT_TO="" KEEP=0
IMAGE="registry.k8s.io/pause:3.10.2"
while [ $# -gt 0 ]; do
  case "$1" in
    --url) URL="$2"; shift 2 ;;
    --user) USER_NAME="$2"; shift 2 ;;
    --password-file) PASSWORD_FILE="$2"; shift 2 ;;
    --cacert) CACERT="$2"; shift 2 ;;
    --connect-to) CONNECT_TO="$2"; shift 2 ;;
    --image) IMAGE="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    -h | --help) sed -n '16,30p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done
[ -n "${URL}" ] && [ -n "${PASSWORD_FILE}" ] || { echo "需要 --url 与 --password-file" >&2; exit 2; }
URL="${URL%/}"

WORK="$(mktemp -d)"
trap 'rm -rf "${WORK}"' EXIT
JAR="${WORK}/cookies"
SUFFIX="$(date +%s | tail -c 6)"
WS="smoke${SUFFIX}"
PROJ="app"
ENV_NS="${WS}-${PROJ}-dev"
PASS=0 FAIL=0

curl_opts=(--silent --show-error --max-time 60 --cookie "${JAR}" --cookie-jar "${JAR}")
if [ -n "${CACERT}" ]; then curl_opts+=(--cacert "${CACERT}"); fi
if [ -n "${CONNECT_TO}" ]; then
  hostport="${URL#https://}"; hostport="${hostport%%/*}"
  curl_opts+=(--connect-to "${hostport}:${CONNECT_TO}")
fi

ok() { PASS=$((PASS + 1)); printf '  通过  %s\n' "$*"; }
bad() { FAIL=$((FAIL + 1)); printf '  失败  %s\n' "$*" >&2; }

csrf() { awk '$6 == "__Host-matr-csrf" {print $7}' "${JAR}" 2>/dev/null | tail -n 1; }

# req <方法> <路径> [请求体] [Content-Type]：输出响应体到 ${WORK}/body，返回状态码到标准输出。
req() {
  local method="$1" path="$2" body="${3:-}" ctype="${4:-application/json}"
  local args=("${curl_opts[@]}" -X "${method}" -o "${WORK}/body" -w '%{http_code}')
  if [ "${method}" != GET ]; then args+=(-H "X-CSRF-Token: $(csrf)"); fi
  if [ -n "${body}" ]; then args+=(-H "Content-Type: ${ctype}" --data-binary "${body}"); fi
  curl "${args[@]}" "${URL}${path}" || echo 000
}

expect() {
  local want="$1" desc="$2"; shift 2
  local got
  got="$(req "$@")"
  if [ "${got}" = "${want}" ]; then ok "${desc}（${got}）"; else bad "${desc}：期望 ${want}，得到 ${got} $(head -c 300 "${WORK}/body")"; fi
}

echo "== 登录"
code="$(curl "${curl_opts[@]}" -o /dev/null -w '%{http_code}' "${URL}/oauth/userinfo" || true)"
[ "${code}" = 401 ] && ok "未登录访问 userinfo 得 401" || bad "未登录 userinfo 得 ${code}"
code="$(curl "${curl_opts[@]}" -o "${WORK}/body" -w '%{http_code}' \
  --data-urlencode "username=${USER_NAME}" --data-urlencode "password@${PASSWORD_FILE}" \
  --data-urlencode "then=/console/" "${URL}/login" || true)"
# password@file 会带上文件末尾的换行：去掉换行再提交一次。
if [ "${code}" != 303 ]; then
  pw="$(head -n 1 "${PASSWORD_FILE}")"
  code="$(curl "${curl_opts[@]}" -o "${WORK}/body" -w '%{http_code}' \
    --data-urlencode "username=${USER_NAME}" --data-urlencode "password=${pw}" \
    --data-urlencode "then=/console/" "${URL}/login" || true)"
fi
[ "${code}" = 303 ] && ok "登录成功（303 到控制台）" || { bad "登录失败：${code}"; exit 1; }
[ -n "$(csrf)" ] && ok "种下了 CSRF cookie" || bad "没有 CSRF cookie"
expect 200 "userinfo" GET /oauth/userinfo
grep -q '"matr:global:platform-admin"' "${WORK}/body" && ok "userinfo 含平台管理员组" || bad "userinfo 不含平台管理员组：$(cat "${WORK}/body")"

echo "== hub 平台资源（/apis）"
expect 200 "列出平台集群" GET /apis/cluster.matrspace.com/v1alpha1/clusters
grep -Eq '"name": *"host"' "${WORK}/body" && ok "hub 已注册为平台集群 host" || bad "没有 host 集群"
expect 403 "白名单外的组不经 /apis" GET /apis/apps/v1/deployments
code="$(curl "${curl_opts[@]}" -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' \
  --data '{}' "${URL}/apis/tenant.matrspace.com/v1alpha1/workspaces" || true)"
[ "${code}" = 403 ] && ok "不带 CSRF 头的写被拒（403）" || bad "不带 CSRF 头的写得 ${code}"
code="$(curl "${curl_opts[@]}" -o /dev/null -w '%{http_code}' -H 'Impersonate-User: system:admin' \
  "${URL}/apis/cluster.matrspace.com/v1alpha1/clusters" || true)"
[ "${code}" = 400 ] && ok "外部 Impersonate-* 头被拒（400）" || bad "外部 Impersonate-* 头得 ${code}"

echo "== 企业空间与项目"
expect 201 "建企业空间 ${WS}" POST /apis/tenant.matrspace.com/v1alpha1/workspaces \
  "{\"apiVersion\":\"tenant.matrspace.com/v1alpha1\",\"kind\":\"Workspace\",\"metadata\":{\"name\":\"${WS}\"},\"spec\":{\"displayName\":\"冒烟\"}}"
for _ in $(seq 1 30); do
  [ "$(req GET "/apis/tenant.matrspace.com/v1alpha1/workspaces/${WS}")" = 200 ] && grep -Eq '"namespace": *"matr-ws-' "${WORK}/body" && break
  sleep 2
done
grep -Eq "\"namespace\": *\"matr-ws-${WS}\"" "${WORK}/body" && ok "企业空间命名空间就绪" || bad "企业空间没有就绪：$(head -c 300 "${WORK}/body")"
expect 201 "建项目 ${PROJ}" POST "/apis/tenant.matrspace.com/v1alpha1/namespaces/matr-ws-${WS}/projects" \
  "{\"apiVersion\":\"tenant.matrspace.com/v1alpha1\",\"kind\":\"Project\",\"metadata\":{\"name\":\"${PROJ}\",\"namespace\":\"matr-ws-${WS}\"},\"spec\":{\"environments\":[{\"name\":\"dev\",\"cluster\":\"host\"}]}}"
for _ in $(seq 1 30); do
  [ "$(req GET "/apis/tenant.matrspace.com/v1alpha1/namespaces/matr-ws-${WS}/projects/${PROJ}")" = 200 ] &&
    grep -Eq '"phase": *"Ready"' "${WORK}/body" && break
  sleep 2
done
grep -Eq '"phase": *"Ready"' "${WORK}/body" && ok "环境命名空间 ${ENV_NS} 就绪" || bad "环境没有就绪：$(head -c 400 "${WORK}/body")"

echo "== 集群 API（/clusters/host）"
expect 200 "集群版本" GET /clusters/host/version
expect 200 "列出命名空间" GET /clusters/host/api/v1/namespaces
expect 200 "列出全部 Pod（全集群只读）" GET /clusters/host/api/v1/pods
expect 403 "Secret 全集群不可读" GET /clusters/host/api/v1/secrets
expect 403 "hub 系统命名空间不可写" POST /clusters/host/api/v1/namespaces/kube-system/configmaps \
  '{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"smoke"}}'
expect 403 "成员路径上读平台 API 组被拒" GET /clusters/host/apis/iam.matrspace.com/v1alpha1/users
dep="{\"apiVersion\":\"apps/v1\",\"kind\":\"Deployment\",\"metadata\":{\"name\":\"smoke\",\"namespace\":\"${ENV_NS}\"},\"spec\":{\"replicas\":1,\"selector\":{\"matchLabels\":{\"app\":\"smoke\"}},\"template\":{\"metadata\":{\"labels\":{\"app\":\"smoke\"}},\"spec\":{\"automountServiceAccountToken\":false,\"securityContext\":{\"runAsNonRoot\":true,\"runAsUser\":65535,\"seccompProfile\":{\"type\":\"RuntimeDefault\"}},\"containers\":[{\"name\":\"main\",\"image\":\"${IMAGE}\",\"imagePullPolicy\":\"IfNotPresent\",\"securityContext\":{\"allowPrivilegeEscalation\":false,\"capabilities\":{\"drop\":[\"ALL\"]}}}]}}}}"
expect 201 "在环境里建 Deployment" POST "/clusters/host/apis/apps/v1/namespaces/${ENV_NS}/deployments" "${dep}"
expect 201 "在环境里建 ConfigMap" POST "/clusters/host/api/v1/namespaces/${ENV_NS}/configmaps" \
  '{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"smoke"},"data":{"k":"v"}}'
expect 200 "环境里的 Secret 可列" GET "/clusters/host/api/v1/namespaces/${ENV_NS}/secrets"
pod=""
for _ in $(seq 1 60); do
  req GET "/clusters/host/api/v1/namespaces/${ENV_NS}/pods?labelSelector=app%3Dsmoke" >/dev/null
  if grep -Eq '"phase": *"Running"' "${WORK}/body"; then
    pod="$(grep -Eo '"name": *"smoke-[a-z0-9-]*"' "${WORK}/body" | head -n 1 | sed -E 's/"name": *"//; s/"$//')"
    break
  fi
  sleep 3
done
[ -n "${pod}" ] && ok "Pod ${pod} 运行中" || bad "Pod 没有进入 Running：$(grep -Eo '"(reason|message)": *"[^"]*"' "${WORK}/body" | sort -u | head -5 | tr '\n' ' ')"
if [ -n "${pod}" ]; then
  expect 200 "看 Pod 日志" GET "/clusters/host/api/v1/namespaces/${ENV_NS}/pods/${pod}/log?tailLines=10"
fi
expect 200 "扩缩到 2 个副本" PATCH "/clusters/host/apis/apps/v1/namespaces/${ENV_NS}/deployments/smoke/scale" \
  '{"spec":{"replicas":2}}' application/merge-patch+json
grep -Eq '"replicas": *2' "${WORK}/body" && ok "scale 子资源返回 2 个副本" || bad "scale 返回：$(head -c 300 "${WORK}/body")"
# 带会话 cookie 的升级请求必须带同源的 Origin（RFC 0001 §5.5 第 5 点，LC-W7），否则网关先回 403、走不到这里要断言的桩。
code="$(curl "${curl_opts[@]}" --http1.1 -o /dev/null -w '%{http_code}' -H 'Connection: Upgrade' -H 'Upgrade: websocket' \
  -H "Origin: ${URL}" "${URL}/clusters/host/api/v1/namespaces/${ENV_NS}/pods/x/exec?command=sh" || true)"
[ "${code}" = 501 ] && ok "exec 在 alpha.1 明确返回 501" || bad "exec 得 ${code}"

if [ "${KEEP}" = 0 ]; then
  echo "== 清理"
  expect 200 "删除项目" DELETE "/apis/tenant.matrspace.com/v1alpha1/namespaces/matr-ws-${WS}/projects/${PROJ}"
  expect 200 "删除企业空间" DELETE "/apis/tenant.matrspace.com/v1alpha1/workspaces/${WS}"
fi

echo "== 登出"
expect 204 "登出" POST /logout
code="$(curl "${curl_opts[@]}" -o /dev/null -w '%{http_code}' "${URL}/oauth/userinfo" || true)"
[ "${code}" = 401 ] && ok "登出后 401" || bad "登出后得 ${code}"

echo
echo "通过 ${PASS} 项，失败 ${FAIL} 项"
[ "${FAIL}" = 0 ]
