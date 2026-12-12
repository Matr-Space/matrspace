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

import type { KubeObject, OwnerReference } from '@matrspace/sdk';

import {
  ANNOTATIONS_TO_SKIP,
  isControlledBy,
  POD_TEMPLATE_HASH_LABEL,
  REVISION_ANNOTATION,
  semanticEqual,
} from '../resources/rollout';

/*
 * 模拟网关里的工作负载控制器（长连接规格 W11）：只做回滚与容器组页签要用到的那部分行为，
 * 每次写入工作负载时同步执行，没有真实控制器的异步与渐进滚动。
 *
 * - Deployment：模板与某个受它控制的 ReplicaSet 相同（忽略 pod-template-hash）时沿用它；它不是最新版本时
 *   （即回滚）把它的版本号改成最大值加一，并在 revision-history 注解里记下旧版本号；否则新建 ReplicaSet，
 *   版本号为最大值加一。Deployment 的注解（annotationsToSkip 之外）拷到当前 ReplicaSet 上，Deployment 自己的
 *   版本号注解写成当前 ReplicaSet 的版本号；当前 ReplicaSet 的副本数等于期望值，其余归零。
 *   这些与 kube-controller-manager 的 deployment 控制器（deploymentutil.SetNewReplicaSetAnnotations 等）一致。
 * - StatefulSet、DaemonSet：模板与某个 ControllerRevision 的 data 相同时沿用它（不是最新版本时改成最大值加一），
 *   否则新建，data 为 {"spec":{"template":{…,"$patch":"replace"}}}（控制器的 getPatch）。StatefulSet 的
 *   status.currentRevision 与 updateRevision 都指向它（模拟网关一步滚动完成）。
 * - Pod：Deployment 按各 ReplicaSet 的副本数增删 Pod；StatefulSet 按序号 0…n-1，模板版本不同的 Pod 重建。
 *   DaemonSet 的 Pod 不模拟（要按节点调度）。
 * - 删除工作负载时连同它的 ReplicaSet、ControllerRevision 与 Pod 一并删除（垃圾回收，同步执行）。
 */

/** 控制器要用到的对象仓库操作（MockStore 的子集）。 */
export interface ControllerStore {
  list(scope: string, group: string, resource: string, namespace?: string): KubeObject[];
  set(scope: string, group: string, resource: string, object: KubeObject): KubeObject;
  delete(scope: string, group: string, resource: string, namespace: string | undefined, name: string): boolean;
  /** 对象写入前就要知道 uid（属主引用要用）。 */
  uidFor(scope: string, resource: string, object: KubeObject): string;
}

type Json = Record<string, unknown>;
type Obj = KubeObject & Json;

function isRecord(value: unknown): value is Json {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function record(value: unknown): Json {
  return isRecord(value) ? value : {};
}

const SKIP: ReadonlySet<string> = new Set(ANNOTATIONS_TO_SKIP);
const REVISION_HISTORY_ANNOTATION = 'deployment.kubernetes.io/revision-history';
const CONTROLLER_REVISION_HASH_LABEL = 'controller-revision-hash';
const STATEFULSET_POD_NAME_LABEL = 'statefulset.kubernetes.io/pod-name';

/** 键排序后的 JSON：同一个值得到同一个字符串。 */
function canonicalJSON(value: unknown): string {
  const sort = (v: unknown): unknown =>
    Array.isArray(v)
      ? v.map(sort)
      : isRecord(v)
        ? Object.fromEntries(
            Object.keys(v)
              .sort()
              .map((k) => [k, sort(v[k])]),
          )
        : v;
  return JSON.stringify(sort(value));
}

/** 与 apimachinery 的 rand.SafeEncodeString 同一组字符（不含元音与易混的字符）。 */
const SAFE_ALPHABET = 'bcdfghjklmnpqrstvwxz2456789';

/**
 * 模板的哈希：FNV-1a 32 位，十进制串逐字符映射到安全字符（控制器的 ComputeHash 同样是 FNV-32a 加
 * SafeEncodeString，只是哈希的输入不同，所以名字与真实集群里的不同，这里只要求确定且稳定）。
 */
export function templateHash(template: unknown): string {
  let hash = 0x811c9dc5;
  for (const byte of new TextEncoder().encode(canonicalJSON(template))) {
    hash ^= byte;
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  // 十进制串只有 ASCII 数字，逐个字符码映射即可。
  return Array.from(String(hash), (ch) => SAFE_ALPHABET[ch.charCodeAt(0) % SAFE_ALPHABET.length] ?? 'b').join('');
}

function templateOf(object: KubeObject): Json {
  return record(record((object as Obj).spec).template);
}

function withoutHashLabel(template: Json): Json {
  const copy = structuredClone(template);
  const metadata = record(copy.metadata);
  const { [POD_TEMPLATE_HASH_LABEL]: _hash, ...labels } = record(metadata.labels);
  copy.metadata = { ...metadata, labels };
  return copy;
}

function revisionOf(rs: KubeObject): number {
  const value = rs.metadata.annotations?.[REVISION_ANNOTATION];
  return value !== undefined && /^\d+$/.test(value) ? Number(value) : 0;
}

function ownerRef(owner: KubeObject): OwnerReference {
  return {
    apiVersion: owner.apiVersion,
    kind: owner.kind,
    name: owner.metadata.name,
    uid: owner.metadata.uid ?? '',
    controller: true,
  };
}

function now(): string {
  return new Date().toISOString().replace(/\.\d{3}Z$/, 'Z');
}

let podSerial = 0;

/** Pod 名字的随机后缀：确定的序列，测试可复现。 */
function podSuffix(): string {
  podSerial += 1;
  let n = podSerial * 7919 + 104729;
  let out = '';
  for (let i = 0; i < 5; i += 1) {
    out += SAFE_ALPHABET[n % SAFE_ALPHABET.length] ?? 'b';
    n = Math.floor(n / SAFE_ALPHABET.length);
  }
  return out;
}

/** 由模板造一个正在运行、已就绪的 Pod。 */
function podFromTemplate(name: string, namespace: string, template: Json, labels: Record<string, string>, owner: KubeObject): Obj {
  const podSpec = record(template.spec);
  const containers = Array.isArray(podSpec.containers) ? podSpec.containers.filter(isRecord) : [];
  return {
    apiVersion: 'v1',
    kind: 'Pod',
    metadata: { name, namespace, creationTimestamp: now(), labels, ownerReferences: [ownerRef(owner)] },
    spec: { ...structuredClone(podSpec), nodeName: 'matr-node-1' },
    status: {
      phase: 'Running',
      podIP: `10.244.1.${(podSerial % 200) + 20}`,
      conditions: [{ type: 'Ready', status: 'True' }],
      containerStatuses: containers.map((c) => ({
        name: typeof c.name === 'string' ? c.name : '',
        image: typeof c.image === 'string' ? c.image : '',
        ready: true,
        restartCount: 0,
        state: { running: { startedAt: now() } },
      })),
    },
  };
}

/** 一组 Pod 里受 owner 控制的（按 uid，种子数据里另按名字兜底）。 */
function ownedPods(store: ControllerStore, scope: string, namespace: string, owner: KubeObject): KubeObject[] {
  return store
    .list(scope, '', 'pods', namespace)
    .filter((pod) =>
      (pod.metadata.ownerReferences ?? []).some(
        (ref) => ref.controller === true && ref.kind === owner.kind && (ref.uid === owner.metadata.uid || ref.name === owner.metadata.name),
      ),
    );
}

/** ReplicaSet 的 Pod 数对齐副本数：多的删掉（新的先删），少的按模板补上。 */
function syncReplicaSetPods(store: ControllerStore, scope: string, rs: KubeObject): void {
  const namespace = rs.metadata.namespace ?? '';
  const desired = Number(record((rs as Obj).spec).replicas ?? 0);
  const pods = ownedPods(store, scope, namespace, rs).sort((a, b) =>
    (a.metadata.creationTimestamp ?? '').localeCompare(b.metadata.creationTimestamp ?? ''),
  );
  for (const pod of pods.slice(desired)) {
    store.delete(scope, '', 'pods', namespace, pod.metadata.name);
  }
  const template = templateOf(rs);
  const labels = { ...(record(record(template.metadata).labels) as Record<string, string>) };
  for (let i = pods.length; i < desired; i += 1) {
    store.set(scope, '', 'pods', podFromTemplate(`${rs.metadata.name}-${podSuffix()}`, namespace, template, labels, rs));
  }
}

/**
 * Deployment 写入前调用：选出或建出当前的 ReplicaSet，改好版本号与副本数，并补上 Deployment 的版本号注解。
 * d 会被就地修改（注解），调用方随后写入它。
 */
export function syncDeployment(store: ControllerStore, scope: string, d: Obj): void {
  const namespace = d.metadata.namespace ?? '';
  d.metadata.uid ??= store.uidFor(scope, 'deployments', d);
  const spec = record(d.spec);
  const replicas = typeof spec.replicas === 'number' ? spec.replicas : 1;
  const template = withoutHashLabel(templateOf(d));
  const owned = store.list(scope, 'apps', 'replicasets', namespace).filter((rs) => isControlledBy(rs, d));
  const maxRevision = owned.reduce((max, rs) => Math.max(max, revisionOf(rs)), 0);
  let current = owned.find((rs) => semanticEqual(withoutHashLabel(templateOf(rs)), template));
  const ownAnnotations = Object.fromEntries(Object.entries(d.metadata.annotations ?? {}).filter(([key]) => !SKIP.has(key)));

  if (current === undefined) {
    const hash = templateHash(template);
    const labels = { ...(record(record(template.metadata).labels) as Record<string, string>), [POD_TEMPLATE_HASH_LABEL]: hash };
    const selector = record(spec.selector);
    current = {
      apiVersion: 'apps/v1',
      kind: 'ReplicaSet',
      metadata: {
        name: `${d.metadata.name}-${hash}`,
        namespace,
        creationTimestamp: now(),
        labels,
        annotations: { ...ownAnnotations, [REVISION_ANNOTATION]: String(maxRevision + 1) },
        ownerReferences: [ownerRef(d)],
      },
      spec: {
        replicas,
        selector: { ...selector, matchLabels: { ...record(selector.matchLabels), [POD_TEMPLATE_HASH_LABEL]: hash } },
        template: { ...template, metadata: { ...record(template.metadata), labels } },
      },
    } as Obj;
  } else {
    const revision = revisionOf(current);
    const annotations: Record<string, string> = { ...current.metadata.annotations, ...ownAnnotations };
    if (revision < maxRevision) {
      // 回滚到旧版本：沿用它，版本号改成最大值加一，旧号记进 revision-history（控制器同法）。
      const history = annotations[REVISION_HISTORY_ANNOTATION];
      annotations[REVISION_HISTORY_ANNOTATION] = history === undefined || history === '' ? String(revision) : `${history},${revision}`;
      annotations[REVISION_ANNOTATION] = String(maxRevision + 1);
    }
    current = { ...current, metadata: { ...current.metadata, annotations } };
    (current as Obj).spec = { ...record((current as Obj).spec), replicas };
  }

  const currentName = current.metadata.name;
  store.set(scope, 'apps', 'replicasets', current);
  for (const rs of owned) {
    if (rs.metadata.name !== currentName && Number(record((rs as Obj).spec).replicas ?? 0) !== 0) {
      store.set(scope, 'apps', 'replicasets', { ...rs, spec: { ...record((rs as Obj).spec), replicas: 0 } } as KubeObject);
    }
  }
  for (const rs of store.list(scope, 'apps', 'replicasets', namespace).filter((r) => isControlledBy(r, d))) {
    syncReplicaSetPods(store, scope, rs);
  }
  d.metadata.annotations = { ...d.metadata.annotations, [REVISION_ANNOTATION]: current.metadata.annotations?.[REVISION_ANNOTATION] ?? '1' };
}

function revisionData(template: Json): Json {
  return { spec: { template: { ...structuredClone(template), $patch: 'replace' } } };
}

function revisionDataTemplate(cr: KubeObject): Json {
  const template = { ...record(record(record((cr as Obj).data).spec).template) };
  delete template.$patch;
  return template;
}

/**
 * StatefulSet、DaemonSet 写入前调用：选出或建出与当前模板对应的 ControllerRevision，返回它的名字。
 */
function syncControllerRevision(store: ControllerStore, scope: string, owner: Obj, resource: string): string {
  const namespace = owner.metadata.namespace ?? '';
  owner.metadata.uid ??= store.uidFor(scope, resource, owner);
  const template = templateOf(owner);
  const owned = store.list(scope, 'apps', 'controllerrevisions', namespace).filter((cr) => isControlledBy(cr, owner));
  const revisionNumber = (cr: KubeObject) => Number((cr as Obj).revision ?? 0);
  const maxRevision = owned.reduce((max, cr) => Math.max(max, revisionNumber(cr)), 0);
  const existing = owned.find((cr) => semanticEqual(revisionDataTemplate(cr), template));
  if (existing !== undefined) {
    if (revisionNumber(existing) < maxRevision) {
      store.set(scope, 'apps', 'controllerrevisions', { ...existing, revision: maxRevision + 1 } as KubeObject);
    }
    return existing.metadata.name;
  }
  const hash = templateHash(template);
  const name = `${owner.metadata.name}-${hash}`;
  store.set(scope, 'apps', 'controllerrevisions', {
    apiVersion: 'apps/v1',
    kind: 'ControllerRevision',
    metadata: {
      name,
      namespace,
      creationTimestamp: now(),
      labels: { ...(record(record(record(owner.spec).selector).matchLabels) as Record<string, string>), 'controller.kubernetes.io/hash': hash },
      annotations: { ...owner.metadata.annotations },
      ownerReferences: [ownerRef(owner)],
    },
    revision: maxRevision + 1,
    data: revisionData(template),
  } as KubeObject);
  return name;
}

/** StatefulSet 写入前调用：版本、status 的两个版本名与按序号的 Pod。 */
export function syncStatefulSet(store: ControllerStore, scope: string, sts: Obj): void {
  const namespace = sts.metadata.namespace ?? '';
  const revision = syncControllerRevision(store, scope, sts, 'statefulsets');
  const replicas = typeof record(sts.spec).replicas === 'number' ? Number(record(sts.spec).replicas) : 1;
  sts.status = {
    ...record(sts.status),
    observedGeneration: sts.metadata.generation,
    replicas,
    readyReplicas: replicas,
    updatedReplicas: replicas,
    availableReplicas: replicas,
    currentRevision: revision,
    updateRevision: revision,
  };
  const template = templateOf(sts);
  const pods = ownedPods(store, scope, namespace, sts);
  for (const pod of pods) {
    const ordinal = Number(/-(\d+)$/.exec(pod.metadata.name)?.[1] ?? -1);
    const stale = pod.metadata.labels?.[CONTROLLER_REVISION_HASH_LABEL] !== revision;
    if (ordinal < 0 || ordinal >= replicas || stale) {
      store.delete(scope, '', 'pods', namespace, pod.metadata.name);
    }
  }
  const remaining = new Set(ownedPods(store, scope, namespace, sts).map((p) => p.metadata.name));
  for (let i = 0; i < replicas; i += 1) {
    const name = `${sts.metadata.name}-${i}`;
    if (!remaining.has(name)) {
      const labels = {
        ...(record(record(template.metadata).labels) as Record<string, string>),
        [CONTROLLER_REVISION_HASH_LABEL]: revision,
        [STATEFULSET_POD_NAME_LABEL]: name,
      };
      store.set(scope, '', 'pods', podFromTemplate(name, namespace, template, labels, sts));
    }
  }
}

/** DaemonSet 写入前调用：只记版本（Pod 不模拟）。 */
export function syncDaemonSet(store: ControllerStore, scope: string, ds: Obj): void {
  syncControllerRevision(store, scope, ds, 'daemonsets');
}

/** 删除工作负载时的垃圾回收：它的 ReplicaSet（连同其 Pod）、ControllerRevision 与 Pod。 */
export function collectWorkload(store: ControllerStore, scope: string, owner: KubeObject): void {
  const namespace = owner.metadata.namespace ?? '';
  if (owner.kind === 'Deployment') {
    for (const rs of store.list(scope, 'apps', 'replicasets', namespace).filter((r) => isControlledBy(r, owner))) {
      for (const pod of ownedPods(store, scope, namespace, rs)) {
        store.delete(scope, '', 'pods', namespace, pod.metadata.name);
      }
      store.delete(scope, 'apps', 'replicasets', namespace, rs.metadata.name);
    }
  }
  if (owner.kind === 'StatefulSet' || owner.kind === 'DaemonSet') {
    for (const cr of store.list(scope, 'apps', 'controllerrevisions', namespace).filter((r) => isControlledBy(r, owner))) {
      store.delete(scope, 'apps', 'controllerrevisions', namespace, cr.metadata.name);
    }
  }
  for (const pod of ownedPods(store, scope, namespace, owner)) {
    store.delete(scope, '', 'pods', namespace, pod.metadata.name);
  }
}
