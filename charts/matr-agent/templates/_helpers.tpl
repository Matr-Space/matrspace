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
公共模板。对象名是固定的，不随 release 名变化，所以一个集群只装一份本 chart。
*/}}

{{/* chart 标签值：<名>-<版本>。 */}}
{{- define "matr-agent.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* 选择器标签。选择器创建后不可变，只放组件名与 release 名。 */}}
{{- define "matr-agent.selectorLabels" -}}
app.kubernetes.io/name: matr-agent
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/* 全部标签。 */}}
{{- define "matr-agent.labels" -}}
{{ include "matr-agent.selectorLabels" . }}
app.kubernetes.io/component: agent
app.kubernetes.io/part-of: matrspace
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ include "matr-agent.chart" . }}
{{- end -}}

{{/*
镜像引用：仓库地址取 image.registry，为空时取 global.imageRegistry；两者都为空时渲染失败（不向公共仓库拉取，
也不去拉节点本机 localhost 上的镜像）。设了 digest 时按 digest 引用。
*/}}
{{- define "matr-agent.image" -}}
{{- $registry := .Values.image.registry | default .Values.global.imageRegistry | trimSuffix "/" -}}
{{- if not $registry -}}
{{- fail "必须设置 global.imageRegistry（或 image.registry）：该集群可达的仓库地址" -}}
{{- end -}}
{{- $ref := printf "%s/%s" $registry .Values.image.repository -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" $ref .Values.image.digest -}}
{{- else -}}
{{- printf "%s:%s" $ref (.Values.image.tag | default .Chart.AppVersion) -}}
{{- end -}}
{{- end -}}
