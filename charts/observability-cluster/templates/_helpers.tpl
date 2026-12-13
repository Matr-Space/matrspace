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

对象名、集群级 RBAC 的名字与 app.kubernetes.io/instance 是固定的，不随 release 名变化：
- 中继只放行 ServiceAccount observability-cluster-vmagent（internal/observability/relay），名字是契约；
- GPU 扩展的 NetworkPolicy 按 Pod 标签 app.kubernetes.io/instance: observability-cluster 放行 vmagent 抓取
  dcgm-exporter（gpu AM-6，GX-15；gpu 的 chart 测试 C-7 渲染本 chart 核对），这个标签必须保持不变。
发布名按 RFC 0003 §5.12 固定为 observability-cluster；用别的名字装时 NOTES 给出警告（helm lint 用的发布名不是它，
所以这里不能直接拒绝）。

安装引擎以 SkipSchemaValidation 运行（组件 chart 契约第 9 条），会影响安全与正确性的取值都在
observability-cluster.validate 里再校验一遍。所有校验失败的提示都含“必须”（hack/verify-charts.sh 以此区分
“按设计失败”与模板错误）。
*/}}

{{/* chart 标签值：<名>-<版本>。 */}}
{{- define "observability-cluster.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* 选择器标签：组件名与固定的 instance（gpu AM-6）。选择器创建后不可变。 */}}
{{- define "observability-cluster.selectorLabels" -}}
app.kubernetes.io/name: vmagent
app.kubernetes.io/instance: observability-cluster
{{- end -}}

{{/*
Pod 模板的标签：选择器标签加不随版本变化的几项。不放版本与 chart 标签：Pod 模板的哈希不随 chart 版本变，
阶段二接管同版本的发布时 Pod 不重建（RFC 0003 §12.3 第 4 条）。
*/}}
{{- define "observability-cluster.podLabels" -}}
{{ include "observability-cluster.selectorLabels" . }}
app.kubernetes.io/component: collector
app.kubernetes.io/part-of: matrspace
extension.matrspace.com/name: observability
{{- end -}}

{{/* 顶层对象的全部标签。 */}}
{{- define "observability-cluster.labels" -}}
{{ include "observability-cluster.selectorLabels" . }}
app.kubernetes.io/component: collector
app.kubernetes.io/part-of: matrspace
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ include "observability-cluster.chart" . }}
extension.matrspace.com/name: observability
{{- end -}}

{{/*
平台注入的镜像仓库地址（matrspace.imageRegistry，XK-1）。没有注入时渲染失败；空串只给开发安装用，得到规范名。
形式是 主机[:端口][/路径]，不带协议与结尾的斜杠（与 charts/observability 的同名助手一致）。
*/}}
{{- define "observability-cluster.imageRegistry" -}}
{{- if not (hasKey .Values "matrspace") -}}
{{- fail "必须由平台注入 matrspace.imageRegistry（组件安装引擎或 matrctl hub extension install 注入；开发安装显式给空串，见 ci/kind-dev-values.yaml）" -}}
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

{{/* 镜像引用：<imageRegistry>/<规范主机>/<路径>@sha256:<digest>，imageRegistry 为空时是规范名（组件 chart 契约第 3 条）。 */}}
{{- define "observability-cluster.image" -}}
{{- $registry := include "observability-cluster.imageRegistry" . -}}
{{- $repo := .Values.image.repository -}}
{{- if not (regexMatch "^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]+)?(/[a-z0-9]+(([._]|__|-+)[a-z0-9]+)*)+$" (toString $repo)) -}}
{{- fail (printf "image.repository 必须是带规范主机的镜像名（例如 docker.io/victoriametrics/vmagent）：%q" (toString $repo)) -}}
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
{{- define "observability-cluster.imagePullSecrets" -}}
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
hub 这个集群上的安装（RFC 0003 §5.12）：命名空间以 -cluster 结尾。平台注入了 matrspace.cluster.type 时两者
必须一致：hub 上装进 matr-ext-observability 会与 hub 侧后端的命名空间重合（那里出站全拒，vmagent 写不出去）；
成员上装进 -cluster 命名空间则中继地址指向不存在的 Service。输出 "true" 或空串。
*/}}
{{- define "observability-cluster.onHub" -}}
{{- $onHub := hasSuffix "-cluster" .Release.Namespace -}}
{{- $ms := get .Values "matrspace" | default dict -}}
{{- $cluster := get $ms "cluster" | default dict -}}
{{- $type := toString (get $cluster "type") -}}
{{- if and (eq $type "Hub") (not $onHub) -}}
{{- fail (printf "matrspace.cluster.type 为 Hub 时命名空间必须以 -cluster 结尾（hub 这个集群上是 matr-ext-observability-cluster，RFC 0003 §5.12），当前是 %s" .Release.Namespace) -}}
{{- end -}}
{{- if and $type (ne $type "Hub") $onHub -}}
{{- fail (printf "matrspace.cluster.type 为 %s 时命名空间必须不以 -cluster 结尾（成员集群上是 matr-ext-observability，RFC 0003 §5.12），当前是 %s" $type .Release.Namespace) -}}
{{- end -}}
{{- if $onHub }}true{{ end -}}
{{- end -}}

{{/* 指标中继的写入地址（relay.url，为空时按 observability-cluster.onHub 取默认值）。 */}}
{{- define "observability-cluster.relayURL" -}}
{{- $onHub := include "observability-cluster.onHub" . -}}
{{- $url := toString .Values.relay.url -}}
{{- if $url -}}
{{- if not (regexMatch "^https?://[A-Za-z0-9.-]+(:[0-9]+)?/api/v1/write$" $url) -}}
{{- fail (printf "relay.url 必须形如 http(s)://<主机>[:端口]/api/v1/write（中继只收这一个路径）：%q" $url) -}}
{{- end -}}
{{- $url -}}
{{- else if $onHub -}}
http://matr-metrics-relay.matr-platform.svc:9440/api/v1/write
{{- else -}}
http://matr-agent-metrics.matr-system.svc:9440/api/v1/write
{{- end -}}
{{- end -}}

{{/*
取值校验。由 templates/validate.yaml 调用，不输出内容。
- 镜像、中继地址与命名空间的一致性见上面的助手。
- relay.audience：与中继约定的受众，空串会让令牌带上 apiserver 的默认受众，能拿去访问 Kubernetes API。
- image.pullPolicy：只有三个取值。它直接写进容器字段，不校验时带换行的取值能给容器注入任意字段（包括 command
  与多余的 -remoteWrite.url）。
- platformNamespacesRegex：抓取范围的边界（决定 OB-8），按结构核对（见下），不按几个样例名试。
- 其余是 vmagent 的命令行参数，写错时 vmagent 起不来。
*/}}
{{- define "observability-cluster.validate" -}}
{{- $_ := include "observability-cluster.image" . -}}
{{- if not (has (toString .Values.image.pullPolicy) (list "Always" "IfNotPresent" "Never")) -}}
{{- fail (printf "image.pullPolicy 必须是 Always、IfNotPresent 或 Never：%q" (toString .Values.image.pullPolicy)) -}}
{{- end -}}
{{- $_ := include "observability-cluster.relayURL" . -}}
{{- if not (regexMatch "^[A-Za-z0-9]([A-Za-z0-9._/:-]*[A-Za-z0-9])?$" (toString .Values.relay.audience)) -}}
{{- fail (printf "relay.audience 必须是非空的受众（与中继的 --metrics-relay-audience 一致）：%q" (toString .Values.relay.audience)) -}}
{{- end -}}
{{- $exp := int64 .Values.relay.tokenExpirationSeconds -}}
{{- if or (lt $exp 600) (gt $exp 86400) -}}
{{- fail "relay.tokenExpirationSeconds 必须在 600 到 86400 之间（Kubernetes 投射令牌的下限是 600 秒）" -}}
{{- end -}}
{{- /*
抓取范围按结构核对：整个正则必须是 ^(甲|乙|…)$，每个分支都以字面的 kube- 或 matr- 开头，紧跟的字符不是量词
（matr-* 会匹配 matrix-…），分支内没有 |、( 与 )（不能再嵌一层分支或标志）。环境命名空间默认是
<工作空间>-<项目>-<环境>，只排除 matr-、kube- 两个前缀（平台的 ReservedNamespace，总体设计 4.3），所以只有
这样的正则保证不抓租户的 Pod。按几个样例名试是不够的：^(kube-system|matr-.*|team-.*)$ 就能混过去。
mustRegexMatch 另核对它能编译（例如方括号不配对）。
*/ -}}
{{- $re := toString .Values.platformNamespacesRegex -}}
{{- $branch := "(kube-|matr-)([^|()*+?{][^|()]*)?" -}}
{{- if not (regexMatch (printf "^\\^\\(%s(\\|%s)*\\)\\$$" $branch $branch) $re) -}}
{{- fail (printf "platformNamespacesRegex 必须形如 ^(kube-…|matr-…)$：每个分支以字面的 kube- 或 matr- 开头、紧跟的不是量词，分支内没有 |、( 与 )，这样才只匹配平台命名空间、不抓租户的 Pod（决定 OB-8）：%q" $re) -}}
{{- end -}}
{{- $_ := mustRegexMatch $re "kube-system" -}}
{{- if not (regexMatch "^[1-9][0-9]*(ms|s|m|h)$" (toString .Values.scrapeInterval)) -}}
{{- fail (printf "scrapeInterval 必须是时长，例如 30s：%q" (toString .Values.scrapeInterval)) -}}
{{- end -}}
{{- $ca := toString .Values.kubelet.caFile -}}
{{- if and $ca (or (not (regexMatch "^/[A-Za-z0-9._/-]+$" $ca)) (regexMatch "(^|/)\\.\\.(/|$)" $ca)) -}}
{{- fail (printf "kubelet.caFile 必须是容器里不含 .. 的绝对路径：%q" $ca) -}}
{{- end -}}
{{- if not (regexMatch "^[1-9][0-9]*(ms|s|m|h)$" (toString .Values.remoteWrite.flushInterval)) -}}
{{- fail (printf "remoteWrite.flushInterval 必须是时长，例如 10s：%q" (toString .Values.remoteWrite.flushInterval)) -}}
{{- end -}}
{{- range $k := list "maxBlockSize" "maxDiskUsagePerURL" -}}
{{- if not (regexMatch "^[1-9][0-9]*(KB|MB|GB|KiB|MiB|GiB)?$" (toString (get $.Values.remoteWrite $k))) -}}
{{- fail (printf "remoteWrite.%s 必须是字节数（可带 KB、MB、GB、KiB、MiB、GiB）：%q" $k (toString (get $.Values.remoteWrite $k))) -}}
{{- end -}}
{{- end -}}
{{- if not (regexMatch "^[0-9]+(\\.[0-9]+)?(Ki|Mi|Gi|Ti|k|M|G|T)?$" (toString .Values.tmpSizeLimit)) -}}
{{- fail (printf "tmpSizeLimit 必须是 Kubernetes 的数量写法（例如 1Gi）：%q" (toString .Values.tmpSizeLimit)) -}}
{{- end -}}
{{- end -}}
