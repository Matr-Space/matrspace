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

# 可观测扩展的两个 chart（charts/observability 与 charts/observability-cluster）的专项检查（obs §10.1 的 charts 行；
# 计划 §12.3 的 X2.4）。hack/verify-charts.sh 对每个 chart 做的通用检查（默认取值渲染失败、helm lint --strict、
# 没有 CRD）之外，这里核对“没有绕过网关的入口”（出口第 7 条）与组件 chart 契约（组件规格 §5.4）在渲染结果里成立：
#
#   1. 静态：LICENSE 副本与根目录相同；Chart.yaml 的 appVersion 与镜像 tag 一致；values.yaml 里没有平台注入的
#      matrspace 与 global（XK-36）；模板不用 lookup（XK-6）；hub 侧不生成随机口令，成员侧只在 secret.yaml 里生成。
#   2. 渲染结果（多组取值、两侧命名空间），逐个对象：
#      - 对象种类只在允许的集合里（没有 Namespace、CRD、Ingress、Gateway 路由、Webhook 等），对象集合与预期逐项相同；
#      - 命名空间内对象都在发布所在的命名空间，集群级对象不带命名空间（post-renderer 的 NamespaceViolation）；
#      - 每个对象与 Pod 模板都带 extension.matrspace.com/name: observability；
#      - Service 只有显式的 ClusterIP，没有 nodePort、externalIPs、LoadBalancer；
#      - Pod 不用主机网络、PID、IPC、主机端口、hostPath；restricted 的安全上下文（runAsNonRoot、RuntimeDefault、
#        不提权、丢弃全部能力、只读根文件系统）；
#      - 镜像一律是 <matrspace.imageRegistry>/<规范主机>/<路径>@sha256:<digest>，与预期逐字相同；拉取凭据取平台注入的；
#      - NetworkPolicy：有一条选中全部 Pod、没有放行规则的默认拒绝（hub 侧入站与出站，成员侧入站）；hub 侧唯一的
#        放行是网关命名空间里带网关标签的 Pod → 8428/TCP；任何策略都没有出站放行；
#      - RBAC 规则与绑定逐字相同（网关只对凭据 Secret 有 get；vmagent 没有 nodes/proxy、没有 Secret）；
#      - hub 侧不含 Secret（由引导钩子建，XK-6）；凭据、口令、authKey 都经 file:// 或 secretKeyRef 取自 Secret；
#      - 后端与 vmagent 的参数与按取值算出的预期逐项相同，同名标志只出现一次（Go 的 flag 包让后出现的覆盖前面的），
#        不覆盖 command、不设 env；后端带序列基数的上限（-storage.maxHourlySeries、-storage.maxDailySeries，S15）；
#      - vmagent 的 Pod 标签 app.kubernetes.io/instance: observability-cluster（gpu AM-6），写入中继的地址、受众与
#        令牌挂载，抓取配置的任务集合、honor_labels: false、命名空间过滤与按声明端口去重。
#   3. 取值的错误必须被模板自己拒绝（安装引擎跳过 values schema，组件 chart 契约第 9 条），有的用例还带
#      --skip-schema-validation 证明这一点；schema 拒绝未知的键。
#   4. Pod 模板逐次渲染相同（不随随机口令变化，RFC 0003 §12.3 第 4 条）；hub 侧整个渲染结果逐次相同。
#   5. 检查器自检：两份故意违规的清单（成员侧、hub 侧）必须被检查器逐条报出，证明上面的检查不是空转。
#
# 渲染结果的结构检查用 Helm 自己做：脚本在临时目录里生成一个只含检查模板的 chart（“检查器”），把渲染结果作为
# 文件交给它，它用 fromYaml 逐个对象核对，失败时一次报出全部问题。所以只依赖 helm 与 POSIX 工具，CI 的 Helm job
# 不必另装 yq 或 Python。
#
# 环境变量：
#   HELM                 helm 的路径，默认取 PATH 里的 helm（Helm 4）
#   MATR_CHART_OUT_DIR   渲染结果与检查器的目录；为空时用临时目录，结束时删除
#
# 由 make verify-observability-charts（mk/observability.mk）调用，它挂在 make verify-charts（CI 的 ci-helm）上。
# 兼容 macOS 自带的 bash 3.2。

set -o errexit
set -o nounset
set -o pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
HELM="${HELM:-helm}"
HUB_CHART="observability"
CLUSTER_CHART="observability-cluster"
HUB_NS="matr-ext-observability"
MEMBER_NS="matr-ext-observability"
HUB_CLUSTER_NS="matr-ext-observability-cluster"
REGISTRY="registry.invalid/matrspace/images"
MEMBER_RELAY="http://matr-agent-metrics.matr-system.svc:9440/api/v1/write"
HUB_RELAY="http://matr-metrics-relay.matr-platform.svc:9440/api/v1/write"

if ! command -v "${HELM}" >/dev/null 2>&1; then
  echo "错误：找不到 helm：${HELM}。请安装 Helm 4，或用环境变量 HELM 指定路径。" >&2
  exit 1
fi

OUT_BASE="${MATR_CHART_OUT_DIR:-}"
if [ -z "${OUT_BASE}" ]; then
  tmp_base="${TMPDIR:-/tmp}"
  OUT_BASE="$(mktemp -d "${tmp_base%/}/matr-obs-charts.XXXXXX")"
  trap 'rm -rf "${OUT_BASE}"' EXIT
else
  mkdir -p "${OUT_BASE}"
fi
OUT_DIR="${OUT_BASE}/observability"
rm -rf "${OUT_DIR}"
mkdir -p "${OUT_DIR}"

FAILURES=0
CHECKS=0

# report_failure <说明> [文件]：记一次失败，打印说明与文件内容（通常是 helm 的错误输出），继续往下检查。
report_failure() {
  FAILURES=$((FAILURES + 1))
  echo "  失败：$1" >&2
  if [ $# -ge 2 ] && [ -s "$2" ]; then
    sed 's/^/    | /' "$2" >&2
  fi
}

pass() {
  CHECKS=$((CHECKS + 1))
  echo "  通过：$1"
}

chart_dir() { echo "${ROOT_DIR}/charts/$1"; }

# values_image_field <chart> <键>：values.yaml 里 image.<键> 的值（顶层 image: 块里两格缩进的那一行）。
values_image_field() {
  awk -v key="$2:" '
    /^image:/ { in_image = 1; next }
    /^[^[:space:]#]/ { in_image = 0 }
    in_image && $1 == key { print $2; exit }
  ' "$(chart_dir "$1")/values.yaml"
}

# ---------------------------------------------------------------------------------------------------------------
# 1. 静态检查
# ---------------------------------------------------------------------------------------------------------------
echo "==> 静态检查"
for chart in "${HUB_CHART}" "${CLUSTER_CHART}"; do
  dir="$(chart_dir "${chart}")"
  if cmp -s "${ROOT_DIR}/LICENSE" "${dir}/LICENSE"; then
    pass "${chart}：LICENSE 与根目录相同（helm package 只打包本目录）"
  else
    report_failure "${chart}：缺少 LICENSE 副本，或与根目录的 LICENSE 不同"
  fi
  if [ -d "${dir}/crds" ] || [ -d "${dir}/charts" ]; then
    report_failure "${chart}：不应有 crds/ 或 charts/ 目录（本 chart 没有 CRD，也不带子 chart）"
  else
    pass "${chart}：没有 crds/ 与 charts/"
  fi
  if grep -qE '^(matrspace|global):' "${dir}/values.yaml"; then
    report_failure "${chart}：values.yaml 不应含 matrspace 或 global：它们由平台注入，不能有默认值（XK-1、XK-36；默认取值必须渲染失败）"
  else
    pass "${chart}：values.yaml 里没有平台注入的键"
  fi
  # lookup 的调用形式是 lookup "<apiVersion>" …（参数也可以是变量或括号）；注释里提到这个词不算。
  if grep -nE '(^|[^A-Za-z0-9_.$])lookup[[:space:]]+["$(]' "${dir}"/templates/* >"${OUT_DIR}/lookup.txt"; then
    report_failure "${chart}：模板不得调用 lookup（XK-6；组件 chart 契约第 9 条）" "${OUT_DIR}/lookup.txt"
  else
    pass "${chart}：模板不调用 lookup"
  fi
  app_version="$(sed -n 's/^appVersion:[[:space:]]*"\{0,1\}\([^"]*\)"\{0,1\}[[:space:]]*$/\1/p' "${dir}/Chart.yaml")"
  tag="$(values_image_field "${chart}" tag)"
  case "${tag}" in
    "${app_version}"-*) pass "${chart}：appVersion ${app_version} 与镜像 tag ${tag} 一致" ;;
    *) report_failure "${chart}：Chart.yaml 的 appVersion（${app_version}）与 values.yaml 的 image.tag（${tag}）不一致" ;;
  esac
  if grep -q '^apiVersion: v2$' "${dir}/Chart.yaml" && ! grep -q '^dependencies:' "${dir}/Chart.yaml"; then
    pass "${chart}：apiVersion v2，没有依赖"
  else
    report_failure "${chart}：Chart.yaml 必须是 apiVersion: v2 且没有 dependencies（组件 chart 契约第 1 条）"
  fi
done
hub_app="$(sed -n 's/^appVersion:[[:space:]]*"\{0,1\}\([^"]*\)"\{0,1\}[[:space:]]*$/\1/p' "$(chart_dir "${HUB_CHART}")/Chart.yaml")"
cluster_app="$(sed -n 's/^appVersion:[[:space:]]*"\{0,1\}\([^"]*\)"\{0,1\}[[:space:]]*$/\1/p' "$(chart_dir "${CLUSTER_CHART}")/Chart.yaml")"
if [ "${hub_app}" = "${cluster_app}" ]; then
  pass "两侧的上游版本相同（${hub_app}，决定 OB-1）"
else
  report_failure "两侧的上游版本不同：${HUB_CHART} ${hub_app}，${CLUSTER_CHART} ${cluster_app}"
fi
# hub 侧的口令与 authKey 一律由引导钩子建（XK-6），模板里不能生成任何随机值或密钥；成员侧只有 vmagent 的口令。
rand_re='\{\{[^}]*(randAlphaNum|randAlpha|randAscii|randNumeric|randBytes|uuidv4|genPrivateKey|genCA|genSelfSignedCert|genSignedCert|derivePassword)'
if grep -nE "${rand_re}" "$(chart_dir "${HUB_CHART}")"/templates/* >"${OUT_DIR}/rand-hub.txt"; then
  report_failure "${HUB_CHART}：模板不得生成随机值或密钥（凭据由引导钩子建，XK-6）" "${OUT_DIR}/rand-hub.txt"
else
  pass "${HUB_CHART}：模板不生成随机值或密钥"
fi
grep -lE "${rand_re}" "$(chart_dir "${CLUSTER_CHART}")"/templates/* 2>/dev/null | sed "s|^$(chart_dir "${CLUSTER_CHART}")/||" >"${OUT_DIR}/rand-cluster.txt" || true
if [ "$(cat "${OUT_DIR}/rand-cluster.txt")" = "templates/secret.yaml" ]; then
  pass "${CLUSTER_CHART}：随机值只在 templates/secret.yaml 里（vmagent 的口令）"
else
  report_failure "${CLUSTER_CHART}：随机值只应出现在 templates/secret.yaml 里" "${OUT_DIR}/rand-cluster.txt"
fi

# ---------------------------------------------------------------------------------------------------------------
# 2. 检查器：一个只含检查模板的 chart，读同目录下的 manifest.yaml（渲染结果），失败时用 fail 一次报出全部问题。
#    每条问题以 [标识] 开头，自检按标识核对。
# ---------------------------------------------------------------------------------------------------------------
CHECKER="${OUT_DIR}/checker"
mkdir -p "${CHECKER}/templates"
cat >"${CHECKER}/Chart.yaml" <<'EOF'
apiVersion: v2
name: matr-observability-chart-checker
description: hack/verify-observability-charts.sh 生成的检查器，只在临时目录里存在
version: 0.0.0
EOF
cat >"${CHECKER}/values.yaml" <<'EOF'
expect:
  chart: ""
  namespace: ""
  registry: ""
  image: ""
  pullSecret: ""
  objects: ""
  # hub 侧
  authSecret: ""
  adminKeysSecret: ""
  gatewayNamespace: ""
  gatewayServiceAccount: ""
  gatewayLabels: {}
  storageMode: ""
  node: ""
  # 主容器的参数，逐项相同（hub 侧是后端，成员侧是 vmagent）
  args: []
  # 成员侧
  relayURL: ""
  audience: ""
  tokenExpiration: 3600
  nsRegex: ""
  caFile: ""
EOF
cat >"${CHECKER}/templates/check.yaml" <<'EOF'
{{- $e := .Values.expect -}}
{{- $hubChart := eq $e.chart "observability" -}}
{{- $errs := list -}}
{{- $objs := list -}}
{{- range $i, $doc := splitList "\n---\n" (printf "\n%s\n" (.Files.Get "manifest.yaml")) -}}
{{- $o := fromYaml $doc -}}
{{- if hasKey $o "Error" -}}
{{- $errs = append $errs (printf "[yaml] 第 %d 段解析失败：%v" $i (get $o "Error")) -}}
{{- else if $o -}}
{{- $objs = append $objs $o -}}
{{- end -}}
{{- end -}}

{{- /* 允许的对象种类与作用域：本 chart 用到的就是全部。 */ -}}
{{- $scopes := dict "ServiceAccount" "ns" "Secret" "ns" "ConfigMap" "ns" "Service" "ns" "StatefulSet" "ns" "Deployment" "ns" "PersistentVolumeClaim" "ns" "NetworkPolicy" "ns" "Role" "ns" "RoleBinding" "ns" "PersistentVolume" "cluster" "ClusterRole" "cluster" "ClusterRoleBinding" "cluster" -}}
{{- $workloads := list "Deployment" "StatefulSet" "DaemonSet" "ReplicaSet" "ReplicationController" "Job" "CronJob" "Pod" -}}
{{- $imgRe := "^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]+)?/[^@:]+@sha256:[0-9a-f]{64}$" -}}
{{- if $e.registry -}}
{{- $imgRe = printf "^%s/[a-z0-9]([a-z0-9-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]+)?/[^@:]+@sha256:[0-9a-f]{64}$" (regexQuoteMeta $e.registry) -}}
{{- end -}}
{{- $ids := list -}}
{{- $images := list -}}
{{- $policies := list -}}
{{- $pods := list -}}

{{- range $o := $objs -}}
{{- $kind := toString (get $o "kind") -}}
{{- $md := get $o "metadata" | default dict -}}
{{- $name := toString (get $md "name") -}}
{{- $id := printf "%s/%s" $kind $name -}}
{{- $ids = append $ids $id -}}
{{- $spec := get $o "spec" | default dict -}}
{{- $scope := get $scopes $kind -}}
{{- $ns := toString (get $md "namespace") -}}
{{- if not $scope -}}
{{- $errs = append $errs (printf "[kind] %s：不允许的对象种类（Namespace、CRD、Ingress、Gateway 路由、Webhook 等一律不允许）" $id) -}}
{{- else if eq $scope "cluster" -}}
{{- if $ns }}{{ $errs = append $errs (printf "[namespace] %s：集群级对象不应带命名空间 %q" $id $ns) }}{{ end -}}
{{- else if ne $ns (toString $e.namespace) -}}
{{- $errs = append $errs (printf "[namespace] %s：命名空间是 %q，应当是发布所在的 %q（post-renderer 的 NamespaceViolation）" $id $ns (toString $e.namespace)) -}}
{{- end -}}
{{- if ne (toString (dig "labels" "extension.matrspace.com/name" "" $md)) "observability" -}}
{{- $errs = append $errs (printf "[label] %s：缺少标签 extension.matrspace.com/name: observability（RFC 0003 §12.3 第 3 条）" $id) -}}
{{- end -}}

{{- if eq $kind "Service" -}}
{{- if ne (toString (get $spec "type")) "ClusterIP" -}}
{{- $errs = append $errs (printf "[service-type] %s：类型是 %q，只允许显式的 ClusterIP（决定 OB-6）" $id (toString (get $spec "type"))) -}}
{{- end -}}
{{- range $k := list "externalIPs" "externalName" "loadBalancerIP" "loadBalancerSourceRanges" "loadBalancerClass" -}}
{{- if get $spec $k }}{{ $errs = append $errs (printf "[service-type] %s：不允许 %s" $id $k) }}{{ end -}}
{{- end -}}
{{- range $p := (get $spec "ports" | default list) -}}
{{- if get $p "nodePort" }}{{ $errs = append $errs (printf "[service-type] %s：不允许 nodePort" $id) }}{{ end -}}
{{- end -}}
{{- end -}}

{{- if has $kind $workloads -}}
{{- $tpl := get $spec "template" | default dict -}}
{{- if eq $kind "Pod" }}{{ $tpl = dict "metadata" $md "spec" $spec }}{{ end -}}
{{- if eq $kind "CronJob" }}{{ $tpl = dig "jobTemplate" "spec" "template" (dict) $spec }}{{ end -}}
{{- $pods = append $pods (dict "id" $id "kind" $kind "spec" (get $tpl "spec" | default dict) "labels" (dig "metadata" "labels" (dict) $tpl) "annotations" (dig "metadata" "annotations" (dict) $tpl)) -}}
{{- end -}}

{{- if eq $kind "NetworkPolicy" }}{{ $policies = append $policies (dict "id" $id "spec" $spec) }}{{ end -}}

{{- if eq $kind "Secret" -}}
{{- if $hubChart -}}
{{- $errs = append $errs (printf "[secret] %s：hub 侧不应含 Secret，凭据由引导钩子建（XK-6）" $id) -}}
{{- else if ne $name "observability-cluster-vmagent-auth" -}}
{{- $errs = append $errs (printf "[secret] %s：成员侧只应有 vmagent 的口令 Secret" $id) -}}
{{- else if not (dig "data" "password" "" $o) -}}
{{- $errs = append $errs (printf "[secret] %s：缺少键 password" $id) -}}
{{- end -}}
{{- end -}}

{{- /* RBAC：规则与绑定逐字比较（toJson 按键名排序）。 */ -}}
{{- if eq $kind "Role" "ClusterRole" -}}
{{- $want := "" -}}
{{- if and $hubChart (eq $id "Role/observability:gateway-backend-auth") -}}
{{- $want = toJson (list (dict "apiGroups" (list "") "resources" (list "secrets") "verbs" (list "get") "resourceNames" (list $e.authSecret))) -}}
{{- else if and (not $hubChart) (eq $id "ClusterRole/observability-cluster:vmagent") -}}
{{- $want = toJson (list (dict "apiGroups" (list "") "resources" (list "nodes") "verbs" (list "get" "list" "watch")) (dict "apiGroups" (list "") "resources" (list "nodes/metrics") "verbs" (list "get")) (dict "apiGroups" (list "") "resources" (list "pods") "verbs" (list "list" "watch"))) -}}
{{- end -}}
{{- if ne (toJson (get $o "rules")) $want -}}
{{- $errs = append $errs (printf "[rbac] %s：规则是 %s，应当是 %s" $id (toJson (get $o "rules")) $want) -}}
{{- end -}}
{{- end -}}
{{- if eq $kind "RoleBinding" "ClusterRoleBinding" -}}
{{- $want := "" -}}
{{- if and $hubChart (eq $id "RoleBinding/observability:gateway-backend-auth") -}}
{{- $want = toJson (dict "roleRef" (dict "apiGroup" "rbac.authorization.k8s.io" "kind" "Role" "name" "observability:gateway-backend-auth") "subjects" (list (dict "kind" "ServiceAccount" "name" $e.gatewayServiceAccount "namespace" $e.gatewayNamespace))) -}}
{{- else if and (not $hubChart) (eq $id "ClusterRoleBinding/observability-cluster:vmagent") -}}
{{- $want = toJson (dict "roleRef" (dict "apiGroup" "rbac.authorization.k8s.io" "kind" "ClusterRole" "name" "observability-cluster:vmagent") "subjects" (list (dict "kind" "ServiceAccount" "name" "observability-cluster-vmagent" "namespace" $e.namespace))) -}}
{{- end -}}
{{- $got := toJson (dict "roleRef" (get $o "roleRef") "subjects" (get $o "subjects")) -}}
{{- if ne $got $want -}}
{{- $errs = append $errs (printf "[rbac] %s：绑定是 %s，应当是 %s" $id $got $want) -}}
{{- end -}}
{{- end -}}

{{- /* hub 侧的存储：本地 PV 预先绑定本 chart 的 PVC，钉在给定节点上。 */ -}}
{{- if eq $id "PersistentVolume/observability-victoria-metrics" -}}
{{- $claim := toJson (dict "namespace" (dig "claimRef" "namespace" "" $spec) "name" (dig "claimRef" "name" "" $spec)) -}}
{{- if ne $claim (toJson (dict "namespace" $e.namespace "name" "observability-victoria-metrics")) -}}
{{- $errs = append $errs (printf "[storage] %s：claimRef 是 %s，必须预先绑定到本 chart 的 PVC" $id $claim) -}}
{{- end -}}
{{- if or (ne (toString (get $spec "persistentVolumeReclaimPolicy")) "Retain") (not (hasKey $spec "storageClassName")) (ne (toString (get $spec "storageClassName")) "") -}}
{{- $errs = append $errs (printf "[storage] %s：回收策略必须是 Retain，storageClassName 必须为空" $id) -}}
{{- end -}}
{{- $terms := dig "nodeAffinity" "required" "nodeSelectorTerms" (list) $spec -}}
{{- if ne (toJson $terms) (toJson (list (dict "matchExpressions" (list (dict "key" "kubernetes.io/hostname" "operator" "In" "values" (list $e.node)))))) -}}
{{- $errs = append $errs (printf "[storage] %s：nodeAffinity 必须只选节点 %q：%s" $id $e.node (toJson $terms)) -}}
{{- end -}}
{{- end -}}
{{- if eq $id "PersistentVolumeClaim/observability-victoria-metrics" -}}
{{- if and (eq $e.storageMode "localPV") (or (ne (toString (get $spec "volumeName")) "observability-victoria-metrics") (not (hasKey $spec "storageClassName")) (ne (toString (get $spec "storageClassName")) "")) -}}
{{- $errs = append $errs (printf "[storage] %s：localPV 模式下必须 volumeName 指向本 chart 的 PV、显式写空的 storageClassName（否则准入会补上默认的 StorageClass，绑不上本地 PV）" $id) -}}
{{- end -}}
{{- end -}}

{{- /* 成员侧的抓取配置（决定 OB-8）。 */ -}}
{{- if eq $id "ConfigMap/observability-cluster-vmagent-config" -}}
{{- $cfg := fromYaml (toString (dig "data" "scrape.yaml" "" $o)) -}}
{{- if hasKey $cfg "Error" }}{{ $errs = append $errs (printf "[scrape] %s：scrape.yaml 解析失败：%v" $id (get $cfg "Error")) }}{{ end -}}
{{- if or (hasKey $cfg "remote_write") (hasKey $cfg "scrape_config_files") -}}
{{- $errs = append $errs (printf "[scrape] %s：抓取配置里不应有 remote_write 或 scrape_config_files" $id) -}}
{{- end -}}
{{- $jobs := get $cfg "scrape_configs" | default list -}}
{{- $names := list -}}
{{- range $j := $jobs -}}
{{- $jn := toString (get $j "job_name") -}}
{{- $names = append $names $jn -}}
{{- if or (not (hasKey $j "honor_labels")) (ne (toString (get $j "honor_labels")) "false") -}}
{{- $errs = append $errs (printf "[scrape] 任务 %s：必须显式 honor_labels: false（不采信自报的标签）" $jn) -}}
{{- end -}}
{{- range $k := list "static_configs" "file_sd_configs" "http_sd_configs" "dns_sd_configs" "params" "proxy_url" -}}
{{- if hasKey $j $k }}{{ $errs = append $errs (printf "[scrape] 任务 %s：不应有 %s（只经 Kubernetes 服务发现抓集群内的目标）" $jn $k) }}{{ end -}}
{{- end -}}
{{- range $sd := (get $j "kubernetes_sd_configs" | default list) -}}
{{- if or (hasKey $sd "api_server") (hasKey $sd "kubeconfig_file") }}{{ $errs = append $errs (printf "[scrape] 任务 %s：服务发现只用集群内配置" $jn) }}{{ end -}}
{{- end -}}
{{- if hasPrefix "kubelet-" $jn -}}
{{- $tls := get $j "tls_config" | default dict -}}
{{- if or (ne (toString (get $j "scheme")) "https") (not (has (toString (get $j "metrics_path")) (list "/metrics/resource" "/metrics/cadvisor"))) (ne (toString (get $j "bearer_token_file")) "/var/run/secrets/kubernetes.io/serviceaccount/token") -}}
{{- $errs = append $errs (printf "[scrape] 任务 %s：kubelet 只经 https 抓 /metrics/resource 或 /metrics/cadvisor，用 vmagent 自己的 API 令牌" $jn) -}}
{{- end -}}
{{- if $e.caFile -}}
{{- if or (ne (toString (get $tls "ca_file")) $e.caFile) (hasKey $tls "insecure_skip_verify") }}{{ $errs = append $errs (printf "[scrape] 任务 %s：给了 kubelet.caFile 时必须用它校验：%s" $jn (toJson $tls)) }}{{ end -}}
{{- else if ne (toJson $tls) (toJson (dict "insecure_skip_verify" true)) -}}
{{- $errs = append $errs (printf "[scrape] 任务 %s：tls_config 是 %s" $jn (toJson $tls)) -}}
{{- end -}}
{{- end -}}
{{- if eq $jn "platform-pods" -}}
{{- $first := first (get $j "relabel_configs" | default (list (dict))) -}}
{{- if ne (toJson $first) (toJson (dict "source_labels" (list "__meta_kubernetes_namespace") "regex" $e.nsRegex "action" "keep")) -}}
{{- $errs = append $errs (printf "[scrape] 任务 platform-pods：第一条改写规则必须按命名空间 %q 保留目标：%s" $e.nsRegex (toJson $first)) -}}
{{- end -}}
{{- $annot := dict "source_labels" (list "__meta_kubernetes_pod_annotation_observability_matrspace_com_scrape") "regex" "true" "action" "keep" -}}
{{- $found := false -}}
{{- range $r := (get $j "relabel_configs" | default list) }}{{ if eq (toJson $r) (toJson $annot) }}{{ $found = true }}{{ end }}{{ end -}}
{{- if not $found -}}
{{- $errs = append $errs "[scrape] 任务 platform-pods：缺少按注解 observability.matrspace.com/scrape: \"true\" 保留目标的规则" -}}
{{- end -}}
{{- $sameport := dict "source_labels" (list "__meta_kubernetes_pod_annotation_observability_matrspace_com_port" "__meta_kubernetes_pod_container_port_number") "action" "keep_if_equal" -}}
{{- $found = false -}}
{{- range $r := (get $j "relabel_configs" | default list) }}{{ if eq (toJson $r) (toJson $sameport) }}{{ $found = true }}{{ end }}{{ end -}}
{{- if not $found -}}
{{- $errs = append $errs "[scrape] 任务 platform-pods：缺少只留声明端口等于注解端口的目标的规则（keep_if_equal；否则多端口的 Pod 出重复目标）" -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if ne (join " " $names) "kubelet-resource kubelet-cadvisor platform-pods" -}}
{{- $errs = append $errs (printf "[scrape] %s：抓取任务是 %v，应当是 kubelet-resource、kubelet-cadvisor、platform-pods" $id $names) -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- /* 工作负载。 */ -}}
{{- range $p := $pods -}}
{{- $id := $p.id -}}
{{- $ps := $p.spec -}}
{{- range $k := list "hostNetwork" "hostPID" "hostIPC" -}}
{{- if eq (toString (get $ps $k)) "true" }}{{ $errs = append $errs (printf "[host] %s：不允许 %s" $id $k) }}{{ end -}}
{{- end -}}
{{- range $v := (get $ps "volumes" | default list) -}}
{{- if hasKey $v "hostPath" }}{{ $errs = append $errs (printf "[host] %s：卷 %v 是 hostPath" $id (get $v "name")) }}{{ end -}}
{{- end -}}
{{- $psc := get $ps "securityContext" | default dict -}}
{{- if ne (toString (get $psc "runAsNonRoot")) "true" }}{{ $errs = append $errs (printf "[security] %s：Pod 必须 runAsNonRoot: true" $id) }}{{ end -}}
{{- if ne (toString (dig "seccompProfile" "type" "" $psc)) "RuntimeDefault" }}{{ $errs = append $errs (printf "[security] %s：Pod 的 seccompProfile 必须是 RuntimeDefault" $id) }}{{ end -}}
{{- if eq (toString (get $psc "runAsUser")) "0" }}{{ $errs = append $errs (printf "[security] %s：不允许 runAsUser: 0" $id) }}{{ end -}}
{{- if ne (toString (get $p.labels "extension.matrspace.com/name")) "observability" -}}
{{- $errs = append $errs (printf "[label] %s：Pod 模板缺少标签 extension.matrspace.com/name: observability" $id) -}}
{{- end -}}
{{- if $p.annotations -}}
{{- $errs = append $errs (printf "[template] %s：Pod 模板不应带注解（校验和之类会让 Pod 模板随渲染变化）：%s" $id (toJson $p.annotations)) -}}
{{- end -}}
{{- $wantSecrets := "null" -}}
{{- if $e.pullSecret }}{{ $wantSecrets = toJson (list (dict "name" $e.pullSecret)) }}{{ end -}}
{{- $gotSecrets := "null" -}}
{{- if hasKey $ps "imagePullSecrets" }}{{ $gotSecrets = toJson (get $ps "imagePullSecrets") }}{{ end -}}
{{- if ne $gotSecrets $wantSecrets -}}
{{- $errs = append $errs (printf "[pull-secret] %s：imagePullSecrets 是 %s，应当是平台注入的 %s" $id $gotSecrets $wantSecrets) -}}
{{- end -}}
{{- range $ck := list "initContainers" "containers" "ephemeralContainers" -}}
{{- range $c := (get $ps $ck | default list) -}}
{{- $cid := printf "%s 的容器 %v" $id (get $c "name") -}}
{{- $img := toString (get $c "image") -}}
{{- $images = append $images $img -}}
{{- if not (regexMatch $imgRe $img) -}}
{{- $errs = append $errs (printf "[image] %s：镜像 %q 不是 <matrspace.imageRegistry>/<规范主机>/<路径>@sha256:<digest>（组件 chart 契约第 3 条）" $cid $img) -}}
{{- end -}}
{{- range $port := (get $c "ports" | default list) -}}
{{- if hasKey $port "hostPort" }}{{ $errs = append $errs (printf "[host] %s：不允许 hostPort" $cid) }}{{ end -}}
{{- end -}}
{{- $sc := get $c "securityContext" | default dict -}}
{{- if ne (toString (get $sc "allowPrivilegeEscalation")) "false" }}{{ $errs = append $errs (printf "[security] %s：必须 allowPrivilegeEscalation: false" $cid) }}{{ end -}}
{{- if eq (toString (get $sc "privileged")) "true" }}{{ $errs = append $errs (printf "[security] %s：不允许 privileged" $cid) }}{{ end -}}
{{- if ne (toString (get $sc "readOnlyRootFilesystem")) "true" }}{{ $errs = append $errs (printf "[security] %s：必须 readOnlyRootFilesystem: true" $cid) }}{{ end -}}
{{- if not (has "ALL" (dig "capabilities" "drop" (list) $sc)) }}{{ $errs = append $errs (printf "[security] %s：必须丢弃全部能力（capabilities.drop: [ALL]）" $cid) }}{{ end -}}
{{- if dig "capabilities" "add" (list) $sc }}{{ $errs = append $errs (printf "[security] %s：不允许添加能力" $cid) }}{{ end -}}
{{- if eq (toString (get $sc "runAsUser")) "0" }}{{ $errs = append $errs (printf "[security] %s：不允许 runAsUser: 0" $cid) }}{{ end -}}
{{- end -}}
{{- end -}}

{{- $c := first (get $ps "containers" | default (list (dict))) -}}
{{- $args := get $c "args" | default list -}}
{{- $vols := dict -}}
{{- range $v := (get $ps "volumes" | default list) }}{{ $_ := set $vols (toString (get $v "name")) $v }}{{ end -}}
{{- $mounts := dict -}}
{{- range $m := (get $c "volumeMounts" | default list) }}{{ $_ := set $mounts (toString (get $m "mountPath")) (toString (get $m "name")) }}{{ end -}}

{{- /*
主容器的参数（hub 侧的后端、成员侧的 vmagent）：
- 参数列表与预期逐项相同（预期由脚本按取值算出）。只核对“必需的参数都在”不够：Go 的 flag 包让同名标志后出现的
  覆盖前面的（追加一个 -httpAuth.username= 就关掉后端的基本认证），-remoteWrite.url 每出现一次多一个写入目标
  （直写后端就绕过了写入代理盖 cluster_id）。
- 每个参数都是 -名字[=值] 的形式，同名标志只出现一次：单列出来是为了报错时直接指明是哪个标志。
- 不覆盖 command（换掉入口程序或在前面插参数），不设 env 与 envFrom（参数之外的输入；hub 侧的用户名曾经经
  环境变量展开，Secret 里一个空值就让后端关掉认证）。
- 只有这一个容器，没有 init 容器：同一镜像的第二个容器可以带任意参数（例如另一个 -remoteWrite.url），只核对
  第一个容器就漏掉了。
*/ -}}
{{- $argTag := "" -}}
{{- if eq $id "StatefulSet/observability-victoria-metrics" }}{{ $argTag = "backend" }}{{ end -}}
{{- if eq $id "Deployment/observability-cluster-vmagent" }}{{ $argTag = "collector" }}{{ end -}}
{{- if $argTag -}}
{{- $seen := dict -}}
{{- range $a := $args -}}
{{- if not (regexMatch "^-[A-Za-z][A-Za-z0-9._]*(=.*)?$" (toString $a)) -}}
{{- $errs = append $errs (printf "[%s] %s：参数 %q 不是 -名字[=值] 的形式" $argTag $id (toString $a)) -}}
{{- else -}}
{{- $fn := regexReplaceAll "^-([^=]*).*$" (toString $a) "${1}" -}}
{{- if hasKey $seen $fn -}}
{{- $errs = append $errs (printf "[%s] %s：标志 -%s 出现了不止一次（后出现的覆盖前面的；-remoteWrite.url 每出现一次多一个写入目标）" $argTag $id $fn) -}}
{{- end -}}
{{- $_ := set $seen $fn true -}}
{{- end -}}
{{- end -}}
{{- if ne (toJson $args) (toJson $e.args) -}}
{{- $errs = append $errs (printf "[%s] %s：参数是 %s，应当逐项是 %s" $argTag $id (toJson $args) (toJson $e.args)) -}}
{{- end -}}
{{- range $k := list "command" "env" "envFrom" -}}
{{- if hasKey $c $k }}{{ $errs = append $errs (printf "[%s] %s：主容器不应有 %s：%s" $argTag $id $k (toJson (get $c $k))) }}{{ end -}}
{{- end -}}
{{- if or (ne (len (get $ps "containers" | default list)) 1) (get $ps "initContainers") (get $ps "ephemeralContainers") -}}
{{- $errs = append $errs (printf "[%s] %s：Pod 必须只有一个容器、没有 init 容器" $argTag $id) -}}
{{- end -}}
{{- end -}}

{{- if eq $id "StatefulSet/observability-victoria-metrics" -}}
{{- if ne (toString (get $ps "automountServiceAccountToken")) "false" }}{{ $errs = append $errs (printf "[token] %s：后端不访问 Kubernetes API，不应挂载 ServiceAccount 令牌" $id) }}{{ end -}}
{{- range $a := list "-httpAuth.username=matr-gateway" "-httpAuth.password=file:///etc/vm-auth/password" "-deleteAuthKey=file:///etc/vm-keys/delete" "-snapshotAuthKey=file:///etc/vm-keys/snapshot" "-forceMergeAuthKey=file:///etc/vm-keys/forceMerge" "-search.resetCacheAuthKey=file:///etc/vm-keys/resetCache" "-httpListenAddr=:8428" "-storageDataPath=/storage" "-denyQueryTracing" "-maxLabelsPerTimeseries=40" -}}
{{- if not (has $a $args) }}{{ $errs = append $errs (printf "[backend] %s：缺少参数 %s" $id $a) }}{{ end -}}
{{- end -}}
{{- /* 序列基数的上限（S15）：后端是所有集群共用的，缺了它们一个集群就能撑满后端；取值随 values 变，这里只核对在不在且为正。 */ -}}
{{- range $f := list "-storage.maxHourlySeries" "-storage.maxDailySeries" -}}
{{- $found := false -}}
{{- range $a := $args }}{{ if regexMatch (printf "^%s=[1-9][0-9]*$" (replace "." "\\." $f)) (toString $a) }}{{ $found = true }}{{ end }}{{ end -}}
{{- if not $found }}{{ $errs = append $errs (printf "[backend] %s：缺少序列基数的上限 %s=<正整数>（S15）" $id $f) }}{{ end -}}
{{- end -}}
{{- $auth := get $vols (get $mounts "/etc/vm-auth" | default "") | default dict -}}
{{- if ne (toJson (get $auth "secret")) (toJson (dict "secretName" $e.authSecret "defaultMode" 288 "items" (list (dict "key" "password" "path" "password")))) -}}
{{- $errs = append $errs (printf "[backend] %s：/etc/vm-auth 必须是凭据 Secret 的 password（0440）：%s" $id (toJson $auth)) -}}
{{- end -}}
{{- $keys := get $vols (get $mounts "/etc/vm-keys" | default "") | default dict -}}
{{- if ne (toJson (get $keys "secret")) (toJson (dict "secretName" $e.adminKeysSecret "defaultMode" 288 "items" (list (dict "key" "delete" "path" "delete") (dict "key" "snapshot" "path" "snapshot") (dict "key" "forceMerge" "path" "forceMerge") (dict "key" "resetCache" "path" "resetCache")))) -}}
{{- $errs = append $errs (printf "[backend] %s：/etc/vm-keys 必须是 authKey Secret 的四个键（0440）：%s" $id (toJson $keys)) -}}
{{- end -}}
{{- $storage := get $vols (get $mounts "/storage" | default "") | default dict -}}
{{- if eq $e.storageMode "emptyDir" -}}
{{- if not (hasKey $storage "emptyDir") }}{{ $errs = append $errs (printf "[storage] %s：emptyDir 模式下 /storage 必须是 emptyDir" $id) }}{{ end -}}
{{- else if ne (toString (dig "persistentVolumeClaim" "claimName" "" $storage)) "observability-victoria-metrics" -}}
{{- $errs = append $errs (printf "[storage] %s：/storage 必须是本 chart 的 PVC" $id) -}}
{{- end -}}
{{- end -}}

{{- if eq $id "Deployment/observability-cluster-vmagent" -}}
{{- if or (ne (toString (get $p.labels "app.kubernetes.io/instance")) "observability-cluster") (ne (toString (get $p.labels "app.kubernetes.io/name")) "vmagent") -}}
{{- $errs = append $errs (printf "[am6] %s：Pod 标签必须有 app.kubernetes.io/instance: observability-cluster 与 app.kubernetes.io/name: vmagent（GPU 扩展的 NetworkPolicy 按它放行，gpu AM-6）：%s" $id (toJson $p.labels)) -}}
{{- end -}}
{{- if ne (toString (get $ps "automountServiceAccountToken")) "true" }}{{ $errs = append $errs (printf "[token] %s：服务发现要 API 令牌" $id) }}{{ end -}}
{{- range $a := list (printf "-remoteWrite.url=%s" $e.relayURL) "-remoteWrite.bearerTokenFile=/var/run/secrets/matrspace/relay/token" "-remoteWrite.forcePromProto=true" "-httpAuth.username=vmagent" "-httpAuth.password=file:///etc/vmagent-auth/password" "-promscrape.config=/etc/vmagent/scrape.yaml" -}}
{{- if not (has $a $args) }}{{ $errs = append $errs (printf "[collector] %s：缺少参数 %s" $id $a) }}{{ end -}}
{{- end -}}
{{- range $a := $args -}}
{{- if or (hasPrefix "-remoteWrite.label" $a) (hasPrefix "-remoteWrite.urlRelabelConfig" $a) (hasPrefix "-remoteWrite.basicAuth" $a) (hasPrefix "-remoteWrite.bearerToken=" $a) -}}
{{- $errs = append $errs (printf "[collector] %s：不应有参数 %s（集群身份由 hub 的写入代理盖上，凭据只用投射令牌）" $id $a) -}}
{{- end -}}
{{- end -}}
{{- $relay := get $vols (get $mounts "/var/run/secrets/matrspace/relay" | default "") | default dict -}}
{{- if ne (toJson (dig "projected" "sources" (list) $relay)) (toJson (list (dict "serviceAccountToken" (dict "audience" $e.audience "expirationSeconds" (int64 $e.tokenExpiration) "path" "token")))) -}}
{{- $errs = append $errs (printf "[collector] %s：/var/run/secrets/matrspace/relay 必须只有受众 %q 的投射令牌：%s" $id $e.audience (toJson $relay)) -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- /* 镜像：一律按 digest，且与预期逐字相同。 */ -}}
{{- if ne (toJson (uniq $images)) (toJson (list $e.image)) -}}
{{- $errs = append $errs (printf "[image] 镜像是 %s，应当只有 %q" (toJson (uniq $images)) $e.image) -}}
{{- end -}}

{{- /* NetworkPolicy（决定 OB-6）。 */ -}}
{{- $deny := list -}}
{{- $allow := list -}}
{{- range $np := $policies -}}
{{- $s := $np.spec -}}
{{- if get $s "egress" }}{{ $errs = append $errs (printf "[netpol] %s：不应有出站放行" $np.id) }}{{ end -}}
{{- if and (not (get $s "podSelector")) (not (get $s "ingress")) -}}
{{- $deny = append $deny $np -}}
{{- else -}}
{{- $allow = append $allow $np -}}
{{- end -}}
{{- end -}}
{{- $denyTypes := list "Ingress" -}}
{{- if $hubChart }}{{ $denyTypes = list "Ingress" "Egress" }}{{ end -}}
{{- if ne (len $deny) 1 -}}
{{- $errs = append $errs (printf "[netpol] 必须恰有一条选中全部 Pod、没有放行规则的默认拒绝，实际 %d 条" (len $deny)) -}}
{{- else if ne (toJson (get (first $deny).spec "policyTypes")) (toJson $denyTypes) -}}
{{- $errs = append $errs (printf "[netpol] %s：policyTypes 必须是 %s" (first $deny).id (toJson $denyTypes)) -}}
{{- end -}}
{{- if $hubChart -}}
{{- if ne (len $allow) 1 -}}
{{- $errs = append $errs (printf "[netpol] hub 侧必须恰有一条放行（网关 → 8428），实际 %d 条" (len $allow)) -}}
{{- else -}}
{{- $want := dict "podSelector" (dict "matchLabels" (dict "app.kubernetes.io/name" "victoria-metrics" "app.kubernetes.io/instance" "observability")) "policyTypes" (list "Ingress") "ingress" (list (dict "from" (list (dict "namespaceSelector" (dict "matchLabels" (dict "kubernetes.io/metadata.name" $e.gatewayNamespace)) "podSelector" (dict "matchLabels" $e.gatewayLabels))) "ports" (list (dict "port" 8428 "protocol" "TCP")))) -}}
{{- if ne (toJson (first $allow).spec) (toJson $want) -}}
{{- $errs = append $errs (printf "[netpol] %s：唯一的放行必须是网关 → 8428/TCP：%s，应当是 %s" (first $allow).id (toJson (first $allow).spec) (toJson $want)) -}}
{{- end -}}
{{- end -}}
{{- else if $allow -}}
{{- $errs = append $errs (printf "[netpol] 成员侧不应有放行规则：%v" $allow) -}}
{{- end -}}

{{- /* 对象集合逐项相同。 */ -}}
{{- if ne (join " " (sortAlpha $ids)) (toString $e.objects) -}}
{{- $errs = append $errs (printf "[objects] 对象是 %q，应当是 %q" (join " " (sortAlpha $ids)) (toString $e.objects)) -}}
{{- end -}}

{{- if $errs -}}
{{- fail (printf "渲染结果不符合要求：\n%s" (join "\n" $errs)) -}}
{{- end -}}

EOF

# run_checker <说明> <渲染结果> <chart 名> <命名空间> [--set-string|--set-json 参数 ...]：用检查器核对一份渲染结果。
run_checker() {
  local desc="$1" manifest="$2" chart="$3" ns="$4"
  shift 4
  cp "${manifest}" "${CHECKER}/manifest.yaml"
  if "${HELM}" template checker "${CHECKER}" --set-string "expect.chart=${chart}" --set-string "expect.namespace=${ns}" \
    "$@" >"${OUT_DIR}/checker.out" 2>"${OUT_DIR}/checker.err"; then
    pass "${desc}"
  else
    report_failure "${desc}" "${OUT_DIR}/checker.err"
  fi
}

# ---------------------------------------------------------------------------------------------------------------
# 3. 检查器自检：故意违规的清单必须逐条被报出。
# ---------------------------------------------------------------------------------------------------------------
echo "==> 检查器自检"
# json_list <项> ...：拼成 JSON 字符串数组，作为检查器的 expect.args。参数里不能有引号与反斜杠（本 chart 的参数
# 没有），有就直接报错，不去转义。
json_list() {
  local out="" a
  for a in "$@"; do
    case "${a}" in
      *'"'* | *'\'*)
        echo "错误：json_list 的参数里有引号或反斜杠：${a}" >&2
        exit 1
        ;;
    esac
    out="${out:+${out},}\"${a}\""
  done
  echo "[${out}]"
}

# 后端与 vmagent 的预期参数，逐项、按顺序（statefulset.yaml、deployment.yaml）。随取值变的只有这几个位置参数，
# 其余写死：模板里的参数改了，这里必须跟着改，检查器才会通过——这正是逐项核对的用意。
# hub_args <retentionPeriod> <search.maxQueryDuration> <search.maxConcurrentRequests> <search.maxUniqueTimeseries>
#          <search.maxPointsPerTimeseries> <maxInsertRequestSize> <cardinality.maxHourlySeries> <cardinality.maxDailySeries>
hub_args() {
  json_list -storageDataPath=/storage "-retentionPeriod=$1" -httpListenAddr=:8428 -httpAuth.username=matr-gateway \
    -httpAuth.password=file:///etc/vm-auth/password -deleteAuthKey=file:///etc/vm-keys/delete \
    -snapshotAuthKey=file:///etc/vm-keys/snapshot -forceMergeAuthKey=file:///etc/vm-keys/forceMerge \
    -search.resetCacheAuthKey=file:///etc/vm-keys/resetCache "-search.maxQueryDuration=$2" \
    "-search.maxConcurrentRequests=$3" "-search.maxUniqueTimeseries=$4" "-search.maxPointsPerTimeseries=$5" \
    -search.logSlowQueryDuration=10s "-maxInsertRequestSize=$6" -maxLabelsPerTimeseries=40 \
    "-storage.maxHourlySeries=$7" "-storage.maxDailySeries=$8" -denyQueryTracing -loggerFormat=json
}
# cluster_args <中继地址> <remoteWrite.flushInterval> <remoteWrite.maxBlockSize> <remoteWrite.maxDiskUsagePerURL>
cluster_args() {
  json_list -promscrape.config=/etc/vmagent/scrape.yaml -promscrape.configCheckInterval=30s "-remoteWrite.url=$1" \
    -remoteWrite.bearerTokenFile=/var/run/secrets/matrspace/relay/token -remoteWrite.forcePromProto=true \
    "-remoteWrite.flushInterval=$2" "-remoteWrite.maxBlockSize=$3" -remoteWrite.tmpDataPath=/tmp/vmagent \
    "-remoteWrite.maxDiskUsagePerURL=$4" -httpListenAddr=:8429 -httpAuth.username=vmagent \
    -httpAuth.password=file:///etc/vmagent-auth/password -loggerFormat=json
}
# values.yaml 的默认值与 ci/full-values.yaml 里的取值。
HUB_ARGS_DEFAULT="$(hub_args 15d 30s 8 100000 600 33554432 200000 600000)"
HUB_ARGS_FULL="$(hub_args 30d 45s 4 50000 1000 33554432 400000 1200000)"
CLUSTER_RW_DEFAULT="10s 2MiB 512MB"
CLUSTER_RW_FULL="5s 1MiB 256MB"

# selftest <说明> <清单> <chart 名> <标识 ...> -- <错误里应有的文字 ...> -- [检查器参数 ...]：
# 故意违规的清单必须被判为不通过，且每个标识与文字都出现在报错里。
selftest() {
  local desc="$1" manifest="$2" chart="$3" tags="" frags="" x
  shift 3
  while [ $# -gt 0 ] && [ "$1" != "--" ]; do tags="${tags} $1"; shift; done
  shift
  while [ $# -gt 0 ] && [ "$1" != "--" ]; do frags="${frags}${frags:+
}$1"; shift; done
  shift
  cp "${manifest}" "${CHECKER}/manifest.yaml"
  if "${HELM}" template checker "${CHECKER}" --set-string "expect.chart=${chart}" "$@" >/dev/null 2>"${OUT_DIR}/selftest.err"; then
    report_failure "检查器把故意违规的清单（${desc}）判为通过"
    return 0
  fi
  for x in ${tags}; do
    if grep -qF "[${x}]" "${OUT_DIR}/selftest.err"; then
      pass "检查器报出 [${x}]（${desc}）"
    else
      report_failure "检查器没有报出 [${x}]（${desc}）" "${OUT_DIR}/selftest.err"
    fi
  done
  while IFS= read -r x; do
    [ -n "${x}" ] || continue
    if grep -qF -- "${x}" "${OUT_DIR}/selftest.err"; then
      pass "检查器报出“${x}”（${desc}）"
    else
      report_failure "检查器没有报出“${x}”（${desc}）" "${OUT_DIR}/selftest.err"
    fi
  done <<EOF_FRAGS
${frags}
EOF_FRAGS
}

# 成员侧：vmagent 追加了直写后端的 -remoteWrite.url（绕过写入代理盖 cluster_id）与关掉认证的 -httpAuth.username=，
# 抓取配置采信自报标签、抓全部命名空间，另有一段坏的 YAML 与一个多余的 Secret。
cat >"${OUT_DIR}/bad.yaml" <<'EOF'
---
apiVersion: v1
kind: Namespace
metadata:
  name: matr-ext-observability
---
kind: [unterminated
---
apiVersion: v1
kind: Service
metadata:
  name: exposed
  namespace: matr-ext-observability
  labels:
    extension.matrspace.com/name: observability
spec:
  type: NodePort
  ports:
    - port: 8428
      nodePort: 30428
---
apiVersion: v1
kind: Secret
metadata:
  name: stolen-credentials
  namespace: matr-ext-observability
  labels:
    extension.matrspace.com/name: observability
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: observability-cluster-vmagent-config
  namespace: matr-ext-observability
  labels:
    extension.matrspace.com/name: observability
data:
  scrape.yaml: |
    scrape_configs:
      - job_name: platform-pods
        honor_labels: true
        kubernetes_sd_configs:
          - role: pod
        relabel_configs:
          - source_labels: [__meta_kubernetes_namespace]
            regex: ".*"
            action: keep
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: observability-cluster-vmagent
  namespace: default
spec:
  template:
    metadata:
      labels:
        app.kubernetes.io/instance: renamed
      annotations:
        checksum/config: abc
    spec:
      hostNetwork: true
      automountServiceAccountToken: false
      imagePullSecrets:
        - name: someone-elses-secret
      volumes:
        - name: host
          hostPath:
            path: /
      containers:
        - name: c
          image: docker.io/victoriametrics/vmagent:v1.158.0-scratch
          args:
            - -promscrape.config=/etc/vmagent/scrape.yaml
            - -promscrape.configCheckInterval=30s
            - -remoteWrite.url=http://matr-agent-metrics.matr-system.svc:9440/api/v1/write
            - -remoteWrite.bearerTokenFile=/var/run/secrets/matrspace/relay/token
            - -remoteWrite.forcePromProto=true
            - -remoteWrite.flushInterval=10s
            - -remoteWrite.maxBlockSize=2MiB
            - -remoteWrite.tmpDataPath=/tmp/vmagent
            - -remoteWrite.maxDiskUsagePerURL=512MB
            - -httpListenAddr=:8429
            - -httpAuth.username=vmagent
            - -httpAuth.password=file:///etc/vmagent-auth/password
            - -loggerFormat=json
            - -remoteWrite.url=http://observability-victoria-metrics.matr-ext-observability.svc:8428/api/v1/write
            - -httpAuth.username=
            - -remoteWrite.label=cluster_id=spoofed
          ports:
            - containerPort: 8429
              hostPort: 8429
          securityContext:
            privileged: true
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: allow-all
  namespace: matr-ext-observability
  labels:
    extension.matrspace.com/name: observability
spec:
  podSelector: {}
  egress:
    - {}
  ingress:
    - {}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: observability-cluster:vmagent
  labels:
    extension.matrspace.com/name: observability
rules:
  - apiGroups: [""]
    resources: ["nodes/proxy", "secrets"]
    verbs: ["*"]
EOF
# 写法与正确的渲染结果相同的部分（参数的前 13 项）不应被报出，被报出的是追加的三项。
selftest "成员侧" "${OUT_DIR}/bad.yaml" observability-cluster \
  yaml kind namespace label service-type host security image template pull-secret am6 token collector scrape secret netpol rbac objects -- \
  "标志 -remoteWrite.url 出现了不止一次" "标志 -httpAuth.username 出现了不止一次" "应当逐项是" \
  "任务 platform-pods：必须显式 honor_labels: false" "第一条改写规则必须按命名空间" "keep_if_equal" \
  "成员侧只应有 vmagent 的口令 Secret" -- \
  --set-string "expect.namespace=${MEMBER_NS}" --set-string "expect.registry=${REGISTRY}" \
  --set-string expect.image=x --set-string expect.objects=x --set-string "expect.relayURL=${MEMBER_RELAY}" \
  --set-string "expect.nsRegex=^(kube-system|matr-.*)$" \
  --set-json "expect.args=$(cluster_args "${MEMBER_RELAY}" ${CLUSTER_RW_DEFAULT})"

# hub 侧：后端带着引导钩子该建的 Secret，追加了关掉认证的 -httpAuth.username=，用户名取自环境变量（Secret 里的
# 空值会关掉认证），挂着 ServiceAccount 令牌，另有一个同镜像的容器；本地 PV 没有预先绑定。
cat >"${OUT_DIR}/bad-hub.yaml" <<'EOF'
---
apiVersion: v1
kind: Secret
metadata:
  name: observability-backend-auth
  namespace: matr-ext-observability
  labels:
    extension.matrspace.com/name: observability
---
apiVersion: v1
kind: PersistentVolume
metadata:
  name: observability-victoria-metrics
  labels:
    extension.matrspace.com/name: observability
spec:
  persistentVolumeReclaimPolicy: Delete
  local:
    path: /var/lib/matrspace/observability
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: observability-victoria-metrics
  namespace: matr-ext-observability
  labels:
    extension.matrspace.com/name: observability
spec:
  template:
    metadata:
      labels:
        extension.matrspace.com/name: observability
    spec:
      securityContext:
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: victoria-metrics
          image: registry.invalid/matrspace/images/docker.io/victoriametrics/victoria-metrics@sha256:0000000000000000000000000000000000000000000000000000000000000000
          args:
            - -storageDataPath=/storage
            - -retentionPeriod=15d
            - -httpListenAddr=:8428
            - -httpAuth.username=$(VM_HTTP_AUTH_USERNAME)
            - -httpAuth.password=file:///etc/vm-auth/password
            - -httpAuth.username=
          env:
            - name: VM_HTTP_AUTH_USERNAME
              valueFrom:
                secretKeyRef:
                  name: observability-backend-auth
                  key: username
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: ["ALL"]
        - name: sidecar
          image: registry.invalid/matrspace/images/docker.io/victoriametrics/victoria-metrics@sha256:0000000000000000000000000000000000000000000000000000000000000000
          args: ["-httpListenAddr=:8429"]
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: ["ALL"]
EOF
selftest "hub 侧" "${OUT_DIR}/bad-hub.yaml" observability secret storage token backend -- \
  "hub 侧不应含 Secret" "claimRef" "标志 -httpAuth.username 出现了不止一次" "缺少参数 -httpAuth.username=matr-gateway" \
  "缺少参数 -deleteAuthKey" "缺少序列基数的上限 -storage.maxHourlySeries" "缺少序列基数的上限 -storage.maxDailySeries" \
  "主容器不应有 env" "应当逐项是" "Pod 必须只有一个容器" -- \
  --set-string "expect.namespace=${HUB_NS}" --set-string "expect.registry=${REGISTRY}" \
  --set-string expect.image=x --set-string expect.objects=x --set-string expect.authSecret=observability-backend-auth \
  --set-string expect.adminKeysSecret=observability-admin-keys --set-string expect.storageMode=localPV \
  --set-string expect.node=hub-node-1 --set-json "expect.args=${HUB_ARGS_DEFAULT}"

# ---------------------------------------------------------------------------------------------------------------
# 4. 渲染结果
# ---------------------------------------------------------------------------------------------------------------
# render <输出名> <chart> <命名空间> [helm 参数 ...]：渲染到 ${OUT_DIR}/<输出名>.yaml，失败时记失败并返回 1。
render() {
  local name="$1" out="${OUT_DIR}/$1.yaml" chart="$2" ns="$3"
  shift 3
  if "${HELM}" template "${RELEASE_NAME:-${chart}}" "$(chart_dir "${chart}")" --namespace "${ns}" "$@" >"${out}" 2>"${out}.err"; then
    return 0
  fi
  report_failure "渲染 ${name} 失败" "${out}.err"
  return 1
}

hub_image() { local r="$1" ref; ref="$(values_image_field "${HUB_CHART}" repository)@$(values_image_field "${HUB_CHART}" digest)"; if [ -n "${r}" ]; then echo "${r}/${ref}"; else echo "${ref}"; fi; }
cluster_image() { local r="$1" ref; ref="$(values_image_field "${CLUSTER_CHART}" repository)@$(values_image_field "${CLUSTER_CHART}" digest)"; if [ -n "${r}" ]; then echo "${r}/${ref}"; else echo "${ref}"; fi; }

HUB_COMMON="NetworkPolicy/observability-backend-from-gateway NetworkPolicy/observability-default-deny"
HUB_RBAC="Role/observability:gateway-backend-auth RoleBinding/observability:gateway-backend-auth"
HUB_WORKLOAD="Service/observability-victoria-metrics ServiceAccount/observability-victoria-metrics StatefulSet/observability-victoria-metrics"
HUB_OBJECTS_LOCAL="${HUB_COMMON} PersistentVolume/observability-victoria-metrics PersistentVolumeClaim/observability-victoria-metrics ${HUB_RBAC} ${HUB_WORKLOAD}"
HUB_OBJECTS_SC="${HUB_COMMON} PersistentVolumeClaim/observability-victoria-metrics ${HUB_RBAC} ${HUB_WORKLOAD}"
HUB_OBJECTS_EMPTY="${HUB_COMMON} ${HUB_RBAC} ${HUB_WORKLOAD}"
CLUSTER_OBJECTS="ClusterRole/observability-cluster:vmagent ClusterRoleBinding/observability-cluster:vmagent ConfigMap/observability-cluster-vmagent-config Deployment/observability-cluster-vmagent NetworkPolicy/observability-cluster-default-deny Secret/observability-cluster-vmagent-auth ServiceAccount/observability-cluster-vmagent"
DEFAULT_GATEWAY_LABELS='{"app.kubernetes.io/name":"matr-apiserver"}'
NS_RE='^(kube-system|matr-.*)$'

# check_hub <输出名> <说明> <镜像仓库> <拉取凭据> <存储模式> <节点> <网关标签 JSON> <对象> <后端参数 JSON>
#           [helm 参数 ...]
check_hub() {
  local name="$1" desc="$2" registry="$3" pull="$4" mode="$5" node="$6" labels="$7" objects="$8" args="$9"
  shift 9
  render "${name}" "${HUB_CHART}" "${HUB_NS}" "$@" || return 0
  run_checker "${HUB_CHART}：${desc}" "${OUT_DIR}/${name}.yaml" "${HUB_CHART}" "${HUB_NS}" \
    --set-string "expect.registry=${registry}" --set-string "expect.image=$(hub_image "${registry}")" \
    --set-string "expect.pullSecret=${pull}" --set-string "expect.objects=${objects}" \
    --set-string expect.authSecret=observability-backend-auth --set-string expect.adminKeysSecret=observability-admin-keys \
    --set-string expect.gatewayNamespace=matr-platform --set-string expect.gatewayServiceAccount=matr-apiserver \
    --set-json "expect.gatewayLabels=${labels}" --set-string "expect.storageMode=${mode}" --set-string "expect.node=${node}" \
    --set-json "expect.args=${args}"
}

# check_cluster <输出名> <说明> <命名空间> <镜像仓库> <拉取凭据> <中继地址> <命名空间正则> <kubelet CA> <令牌有效期>
#               <remoteWrite 的三个取值（空格分隔）> [helm 参数 ...]
check_cluster() {
  local name="$1" desc="$2" ns="$3" registry="$4" pull="$5" relay="$6" nsre="$7" ca="$8" exp="$9" rw="${10}" args
  shift 10
  # shellcheck disable=SC2086 # rw 是空格分隔的三个取值
  args="$(cluster_args "${relay}" ${rw})"
  render "${name}" "${CLUSTER_CHART}" "${ns}" "$@" || return 0
  run_checker "${CLUSTER_CHART}：${desc}" "${OUT_DIR}/${name}.yaml" "${CLUSTER_CHART}" "${ns}" \
    --set-string "expect.registry=${registry}" --set-string "expect.image=$(cluster_image "${registry}")" \
    --set-string "expect.pullSecret=${pull}" --set-string "expect.objects=${CLUSTER_OBJECTS}" \
    --set-string "expect.relayURL=${relay}" --set-string expect.audience=matrspace.com/metrics-relay \
    --set-string "expect.nsRegex=${nsre}" --set-string "expect.caFile=${ca}" --set "expect.tokenExpiration=${exp}" \
    --set-json "expect.args=${args}"
}

HUB_CI="$(chart_dir "${HUB_CHART}")/ci"
CLUSTER_CI="$(chart_dir "${CLUSTER_CHART}")/ci"

echo "==> ${HUB_CHART}：渲染结果"
check_hub hub-minimal "最少取值（本地 PV）" "${REGISTRY}" "" localPV hub-node-1 "${DEFAULT_GATEWAY_LABELS}" "${HUB_OBJECTS_LOCAL}" \
  "${HUB_ARGS_DEFAULT}" -f "${HUB_CI}/minimal-values.yaml"
check_hub hub-storageclass "StorageClass 与拉取凭据" "registry.invalid:5000/matrspace/images" matr-registry-pull storageClass "" \
  "${DEFAULT_GATEWAY_LABELS}" "${HUB_OBJECTS_SC}" "${HUB_ARGS_DEFAULT}" -f "${HUB_CI}/storageclass-values.yaml"
check_hub hub-full "全部取值" "${REGISTRY}" matr-registry-pull localPV hub-node-1.example.invalid \
  '{"app.kubernetes.io/name":"matr-apiserver","app.kubernetes.io/part-of":"matrspace"}' "${HUB_OBJECTS_LOCAL}" \
  "${HUB_ARGS_FULL}" -f "${HUB_CI}/full-values.yaml"
check_hub hub-kind-dev "开发安装（规范名、emptyDir）" "" "" emptyDir "" "${DEFAULT_GATEWAY_LABELS}" "${HUB_OBJECTS_EMPTY}" \
  "${HUB_ARGS_DEFAULT}" -f "${HUB_CI}/kind-dev-values.yaml"
check_hub hub-skip-schema "跳过 schema（安装引擎的方式）" "${REGISTRY}" "" localPV hub-node-1 "${DEFAULT_GATEWAY_LABELS}" \
  "${HUB_OBJECTS_LOCAL}" "${HUB_ARGS_DEFAULT}" -f "${HUB_CI}/minimal-values.yaml" --skip-schema-validation
# 对象名、标签与选择器是契约（网关的后端地址、NetworkPolicy），不随发布名变化。
RELEASE_NAME=renamed check_hub hub-renamed "发布名不是 observability 时名字与标签不变" "${REGISTRY}" "" localPV hub-node-1 \
  "${DEFAULT_GATEWAY_LABELS}" "${HUB_OBJECTS_LOCAL}" "${HUB_ARGS_DEFAULT}" -f "${HUB_CI}/minimal-values.yaml"

echo "==> ${CLUSTER_CHART}：渲染结果"
check_cluster member-minimal "成员集群，最少取值" "${MEMBER_NS}" "${REGISTRY}" "" "${MEMBER_RELAY}" "${NS_RE}" "" 3600 \
  "${CLUSTER_RW_DEFAULT}" -f "${CLUSTER_CI}/minimal-values.yaml"
check_cluster member-full "成员集群，全部取值（自定义中继地址、校验 kubelet 证书）" "${MEMBER_NS}" \
  "registry.invalid:5000/matrspace/images" matr-registry-pull \
  "http://matr-agent-metrics.matr-system.svc.cluster.local:9440/api/v1/write" '^(kube-system|matr-system|matr-ext-.*)$' \
  /var/run/secrets/kubernetes.io/serviceaccount/ca.crt 7200 "${CLUSTER_RW_FULL}" -f "${CLUSTER_CI}/full-values.yaml"
check_cluster hub-cluster "hub 这个集群（-cluster 命名空间、类型 Hub）" "${HUB_CLUSTER_NS}" "${REGISTRY}" matr-registry-pull \
  "${HUB_RELAY}" "${NS_RE}" "" 3600 "${CLUSTER_RW_DEFAULT}" -f "${CLUSTER_CI}/minimal-values.yaml" --set matrspace.cluster.type=Hub \
  --set 'matrspace.imagePullSecrets[0].name=matr-registry-pull'
check_cluster hub-cluster-untyped "hub 这个集群（没有注入集群类型，按命名空间判断）" "${HUB_CLUSTER_NS}" "${REGISTRY}" "" \
  "${HUB_RELAY}" "${NS_RE}" "" 3600 "${CLUSTER_RW_DEFAULT}" -f "${CLUSTER_CI}/minimal-values.yaml"
check_cluster member-kind-dev "开发安装（规范名）" "${MEMBER_NS}" "" "" "${MEMBER_RELAY}" "${NS_RE}" "" 3600 \
  "${CLUSTER_RW_DEFAULT}" -f "${CLUSTER_CI}/kind-dev-values.yaml"
check_cluster member-skip-schema "跳过 schema（安装引擎的方式）" "${MEMBER_NS}" "${REGISTRY}" "" "${MEMBER_RELAY}" "${NS_RE}" "" 3600 \
  "${CLUSTER_RW_DEFAULT}" -f "${CLUSTER_CI}/minimal-values.yaml" --skip-schema-validation
# ServiceAccount 名（中继只放行它）与 Pod 标签 app.kubernetes.io/instance（gpu AM-6）不随发布名变化。
RELEASE_NAME=renamed check_cluster member-renamed "发布名不是 observability-cluster 时名字与标签不变" "${MEMBER_NS}" "${REGISTRY}" "" \
  "${MEMBER_RELAY}" "${NS_RE}" "" 3600 "${CLUSTER_RW_DEFAULT}" -f "${CLUSTER_CI}/minimal-values.yaml"

# ---------------------------------------------------------------------------------------------------------------
# 5. 错误的取值必须被拒绝
# ---------------------------------------------------------------------------------------------------------------
# expect_reject <说明> <错误输出里应有的文字> <chart> <命名空间> [helm 参数 ...]
expect_reject() {
  local desc="$1" want="$2" chart="$3" ns="$4" err="${OUT_DIR}/reject.err"
  shift 4
  if "${HELM}" template "${chart}" "$(chart_dir "${chart}")" --namespace "${ns}" "$@" >/dev/null 2>"${err}"; then
    report_failure "${chart}：${desc}：应当渲染失败，却渲染成功了"
  elif grep -qF -- "${want}" "${err}"; then
    pass "${chart}：拒绝${desc}"
  else
    report_failure "${chart}：${desc}：渲染失败了，但错误里没有“${want}”" "${err}"
  fi
}

H="${HUB_CHART}"
C="${CLUSTER_CHART}"
SKIP="--skip-schema-validation"
REG="matrspace.imageRegistry=${REGISTRY}"

echo "==> ${H}：错误的取值"
expect_reject "默认取值（没有平台注入的镜像仓库）" "必须由平台注入 matrspace.imageRegistry" "${H}" "${HUB_NS}"
expect_reject "平台块里没有 imageRegistry" "必须由平台注入 matrspace.imageRegistry" "${H}" "${HUB_NS}" \
  --set matrspace.bundle=observability --set storage.localPV.node=n1
expect_reject "localPV 没有节点名" "必须设置 storage.localPV.node" "${H}" "${HUB_NS}" --set "${REG}"
expect_reject "镜像仓库带协议" "matrspace.imageRegistry 必须形如" "${H}" "${HUB_NS}" \
  --set matrspace.imageRegistry=https://registry.invalid --set storage.localPV.node=n1
expect_reject "镜像仓库以斜杠结尾" "matrspace.imageRegistry 必须形如" "${H}" "${HUB_NS}" \
  --set matrspace.imageRegistry=registry.invalid/images/ --set storage.localPV.node=n1
expect_reject "digest 不完整（跳过 schema）" "image.digest 必须形如" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set image.digest=sha256:abc
expect_reject "按 tag 引用（跳过 schema）" "image.digest 必须形如" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set image.digest=
expect_reject "镜像名不带规范主机（跳过 schema）" "image.repository 必须是带规范主机的镜像名" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set image.repository=victoriametrics/victoria-metrics
expect_reject "未知的存储模式（跳过 schema）" "storage.mode 必须是" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.mode=hostPath
PATH_ERR="storage.localPV.path 必须是后端专用的数据目录"
expect_reject "本地 PV 的路径含 ..（跳过 schema）" "${PATH_ERR}" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set storage.localPV.path=/var/lib/matrspace/observability/../../etcd
# 本地 PV 等同 hostPath，kubelet 按 fsGroup 递归改组：系统目录与 /var/lib/matrspace 本身（镜像仓库的数据）都不行。
for bad_path in /etc/kubernetes/pki /var/lib/etcd /var/lib/kubelet /var/lib/matrspace /data /; do
  expect_reject "本地 PV 的路径是 ${bad_path}（跳过 schema）" "${PATH_ERR}" "${H}" "${HUB_NS}" ${SKIP} \
    --set "${REG}" --set storage.localPV.node=n1 --set "storage.localPV.path=${bad_path}"
done
expect_reject "本地 PV 的路径是系统目录（schema）" "storage/localPV/path" "${H}" "${HUB_NS}" \
  --set "${REG}" --set storage.localPV.node=n1 --set storage.localPV.path=/etc/kubernetes/pki
# 拉取策略直接写进容器字段：带换行的取值能注入任意字段（这里是 stdin、tty），安装引擎跳过 schema。
PULL_INJECT="$(printf 'IfNotPresent\n          stdin: true\n          tty: true')"
expect_reject "拉取策略带换行（跳过 schema）" "image.pullPolicy 必须是 Always、IfNotPresent 或 Never" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set-string "image.pullPolicy=${PULL_INJECT}"
expect_reject "节点名不是 DNS 子域名" "storage.localPV.node 必须是节点名" "${H}" "${HUB_NS}" \
  --set "${REG}" --set 'storage.localPV.node=n1 x'
expect_reject "网关的 Pod 标签为空（跳过 schema）" "gateway.podLabels 必须是非空的标签表" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set gateway.podLabels=null
expect_reject "凭据 Secret 名为空（跳过 schema）" "auth.existingSecret 必须是 Secret 名" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set auth.existingSecret=
expect_reject "保留期写法不对（跳过 schema）" "retentionPeriod 必须是数字加" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set retentionPeriod=15days
expect_reject "保留期短于 24h" "retentionPeriod 必须不短于 24h" "${H}" "${HUB_NS}" \
  --set "${REG}" --set storage.localPV.node=n1 --set retentionPeriod=12h
expect_reject "拉取凭据的形式不对（跳过 schema）" "matrspace.imagePullSecrets 的每一项必须形如" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set-json 'matrspace.imagePullSecrets=[{"nam":"x"}]'
# 序列基数的上限（S15）不能关掉：VictoriaMetrics 把 0 当作不设、-1 当作不限。
CARD_ERR="必须是 1 到 2147483647 之间的整数"
expect_reject "每小时的序列上限为 0（跳过 schema）" "cardinality.maxHourlySeries ${CARD_ERR}" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set cardinality.maxHourlySeries=0
expect_reject "每天的序列上限为 -1（跳过 schema）" "cardinality.maxDailySeries ${CARD_ERR}" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set cardinality.maxDailySeries=-1
expect_reject "序列上限不是整数（跳过 schema）" "cardinality.maxHourlySeries ${CARD_ERR}" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set-string cardinality.maxHourlySeries=unlimited
expect_reject "去掉序列上限（跳过 schema）" "cardinality 必须是含 maxHourlySeries 与 maxDailySeries 的表" "${H}" "${HUB_NS}" ${SKIP} \
  --set "${REG}" --set storage.localPV.node=n1 --set cardinality=null
expect_reject "每天的序列上限小于每小时的" "cardinality.maxDailySeries（100）必须不小于 cardinality.maxHourlySeries" "${H}" "${HUB_NS}" \
  --set "${REG}" --set storage.localPV.node=n1 --set cardinality.maxDailySeries=100
expect_reject "序列上限为 0（schema）" "cardinality/maxHourlySeries" "${H}" "${HUB_NS}" \
  --set "${REG}" --set storage.localPV.node=n1 --set cardinality.maxHourlySeries=0
expect_reject "未知的键（schema）" "bogus" "${H}" "${HUB_NS}" --set "${REG}" --set storage.localPV.node=n1 --set bogus=1
expect_reject "平台块里未知的键（schema）" "bogus" "${H}" "${HUB_NS}" --set "${REG}" --set storage.localPV.node=n1 \
  --set matrspace.bogus=1
expect_reject "Kubernetes 1.32" "kubeVersion" "${H}" "${HUB_NS}" --set "${REG}" --set storage.localPV.node=n1 \
  --kube-version 1.32.0

echo "==> ${C}：错误的取值"
expect_reject "默认取值（没有平台注入的镜像仓库）" "必须由平台注入 matrspace.imageRegistry" "${C}" "${MEMBER_NS}"
expect_reject "类型 Hub 却装在成员命名空间" "matrspace.cluster.type 为 Hub 时命名空间必须以 -cluster 结尾" "${C}" "${MEMBER_NS}" \
  --set "${REG}" --set matrspace.cluster.type=Hub
expect_reject "类型 Managed 却装在 -cluster 命名空间" "命名空间必须不以 -cluster 结尾" "${C}" "${HUB_CLUSTER_NS}" \
  --set "${REG}" --set matrspace.cluster.type=Managed
expect_reject "中继地址不是 /api/v1/write（跳过 schema）" "relay.url 必须形如" "${C}" "${MEMBER_NS}" ${SKIP} \
  --set "${REG}" --set relay.url=http://evil.invalid/api/v1/import
# 抓取范围按结构核对：每个分支以字面的 kube- 或 matr- 开头。下面这些都会匹配 <工作空间>-<项目>-<环境> 这样的
# 环境命名空间（或不加锚点、或分支不以平台前缀开头、或前缀后面紧跟量词）。
for bad_re in '.*' '.+-system' '^(kube-system|matr-.*|team-.*)$' '^(kube-system|matr-.*|[a-z]+-prod)$' \
  'kube-system|matr-.*|ws1-.*' '^(kube-system|matr-*)$' '^(kube-system|matr-(x|.*))$' '^(kube-system)$|.*'; do
  expect_reject "抓取范围 ${bad_re}（跳过 schema）" "platformNamespacesRegex 必须形如" "${C}" "${MEMBER_NS}" ${SKIP} \
    --set "${REG}" --set-string "platformNamespacesRegex=${bad_re}"
done
expect_reject "抓取范围包括租户命名空间（schema）" "platformNamespacesRegex" "${C}" "${MEMBER_NS}" \
  --set "${REG}" --set-string 'platformNamespacesRegex=^(kube-system|matr-.*|team-.*)$'
expect_reject "抓取范围的正则不合法" "error parsing regexp" "${C}" "${MEMBER_NS}" \
  --set "${REG}" --set-string 'platformNamespacesRegex=^(kube-[)$'
expect_reject "拉取策略带换行（跳过 schema）" "image.pullPolicy 必须是 Always、IfNotPresent 或 Never" "${C}" "${MEMBER_NS}" ${SKIP} \
  --set "${REG}" --set-string "image.pullPolicy=${PULL_INJECT}"
expect_reject "受众为空（跳过 schema）" "relay.audience 必须是非空的受众" "${C}" "${MEMBER_NS}" ${SKIP} \
  --set "${REG}" --set relay.audience=
expect_reject "令牌有效期太短（跳过 schema）" "relay.tokenExpirationSeconds 必须在 600 到 86400 之间" "${C}" "${MEMBER_NS}" ${SKIP} \
  --set "${REG}" --set relay.tokenExpirationSeconds=60
expect_reject "kubelet CA 是相对路径（跳过 schema）" "kubelet.caFile 必须是容器里不含 .. 的绝对路径" "${C}" "${MEMBER_NS}" ${SKIP} \
  --set "${REG}" --set kubelet.caFile=ca.crt
expect_reject "digest 不完整（跳过 schema）" "image.digest 必须形如" "${C}" "${MEMBER_NS}" ${SKIP} \
  --set "${REG}" --set image.digest=sha256:abc
expect_reject "未知的键（schema）" "bogus" "${C}" "${MEMBER_NS}" --set "${REG}" --set relay.bogus=1
expect_reject "Kubernetes 1.32" "kubeVersion" "${C}" "${MEMBER_NS}" --set "${REG}" --kube-version 1.32.0

# ---------------------------------------------------------------------------------------------------------------
# 6. 逐次渲染相同：Pod 模板不随随机口令变化；hub 侧整个渲染结果都不随渲染变化。
# ---------------------------------------------------------------------------------------------------------------
echo "==> 逐次渲染"
if render hub-again "${HUB_CHART}" "${HUB_NS}" -f "${HUB_CI}/minimal-values.yaml"; then
  if cmp -s "${OUT_DIR}/hub-minimal.yaml" "${OUT_DIR}/hub-again.yaml"; then
    pass "${HUB_CHART}：两次渲染逐字相同"
  else
    diff "${OUT_DIR}/hub-minimal.yaml" "${OUT_DIR}/hub-again.yaml" >"${OUT_DIR}/hub-again.diff" || true
    report_failure "${HUB_CHART}：两次渲染结果不同" "${OUT_DIR}/hub-again.diff"
  fi
fi
for i in 1 2; do
  render "member-deploy-${i}" "${CLUSTER_CHART}" "${MEMBER_NS}" -f "${CLUSTER_CI}/minimal-values.yaml" \
    --show-only templates/deployment.yaml --show-only templates/configmap.yaml || true
  render "member-secret-${i}" "${CLUSTER_CHART}" "${MEMBER_NS}" -f "${CLUSTER_CI}/minimal-values.yaml" \
    --show-only templates/secret.yaml || true
done
if cmp -s "${OUT_DIR}/member-deploy-1.yaml" "${OUT_DIR}/member-deploy-2.yaml"; then
  pass "${CLUSTER_CHART}：Deployment 与抓取配置逐次渲染相同（不随随机口令变化）"
else
  report_failure "${CLUSTER_CHART}：Deployment 或抓取配置随渲染变化"
fi
if cmp -s "${OUT_DIR}/member-secret-1.yaml" "${OUT_DIR}/member-secret-2.yaml"; then
  report_failure "${CLUSTER_CHART}：vmagent 的口令两次渲染相同，不是随机生成的"
else
  pass "${CLUSTER_CHART}：vmagent 的口令每次渲染随机生成（XK-6）"
fi

echo
if [ "${FAILURES}" -ne 0 ]; then
  echo "可观测 chart 检查失败：${FAILURES} 项失败，${CHECKS} 项通过。" >&2
  exit 1
fi
echo "可观测 chart 检查通过：${CHECKS} 项。"
