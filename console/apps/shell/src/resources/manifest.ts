/*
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
*/

import type { ApiResource, KubeObject, ResourceRef } from '@matrspace/sdk';
import { parseAllDocuments, stringify } from 'yaml';

/*
 * 清单（YAML/JSON）与资源路径：
 * - 常用 kind → 资源复数名与作用范围的映射表，“从 YAML 创建”据此把对象 POST 到集合路径；
 * - 多文档 YAML 的拆分（--- 分隔，kind: List 展开）；
 * - 详情页 YAML 的序列化与解析。
 *
 * 映射表里没有的 kind 按成员集群的 API 发现结果映射（apiVersion 的组 + kind → 资源复数名与作用范围），
 * 覆盖 CRD 与聚合 API（长连接规格 W13）；发现里也没有时给出明确的错误。
 */

/** 一类 kind 在集群里的资源。 */
export interface KindInfo {
  group: string;
  /** 该组的首选版本；创建时以对象自己的 apiVersion 为准。 */
  version: string;
  kind: string;
  resource: string;
  namespaced: boolean;
}

function k(group: string, version: string, kind: string, resource: string, namespaced: boolean): KindInfo {
  return { group, version, kind, resource, namespaced };
}

/** 常用 kind 的映射表（Kubernetes 1.36 的内置资源）。 */
export const kindTable: readonly KindInfo[] = [
  k('', 'v1', 'Namespace', 'namespaces', false),
  k('', 'v1', 'Node', 'nodes', false),
  k('', 'v1', 'PersistentVolume', 'persistentvolumes', false),
  k('', 'v1', 'Pod', 'pods', true),
  k('', 'v1', 'Service', 'services', true),
  k('', 'v1', 'ConfigMap', 'configmaps', true),
  k('', 'v1', 'Secret', 'secrets', true),
  k('', 'v1', 'PersistentVolumeClaim', 'persistentvolumeclaims', true),
  k('', 'v1', 'ServiceAccount', 'serviceaccounts', true),
  k('', 'v1', 'Event', 'events', true),
  k('', 'v1', 'Endpoints', 'endpoints', true),
  k('', 'v1', 'LimitRange', 'limitranges', true),
  k('', 'v1', 'ResourceQuota', 'resourcequotas', true),
  k('', 'v1', 'ReplicationController', 'replicationcontrollers', true),
  k('apps', 'v1', 'Deployment', 'deployments', true),
  k('apps', 'v1', 'StatefulSet', 'statefulsets', true),
  k('apps', 'v1', 'DaemonSet', 'daemonsets', true),
  k('apps', 'v1', 'ReplicaSet', 'replicasets', true),
  k('apps', 'v1', 'ControllerRevision', 'controllerrevisions', true),
  k('batch', 'v1', 'Job', 'jobs', true),
  k('batch', 'v1', 'CronJob', 'cronjobs', true),
  k('autoscaling', 'v2', 'HorizontalPodAutoscaler', 'horizontalpodautoscalers', true),
  k('policy', 'v1', 'PodDisruptionBudget', 'poddisruptionbudgets', true),
  k('networking.k8s.io', 'v1', 'Ingress', 'ingresses', true),
  k('networking.k8s.io', 'v1', 'NetworkPolicy', 'networkpolicies', true),
  k('networking.k8s.io', 'v1', 'IngressClass', 'ingressclasses', false),
  k('discovery.k8s.io', 'v1', 'EndpointSlice', 'endpointslices', true),
  k('events.k8s.io', 'v1', 'Event', 'events', true),
  k('coordination.k8s.io', 'v1', 'Lease', 'leases', true),
  k('rbac.authorization.k8s.io', 'v1', 'Role', 'roles', true),
  k('rbac.authorization.k8s.io', 'v1', 'RoleBinding', 'rolebindings', true),
  k('rbac.authorization.k8s.io', 'v1', 'ClusterRole', 'clusterroles', false),
  k('rbac.authorization.k8s.io', 'v1', 'ClusterRoleBinding', 'clusterrolebindings', false),
  k('storage.k8s.io', 'v1', 'StorageClass', 'storageclasses', false),
  k('apiextensions.k8s.io', 'v1', 'CustomResourceDefinition', 'customresourcedefinitions', false),
];

/** 拆开 apiVersion：v1 → 核心组；apps/v1 → apps 组。 */
export function splitApiVersion(apiVersion: string): { group: string; version: string } {
  const slash = apiVersion.indexOf('/');
  return slash < 0
    ? { group: '', version: apiVersion }
    : { group: apiVersion.slice(0, slash), version: apiVersion.slice(slash + 1) };
}

/** 按组与 kind 查映射表。 */
export function lookupKind(group: string, kind: string): KindInfo | undefined {
  return kindTable.find((info) => info.group === group && info.kind === kind);
}

/** 按资源复数名查映射表（同一资源名在多个组时取核心组或第一个）。 */
export function lookupResource(group: string, resource: string): KindInfo | undefined {
  return kindTable.find((info) => info.group === group && info.resource === resource);
}

/** 错误：i18n 键与参数，由页面翻译。 */
export interface ManifestError {
  key: string;
  params?: Record<string, string | number>;
}

export type Result<T> = { ok: true; value: T } | { ok: false; error: ManifestError };

/** 一个要创建的对象落到哪个集合路径。 */
export interface CreateTarget {
  ref: ResourceRef;
  /** 用于展示：kind/名字。 */
  display: string;
}

export interface TargetContext {
  cluster: string;
  /** 对象没写 metadata.namespace 时用的命名空间。 */
  defaultNamespace?: string;
  /** 这个集群的 API 发现结果；映射表里没有的 kind 按它找资源名与作用范围。 */
  discovered?: readonly ApiResource[];
}

/** 先查映射表，再查发现结果（同组同 kind；版本以对象自己的 apiVersion 为准）。 */
function resolveKind(group: string, kind: string, discovered: readonly ApiResource[] | undefined): { resource: string; namespaced: boolean } | undefined {
  return lookupKind(group, kind) ?? discovered?.find((r) => r.group === group && r.kind === kind);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** 把对象映射到成员集群上的集合路径（POST 的目标）。 */
export function createTargetFor(object: KubeObject, context: TargetContext): Result<CreateTarget> {
  const { group, version } = splitApiVersion(object.apiVersion);
  const name = object.metadata.name === '' ? (object.metadata.generateName ?? '') : object.metadata.name;
  const display = `${object.kind}/${name}`;
  if (group.endsWith('.matrspace.com')) {
    return { ok: false, error: { key: 'shell.manifest.platformKind', params: { kind: object.kind } } };
  }
  const info = resolveKind(group, object.kind, context.discovered);
  if (info === undefined) {
    return {
      ok: false,
      error: { key: 'shell.manifest.unknownKind', params: { kind: object.kind, apiVersion: object.apiVersion } },
    };
  }
  const base = { cluster: context.cluster, group, version, resource: info.resource };
  if (!info.namespaced) {
    return { ok: true, value: { ref: base, display } };
  }
  const namespace = object.metadata.namespace ?? context.defaultNamespace;
  if (namespace === undefined || namespace === '') {
    return { ok: false, error: { key: 'shell.manifest.needNamespace', params: { object: display } } };
  }
  return { ok: true, value: { ref: { ...base, namespace }, display } };
}

/** 检查一个解析出的值像不像 Kubernetes 对象（有 apiVersion、kind、metadata.name 或 generateName）。 */
function checkObject(value: unknown, index: number): Result<KubeObject> {
  if (!isRecord(value)) {
    return { ok: false, error: { key: 'shell.manifest.notObject', params: { index } } };
  }
  const { apiVersion, kind, metadata } = value;
  if (typeof apiVersion !== 'string' || apiVersion === '' || typeof kind !== 'string' || kind === '') {
    return { ok: false, error: { key: 'shell.manifest.missingKind', params: { index } } };
  }
  if (
    !isRecord(metadata) ||
    ((typeof metadata.name !== 'string' || metadata.name === '') &&
      (typeof metadata.generateName !== 'string' || metadata.generateName === ''))
  ) {
    return { ok: false, error: { key: 'shell.manifest.missingName', params: { index } } };
  }
  return { ok: true, value: value as unknown as KubeObject };
}

/**
 * 拆分多文档 YAML（--- 分隔，JSON 也是合法的 YAML）：跳过空文档，kind 以 List 结尾且带 items 的展开成各项。
 * 任何一个文档有语法错误或不像 Kubernetes 对象，整体失败，报出是第几个文档（从 1 数）。
 */
export function parseManifests(text: string): Result<KubeObject[]> {
  const documents = parseAllDocuments(text);
  // 空输入时 parseAllDocuments 返回一个不是数组的空流。
  if (!Array.isArray(documents)) {
    return { ok: false, error: { key: 'shell.manifest.empty' } };
  }
  const objects: KubeObject[] = [];
  let index = 0;
  for (const doc of documents) {
    index += 1;
    const syntax = doc.errors[0];
    if (syntax !== undefined) {
      return { ok: false, error: { key: 'shell.manifest.syntax', params: { index, message: syntax.message } } };
    }
    const value: unknown = doc.toJS();
    if (value === null || value === undefined) {
      continue;
    }
    if (isRecord(value) && typeof value.kind === 'string' && value.kind.endsWith('List') && Array.isArray(value.items)) {
      for (const item of value.items) {
        const checked = checkObject(item, index);
        if (!checked.ok) {
          return checked;
        }
        objects.push(checked.value);
      }
      continue;
    }
    const checked = checkObject(value, index);
    if (!checked.ok) {
      return checked;
    }
    objects.push(checked.value);
  }
  if (objects.length === 0) {
    return { ok: false, error: { key: 'shell.manifest.empty' } };
  }
  return { ok: true, value: objects };
}

/** 要创建的一个对象与它的目标。 */
export interface PlannedObject {
  object: KubeObject;
  target: CreateTarget;
}

/**
 * “从 YAML 创建”的计划：先解析全部文档、把每个对象映射到集合路径，任何一个失败就整体不发请求，
 * 报出第一个错误；全部成功才逐个 POST（由调用方按顺序发出）。
 */
export function planManifests(text: string, context: TargetContext): Result<PlannedObject[]> {
  const parsed = parseManifests(text);
  if (!parsed.ok) {
    return parsed;
  }
  const planned: PlannedObject[] = [];
  for (const object of parsed.value) {
    const target = createTargetFor(object, context);
    if (!target.ok) {
      return target;
    }
    planned.push({ object, target: target.value });
  }
  return { ok: true, value: planned };
}

/** 映射失败是不是因为 kind 不认识（这时值得读一次 API 发现再试）。 */
export function isUnknownKind(error: ManifestError): boolean {
  return error.key === 'shell.manifest.unknownKind';
}

/**
 * 通用资源浏览器里“从 YAML 创建”的初始内容：只有 apiVersion、kind 与 metadata.name 的骨架，
 * 其余字段由用户按这类资源的 schema 填写。
 */
export function skeletonManifest(resource: Pick<ApiResource, 'group' | 'version' | 'kind'>): string {
  const apiVersion = resource.group === '' ? resource.version : `${resource.group}/${resource.version}`;
  return stringify({ apiVersion, kind: resource.kind, metadata: { name: `my-${resource.kind.toLowerCase()}` } }, { lineWidth: 0 });
}

/** 解析或映射失败时抛出的错误，带 i18n 键与参数，页面据此翻译。 */
export class ManifestParseError extends Error {
  readonly detail: ManifestError;

  constructor(detail: ManifestError) {
    super(detail.key);
    this.name = 'ManifestParseError';
    this.detail = detail;
  }
}

/** 解析编辑后的单个对象（详情页的 YAML 编辑）。 */
export function parseSingleObject(text: string): Result<KubeObject> {
  const parsed = parseManifests(text);
  if (!parsed.ok) {
    return parsed;
  }
  if (parsed.value.length !== 1) {
    return { ok: false, error: { key: 'shell.manifest.single' } };
  }
  const [object] = parsed.value;
  return object === undefined ? { ok: false, error: { key: 'shell.manifest.empty' } } : { ok: true, value: object };
}

/** 展示用的 YAML：略去 metadata.managedFields（服务端的字段管理记录，更新时不带它服务端会保留原值）。 */
export function toYaml(object: KubeObject): string {
  const { managedFields: _managedFields, ...metadata } = object.metadata;
  return stringify({ ...object, metadata }, { lineWidth: 0, aliasDuplicateObjects: false });
}

/** “从 YAML 创建”的模板。名字与命名空间留给用户改；命名空间不写，取对话框里选的命名空间。 */
export const manifestTemplates = {
  Deployment: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  labels:
    app: web
spec:
  replicas: 1
  selector:
    matchLabels:
      app: web
  template:
    metadata:
      labels:
        app: web
    spec:
      containers:
        - name: web
          image: nginx:1.29
          ports:
            - containerPort: 80
          resources:
            requests:
              cpu: 50m
              memory: 64Mi
            limits:
              memory: 128Mi
`,
  Service: `apiVersion: v1
kind: Service
metadata:
  name: web
spec:
  type: ClusterIP
  selector:
    app: web
  ports:
    - name: http
      port: 80
      targetPort: 80
      protocol: TCP
`,
  // StatefulSet 连同它的无头 Service（serviceName 指向它）。不带 volumeClaimTemplates：离线单节点上没有默认
  // StorageClass 时 PVC 一直 Pending，Pod 也就一直起不来（长连接规格 W11）。
  StatefulSet: `apiVersion: v1
kind: Service
metadata:
  name: web
  labels:
    app: web
spec:
  clusterIP: None
  selector:
    app: web
  ports:
    - name: http
      port: 80
      targetPort: 80
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: web
spec:
  serviceName: web
  replicas: 1
  selector:
    matchLabels:
      app: web
  template:
    metadata:
      labels:
        app: web
    spec:
      containers:
        - name: web
          image: nginx:1.29
          ports:
            - name: http
              containerPort: 80
          resources:
            requests:
              cpu: 50m
              memory: 64Mi
            limits:
              memory: 128Mi
`,
  ConfigMap: `apiVersion: v1
kind: ConfigMap
metadata:
  name: web-config
data:
  app.properties: |
    greeting=hello
`,
  // stringData 写明文，由 kube-apiserver 编码进 data；控制台不在浏览器里做 base64。
  Secret: `apiVersion: v1
kind: Secret
metadata:
  name: web-credentials
type: Opaque
stringData:
  username: web
  password: change-me
`,
} as const;

export type TemplateName = keyof typeof manifestTemplates;

export const templateNames = Object.keys(manifestTemplates) as TemplateName[];
