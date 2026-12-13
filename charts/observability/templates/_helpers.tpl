{{- /*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/ -}}
{{/*
公共模板。

对象名与 app.kubernetes.io/instance 是固定的，不随 release 名变化：后端的 Service 名写在网关的
--observability-backend-url 里，Pod 标签写在本 chart 的 NetworkPolicy 里，都是契约（obs §5.1、§6）。
发布名按 RFC 0003 §5.12 固定为 observability；用别的名字装时 NOTES 给出警告（helm lint 用的发布名不是它，
所以这里不能直接拒绝）。

安装引擎以 SkipSchemaValidation 运行（组件 chart 契约第 9 条），values.schema.json 只在用 Helm 命令行时起作用，
所以会影响安全与正确性的取值都在 observability.validate 里再校验一遍。所有校验失败的提示都含“必须”
（hack/verify-charts.sh 以此区分“按设计失败”与模板错误）。
*/}}

{{/* chart 标签值：<名>-<版本>。 */}}
{{- define "observability.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* 选择器标签：只放组件名与固定的 instance。选择器创建后不可变。 */}}
{{- define "observability.selectorLabels" -}}
app.kubernetes.io/name: victoria-metrics
app.kubernetes.io/instance: observability
{{- end -}}

{{/*
Pod 模板的标签：选择器标签加不随版本变化的几项。不放版本与 chart 标签：Pod 模板的哈希不随 chart 版本变，
阶段二接管同版本的发布时 Pod 不重建（RFC 0003 §12.3 第 4 条）。extension.matrspace.com/name 在 Pod 上也带
（RFC 0003 §12.3 第 3 条：所有对象）。
*/}}
{{- define "observability.podLabels" -}}
{{ include "observability.selectorLabels" . }}
app.kubernetes.io/component: metrics-backend
app.kubernetes.io/part-of: matrspace
extension.matrspace.com/name: observability
{{- end -}}

{{/* 顶层对象的全部标签。参数：dict "root" $ "name" <app.kubernetes.io/name>。 */}}
{{- define "observability.labels" -}}
app.kubernetes.io/name: {{ .name }}
app.kubernetes.io/instance: observability
app.kubernetes.io/component: metrics-backend
app.kubernetes.io/part-of: matrspace
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
helm.sh/chart: {{ include "observability.chart" .root }}
extension.matrspace.com/name: observability
{{- end -}}

{{/*
平台注入的镜像仓库地址（matrspace.imageRegistry，XK-1）。没有注入时渲染失败：不向公共仓库拉取，也不悄悄
换成别的仓库。空串只给开发安装用，得到规范名。地址的形式是 主机[:端口][/路径]，不带协议与结尾的斜杠，
否则拼出的镜像地址与阶段二的改写结果对不上（RFC 0003 §12.3 第 4 条）。
*/}}
{{- define "observability.imageRegistry" -}}
{{- if not (hasKey .Values "matrspace") -}}
{{- fail "必须由平台注入 matrspace.imageRegistry（matrctl hub extension install 或组件安装引擎注入；开发安装显式给空串，见 ci/kind-dev-values.yaml）" -}}
{{- end -}}
{{- $ms := .Values.matrspace -}}
{{- if not (kindIs "map" $ms) -}}
{{- fail "matrspace 必须是对象（由平台注入）" -}}
{{- end -}}
{{- if not (hasKey $ms "imageRegistry") -}}
{{- fail "必须由平台注入 matrspace.imageRegistry（开发安装显式给空串）" -}}
{{- end -}}
{{- $r := $ms.imageRegistry -}}
{{- if not (kindIs "string" $r) -}}
{{- fail "matrspace.imageRegistry 必须是字符串" -}}
{{- end -}}
{{- if and $r (not (regexMatch "^([A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*|\\[[0-9A-Fa-f:.]+\\])(:[0-9]+)?(/[a-z0-9]+(([._]|__|-+)[a-z0-9]+)*)*$" $r)) -}}
{{- fail (printf "matrspace.imageRegistry 必须形如 主机[:端口][/路径]，不带协议与结尾的斜杠：%q" $r) -}}
{{- end -}}
{{- $r -}}
{{- end -}}

{{/*
镜像引用：<imageRegistry>/<规范主机>/<路径>@sha256:<digest>，imageRegistry 为空时是规范名。只按 digest 引用，
tag 只作说明（组件 chart 契约第 3 条；post-renderer 按同一形式核对）。
*/}}
{{- define "observability.image" -}}
{{- $registry := include "observability.imageRegistry" . -}}
{{- $repo := .Values.image.repository -}}
{{- if not (regexMatch "^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]+)?(/[a-z0-9]+(([._]|__|-+)[a-z0-9]+)*)+$" (toString $repo)) -}}
{{- fail (printf "image.repository 必须是带规范主机的镜像名（例如 docker.io/victoriametrics/victoria-metrics）：%q" (toString $repo)) -}}
{{- end -}}
{{- if not (regexMatch "^sha256:[0-9a-f]{64}$" (toString .Values.image.digest)) -}}
{{- fail (printf "image.digest 必须形如 sha256:<64 位十六进制>（镜像一律按 digest 引用）：%q" (toString .Values.image.digest)) -}}
{{- end -}}
{{- if $registry -}}
{{- printf "%s/%s@%s" $registry $repo .Values.image.digest -}}
{{- else -}}
{{- printf "%s@%s" $repo .Values.image.digest -}}
{{- end -}}
{{- end -}}

{{/* Pod 的 imagePullSecrets：取平台注入的 matrspace.imagePullSecrets（组件 chart 契约第 5 条）；没有时不输出。 */}}
{{- define "observability.imagePullSecrets" -}}
{{- $ms := get .Values "matrspace" | default dict -}}
{{- $secrets := get $ms "imagePullSecrets" -}}
{{- if $secrets -}}
{{- if not (kindIs "slice" $secrets) -}}
{{- fail "matrspace.imagePullSecrets 必须是列表" -}}
{{- end -}}
imagePullSecrets:
{{- range $secrets }}
{{- if not (and (kindIs "map" .) (regexMatch "^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$" (toString (get . "name")))) }}
{{- fail (printf "matrspace.imagePullSecrets 的每一项必须形如 {name: <Secret 名>}：%v" .) }}
{{- end }}
  - name: {{ get . "name" | quote }}
{{- end }}
{{- end -}}
{{- end -}}

{{/*
取值校验。由 templates/validate.yaml 调用，不输出内容。校验的是会影响安全与正确性的取值：
- image.pullPolicy：只有三个取值。它直接写进容器字段，不校验时带换行的取值能给容器注入任意字段。
- storage：模式只有三种；localPV 必须给节点名与后端专用的数据目录（见下）；容量是合法的数量。
- auth：两个 Secret 名必须给出，否则 Pod 起不来而且看不出原因。
- gateway：NetworkPolicy 的放行只能落在内核命名空间里带标签的 Pod 上，空的标签选择器会放行整个命名空间。
- retentionPeriod 与 search.*：后端的命令行参数，写错时后端起不来。
*/}}
{{- define "observability.validate" -}}
{{- $_ := include "observability.image" . -}}
{{- if not (has (toString .Values.image.pullPolicy) (list "Always" "IfNotPresent" "Never")) -}}
{{- fail (printf "image.pullPolicy 必须是 Always、IfNotPresent 或 Never：%q" (toString .Values.image.pullPolicy)) -}}
{{- end -}}
{{- $dns1123 := "^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" -}}
{{- $subdomain := "^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$" -}}
{{- $quantity := "^[0-9]+(\\.[0-9]+)?(Ki|Mi|Gi|Ti|Pi|Ei|k|M|G|T|P|E)?$" -}}
{{- $st := .Values.storage -}}
{{- if not (has (toString $st.mode) (list "localPV" "storageClass" "emptyDir")) -}}
{{- fail (printf "storage.mode 必须是 localPV、storageClass 或 emptyDir：%q" (toString $st.mode)) -}}
{{- end -}}
{{- if not (regexMatch $quantity (toString $st.size)) -}}
{{- fail (printf "storage.size 必须是 Kubernetes 的数量写法（例如 20Gi）：%q" (toString $st.size)) -}}
{{- end -}}
{{- if eq $st.mode "localPV" -}}
{{- if not $st.localPV.node -}}
{{- fail "storage.mode 为 localPV 时必须设置 storage.localPV.node（数据目录所在节点的名字，例如 --set storage.localPV.node=$(hostname)）" -}}
{{- end -}}
{{- if not (regexMatch $subdomain (toString $st.localPV.node)) -}}
{{- fail (printf "storage.localPV.node 必须是节点名（小写的 DNS 子域名）：%q" (toString $st.localPV.node)) -}}
{{- end -}}
{{- /*
本地 PV 等同 hostPath，不受命名空间的 PSA restricted 约束；kubelet 挂载时还按 Pod 的 fsGroup（65534）把整个目录
递归改组并加上组的读写权限。路径写成 /etc/kubernetes/pki、/var/lib/etcd 之类，主机上的密钥与数据就会被改权限、
交给后端进程读。所以只接受后端专用的数据目录：默认的 /var/lib/matrspace/observability（及其下级；
/var/lib/matrspace 下另有镜像仓库的数据与防降级的状态文件，不能整个交出去），或单独的数据盘 /data/、/mnt/ 之下
至少一级。每段不以点开头（因此没有 . 与 ..），不以斜杠结尾。
*/ -}}
{{- $path := toString $st.localPV.path -}}
{{- $seg := "/[A-Za-z0-9_-][A-Za-z0-9._-]*" -}}
{{- if not (regexMatch (printf "^(/var/lib/matrspace/observability(%s)*|/(data|mnt)(%s)+)$" $seg $seg) $path) -}}
{{- fail (printf "storage.localPV.path 必须是后端专用的数据目录：/var/lib/matrspace/observability（或其下级），或 /data/、/mnt/ 之下至少一级；每段不以点开头：%q" $path) -}}
{{- end -}}
{{- end -}}
{{- if and (eq $st.mode "storageClass") $st.storageClassName (not (regexMatch $subdomain (toString $st.storageClassName))) -}}
{{- fail (printf "storage.storageClassName 必须是 StorageClass 名：%q" (toString $st.storageClassName)) -}}
{{- end -}}
{{- if not (regexMatch $subdomain (toString .Values.auth.existingSecret)) -}}
{{- fail (printf "auth.existingSecret 必须是 Secret 名（后端基本认证的凭据，键 username 与 password）：%q" (toString .Values.auth.existingSecret)) -}}
{{- end -}}
{{- if not (regexMatch $subdomain (toString .Values.auth.adminKeysSecret)) -}}
{{- fail (printf "auth.adminKeysSecret 必须是 Secret 名（四个管理端点的 authKey）：%q" (toString .Values.auth.adminKeysSecret)) -}}
{{- end -}}
{{- if not (regexMatch $dns1123 (toString .Values.gateway.namespace)) -}}
{{- fail (printf "gateway.namespace 必须是命名空间名：%q" (toString .Values.gateway.namespace)) -}}
{{- end -}}
{{- if not (regexMatch $subdomain (toString .Values.gateway.serviceAccount)) -}}
{{- fail (printf "gateway.serviceAccount 必须是 ServiceAccount 名：%q" (toString .Values.gateway.serviceAccount)) -}}
{{- end -}}
{{- if or (not (kindIs "map" .Values.gateway.podLabels)) (not .Values.gateway.podLabels) -}}
{{- fail "gateway.podLabels 必须是非空的标签表：空的选择器会让 NetworkPolicy 放行网关命名空间里的全部 Pod" -}}
{{- end -}}
{{- range $k, $v := .Values.gateway.podLabels -}}
{{- if not (regexMatch "^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$" $k) -}}
{{- fail (printf "gateway.podLabels 的键必须是标签名：%q" $k) -}}
{{- end -}}
{{- if or (not (kindIs "string" $v)) (not (regexMatch "^([A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?)?$" $v)) (gt (len $v) 63) -}}
{{- fail (printf "gateway.podLabels.%s 的值必须是标签值（字符串）：%v" $k $v) -}}
{{- end -}}
{{- end -}}
{{- $retention := toString .Values.retentionPeriod -}}
{{- if not (regexMatch "^[1-9][0-9]*[hdwy]?$" $retention) -}}
{{- fail (printf "retentionPeriod 必须是数字加 h、d、w、y（只写数字表示月），例如 15d：%q" $retention) -}}
{{- end -}}
{{- if and (hasSuffix "h" $retention) (lt (atoi (trimSuffix "h" $retention)) 24) -}}
{{- fail (printf "retentionPeriod 必须不短于 24h（VictoriaMetrics 的下限）：%q" $retention) -}}
{{- end -}}
{{- if not (regexMatch "^[1-9][0-9]*(ms|s|m|h)$" (toString .Values.search.maxQueryDuration)) -}}
{{- fail (printf "search.maxQueryDuration 必须是时长，例如 30s：%q" (toString .Values.search.maxQueryDuration)) -}}
{{- end -}}
{{- range $k := list "maxConcurrentRequests" "maxUniqueTimeseries" "maxPointsPerTimeseries" -}}
{{- if lt (int64 (get $.Values.search $k)) 1 -}}
{{- fail (printf "search.%s 必须是正整数" $k) -}}
{{- end -}}
{{- end -}}
{{- if lt (int64 .Values.maxInsertRequestSize) 1048576 -}}
{{- fail "maxInsertRequestSize 必须不小于 1048576（1 MiB）" -}}
{{- end -}}
{{- /*
序列基数的上限（S15）：后端是所有集群共用的，不能关掉。VictoriaMetrics 把 -1 当作 2147483647（等于不限），0 当作不设，
所以只接受 1 到 2147483647 之间的整数；每天的上限不小于每小时的（一天里的不同序列至少有一小时里的那么多）。
取值来自 values 文件时是 float64，来自 --set 时是 int64，都按整数核对。
*/ -}}
{{- $card := .Values.cardinality -}}
{{- if not (kindIs "map" $card) -}}
{{- fail "cardinality 必须是含 maxHourlySeries 与 maxDailySeries 的表（后端的序列基数上限）" -}}
{{- end -}}
{{- range $k := list "maxHourlySeries" "maxDailySeries" -}}
{{- $v := get $card $k -}}
{{- if or (not (or (kindIs "float64" $v) (kindIs "int64" $v) (kindIs "int" $v))) (lt (float64 $v) 1.0) (gt (float64 $v) 2147483647.0) (ne (float64 $v) (float64 (int64 $v))) -}}
{{- fail (printf "cardinality.%s 必须是 1 到 2147483647 之间的整数（后端是所有集群共用的，基数上限不能关掉）：%v" $k $v) -}}
{{- end -}}
{{- end -}}
{{- if lt (int64 $card.maxDailySeries) (int64 $card.maxHourlySeries) -}}
{{- fail (printf "cardinality.maxDailySeries（%v）必须不小于 cardinality.maxHourlySeries（%v）" $card.maxDailySeries $card.maxHourlySeries) -}}
{{- end -}}
{{- end -}}
