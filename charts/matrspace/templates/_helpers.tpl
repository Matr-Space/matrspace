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
公共模板。对象名是固定的（组件名即对象名），不随 release 名变化，所以一个集群只装一份本 chart。
*/}}

{{/* chart 标签值：<名>-<版本>。 */}}
{{- define "matrspace.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
选择器标签。参数：dict "root" $ "name" <组件名>。
选择器创建后不可变，只放组件名与 release 名。
*/}}
{{- define "matrspace.selectorLabels" -}}
app.kubernetes.io/name: {{ .name }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
{{- end -}}

{{/*
组件的全部标签。参数：dict "root" $ "name" <组件名> "component" <组件角色>。
*/}}
{{- define "matrspace.labels" -}}
{{ include "matrspace.selectorLabels" . }}
app.kubernetes.io/component: {{ .component }}
app.kubernetes.io/part-of: matrspace
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
helm.sh/chart: {{ include "matrspace.chart" .root }}
{{- end -}}

{{/*
镜像引用。参数：dict "root" $ "image" <组件的 image 值>。
仓库地址取组件的 image.registry，为空时取 global.imageRegistry；两者都为空时渲染失败（不向公共仓库拉取，
也不去拉节点本机 localhost 上的镜像）。设了 digest 时按 digest 引用。
*/}}
{{- define "matrspace.image" -}}
{{- $registry := .image.registry | default .root.Values.global.imageRegistry | trimSuffix "/" -}}
{{- if not $registry -}}
{{- fail "必须设置 global.imageRegistry（或 <组件>.image.registry）：内置仓库或自带仓库的地址" -}}
{{- end -}}
{{- $ref := printf "%s/%s" $registry .image.repository -}}
{{- if .image.digest -}}
{{- printf "%s@%s" $ref .image.digest -}}
{{- else -}}
{{- printf "%s:%s" $ref (.image.tag | default .root.Chart.AppVersion) -}}
{{- end -}}
{{- end -}}

{{/* 网关证书所在的 Secret 名；为空表示不挂载证书。 */}}
{{- define "matrspace.apiserver.tlsSecretName" -}}
{{- if .Values.apiserver.tls.secretName -}}
{{- .Values.apiserver.tls.secretName -}}
{{- else if .Values.apiserver.tls.certManager.enabled -}}
matr-apiserver-tls
{{- end -}}
{{- end -}}

{{/* 两个组件都注入的环境变量：Pod 所在的命名空间与 Pod 名（选主、事件、自身身份的落点都要用）。 */}}
{{- define "matrspace.podEnv" -}}
- name: POD_NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
- name: POD_NAME
  valueFrom:
    fieldRef:
      fieldPath: metadata.name
- name: POD_UID
  valueFrom:
    fieldRef:
      fieldPath: metadata.uid
{{- end -}}

{{/*
非敏感资源的读规则（不含 secrets）：Hub 类型集群在成员路径上的全集群只读（RFC 0001 §9.5），impersonator 的上限与
平台角色的授权共用这一份列表。dict 的 verbs 是动词列表。
*/}}
{{- define "matrspace.nonSensitiveRead" -}}
- apiGroups: [""]
  resources: ["namespaces", "nodes", "pods", "services", "endpoints", "configmaps", "events", "persistentvolumeclaims", "persistentvolumes", "serviceaccounts", "resourcequotas", "limitranges", "replicationcontrollers"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["apps"]
  resources: ["deployments", "statefulsets", "daemonsets", "replicasets", "controllerrevisions"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["batch"]
  resources: ["jobs", "cronjobs"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["autoscaling"]
  resources: ["horizontalpodautoscalers"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["networking.k8s.io"]
  resources: ["ingresses", "ingressclasses", "networkpolicies"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["discovery.k8s.io"]
  resources: ["endpointslices"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["storage.k8s.io"]
  resources: ["storageclasses", "csidrivers", "csinodes", "volumeattachments"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["policy"]
  resources: ["poddisruptionbudgets"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["events.k8s.io"]
  resources: ["events"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["apiextensions.k8s.io"]
  resources: ["customresourcedefinitions"]
  verbs: {{ toJson .verbs }}
- apiGroups: ["metrics.k8s.io"]
  resources: ["pods", "nodes"]
  verbs: {{ toJson .verbs }}
{{- end -}}
