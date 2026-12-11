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
{{- /*
由 make generate（hack/tools/gen-rbac）从 internal/rbac/ceiling.NonSensitiveRead 生成，不要手工修改。
*/ -}}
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
