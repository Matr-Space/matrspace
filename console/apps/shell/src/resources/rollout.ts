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

import type { KubeObject } from '@matrspace/sdk';

/*
 * 版本记录与回滚（长连接规格 W11）：在浏览器里按 kubectl rollout undo 的算法算出补丁，以用户身份经
 * /clusters/{name} PATCH，不新增服务端 API、不新增“代用户执行”的组件（RFC 0001 §5.2 第 3 点）。
 * 经控制台与经 kubectl 的权限结果因此由同一组 RBAC 决定：需要 replicasets 或 controllerrevisions 的 list，
 * 与工作负载的 patch。
 *
 * 对照 kubectl 的 k8s.io/kubectl/pkg/polymorphichelpers/rollback.go（DeploymentRollbacker、
 * StatefulSetRollbacker、DaemonSetRollbacker）与 history.go：
 * - Deployment：历史是受它控制（controller 属主引用的 uid 相等）的 ReplicaSet，版本号取注解
 *   deployment.kubernetes.io/revision；目标模板去掉 pod-template-hash 标签后与当前模板比较，相同即跳过；
 *   注解先取 Deployment 自己的 annotationsToSkip 各键，再并入 ReplicaSet 上其余的键；JSON 补丁替换
 *   spec.template 与 metadata.annotations。检查顺序与 kubectl 一致：先找目标版本，再看是否暂停，最后比较模板。
 * - StatefulSet、DaemonSet：历史是受它控制的 ControllerRevision，按 revision 字段排序；data 是控制器写入的
 *   策略合并补丁 {"spec":{"template":{…,"$patch":"replace"}}}，与当前模板相同即跳过，否则原样作为策略合并补丁。
 * - 不指定版本（0）时取版本号第二大者（kubectl 同样不看哪个是“当前”）；指定版本时取相等者。
 *
 * 与 kubectl 的不同只有一处，是本平台加的乐观并发：补丁里带上读取时工作负载的 resourceVersion，
 * 对象在此之后被改过时 kube-apiserver 返回 409，控制台提示刷新后重试（kubectl 没有这一项，会覆盖别人的改动）。
 * Deployment 的注解用 add 而不是 kubectl 的 replace：annotations 缺失时 replace 会失败，add 在键已存在时同样是替换。
 */

export const REVISION_ANNOTATION = 'deployment.kubernetes.io/revision';
export const CHANGE_CAUSE_ANNOTATION = 'kubernetes.io/change-cause';
export const POD_TEMPLATE_HASH_LABEL = 'pod-template-hash';

/** kubectl 的 annotationsToSkip：回滚时这些键保留 Deployment 当前的值，不从 ReplicaSet 拷。 */
export const ANNOTATIONS_TO_SKIP = [
  'kubectl.kubernetes.io/last-applied-configuration',
  'deployment.kubernetes.io/revision',
  'deployment.kubernetes.io/revision-history',
  'deployment.kubernetes.io/desired-replicas',
  'deployment.kubernetes.io/max-replicas',
  'deprecated.deployment.rollback.to',
] as const;

const skipped: ReadonlySet<string> = new Set(ANNOTATIONS_TO_SKIP);

/** 一个历史版本。 */
export interface Revision {
  revision: number;
  /** ReplicaSet 或 ControllerRevision 的名字。 */
  name: string;
  created?: string;
  /** 模板里各容器的镜像（不含初始化容器），按容器顺序。 */
  images: string[];
  /** 模板里的容器（名字与镜像），确认对话框按名字对比镜像。 */
  containers: ContainerImage[];
  changeCause?: string;
  /** 工作负载当前的模板就是这个版本。 */
  current: boolean;
  /** StatefulSet 正在从 currentRevision 滚动到这个版本（status.currentRevision ≠ status.updateRevision）。 */
  updating?: boolean;
  /** ReplicaSet 或 ControllerRevision。 */
  source: KubeObject;
}

/** 容器的名字与镜像。 */
export interface ContainerImage {
  name: string;
  image: string;
}

export type SkipReason = 'paused' | 'noHistory' | 'notFound' | 'alreadyCurrent';

export type RollbackPlan =
  | {
      kind: 'patch';
      /** json：application/json-patch+json；strategic：application/strategic-merge-patch+json。 */
      type: 'json' | 'strategic';
      patch: unknown;
      /** 当前版本；不知道时为 0。 */
      from: number;
      to: number;
      /** 目标版本，供确认对话框显示镜像的差异。 */
      target: Revision;
    }
  | { kind: 'skip'; reason: SkipReason; revision?: number };

type Json = Record<string, unknown>;

function isRecord(value: unknown): value is Json {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** 空值：undefined、null、空对象、空数组。 */
function isEmpty(value: unknown): boolean {
  return (
    value === undefined || value === null || (Array.isArray(value) && value.length === 0) || (isRecord(value) && Object.keys(value).length === 0)
  );
}

/**
 * 语义上的深比较，近似 apimachinery 的 equality.Semantic.DeepEqual 在 JSON 上的效果：缺失、null、空对象与
 * 空数组视为相同（Go 里 nil 与空的 map、slice 相等，序列化时都省略）；其余按值逐项比较。
 */
export function semanticEqual(a: unknown, b: unknown): boolean {
  if (isEmpty(a) && isEmpty(b)) {
    return true;
  }
  if (Array.isArray(a) && Array.isArray(b)) {
    return a.length === b.length && a.every((item, index) => semanticEqual(item, b[index]));
  }
  if (isRecord(a) && isRecord(b)) {
    const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
    for (const key of keys) {
      if (!semanticEqual(a[key], b[key])) {
        return false;
      }
    }
    return true;
  }
  return a === b;
}

function spec(object: KubeObject): Json {
  const value = (object as KubeObject & { spec?: unknown }).spec;
  return isRecord(value) ? value : {};
}

/** 工作负载或 ReplicaSet 的 spec.template。 */
function templateOf(object: KubeObject): Json | undefined {
  const template = spec(object).template;
  return isRecord(template) ? template : undefined;
}

/** ControllerRevision 的 data.spec.template（去掉 $patch）。 */
function revisionTemplate(cr: KubeObject): Json | undefined {
  const data = (cr as KubeObject & { data?: unknown }).data;
  const template = isRecord(data) && isRecord(data.spec) ? data.spec.template : undefined;
  if (!isRecord(template)) {
    return undefined;
  }
  const { $patch: _patch, ...rest } = template;
  return rest;
}

/** 去掉 pod-template-hash 标签（deploymentutil.EqualIgnoreHash 同法）。 */
function withoutHash(template: Json | undefined): Json | undefined {
  if (template === undefined) {
    return undefined;
  }
  const copy = structuredClone(template);
  const metadata = copy.metadata;
  if (isRecord(metadata) && isRecord(metadata.labels)) {
    const { [POD_TEMPLATE_HASH_LABEL]: _hash, ...labels } = metadata.labels;
    metadata.labels = labels;
  }
  return copy;
}

function containersOf(template: Json | undefined): ContainerImage[] {
  const podSpec = template !== undefined && isRecord(template.spec) ? template.spec : undefined;
  const containers = podSpec !== undefined && Array.isArray(podSpec.containers) ? podSpec.containers : [];
  return containers.flatMap((c) =>
    isRecord(c) && typeof c.name === 'string' ? [{ name: c.name, image: typeof c.image === 'string' ? c.image : '' }] : [],
  );
}

function imagesOf(template: Json | undefined): string[] {
  return containersOf(template).map((c) => c.image);
}

/** 工作负载当前模板里的容器（名字与镜像）。 */
export function workloadContainers(owner: KubeObject): ContainerImage[] {
  return containersOf(templateOf(owner));
}

/** 受 owner 控制：属主引用里有 controller 为真、uid 等于 owner 的一项（metav1.IsControlledBy）。 */
export function isControlledBy(object: KubeObject, owner: KubeObject): boolean {
  const uid = owner.metadata.uid;
  return uid !== undefined && (object.metadata.ownerReferences ?? []).some((ref) => ref.controller === true && ref.uid === uid);
}

/** 注解里的版本号；不是十进制整数时为 undefined（kubectl 用 strconv.ParseInt，失败的跳过）。 */
function annotationRevision(object: KubeObject): number | undefined {
  const value = object.metadata.annotations?.[REVISION_ANNOTATION];
  return value !== undefined && /^\d+$/.test(value) ? Number(value) : undefined;
}

function byRevisionDesc(a: Revision, b: Revision): number {
  return b.revision - a.revision || a.name.localeCompare(b.name);
}

/**
 * Deployment 的版本记录：受它控制、带合法版本号注解的 ReplicaSet，按版本号从大到小。
 * 当前版本：Deployment 的版本号注解指向的那一个；没有这个注解时取模板与 Deployment 相同（忽略 hash）的那一个。
 */
export function deploymentRevisions(d: KubeObject, replicaSets: readonly KubeObject[]): Revision[] {
  const currentNumber = annotationRevision(d);
  const currentTemplate = withoutHash(templateOf(d));
  const revisions: Revision[] = [];
  for (const rs of replicaSets) {
    const revision = annotationRevision(rs);
    if (revision === undefined || !isControlledBy(rs, d)) {
      continue;
    }
    const template = templateOf(rs);
    revisions.push({
      revision,
      name: rs.metadata.name,
      created: rs.metadata.creationTimestamp,
      images: imagesOf(template),
      containers: containersOf(template),
      changeCause: rs.metadata.annotations?.[CHANGE_CAUSE_ANNOTATION],
      current:
        currentNumber !== undefined ? revision === currentNumber : semanticEqual(withoutHash(template), currentTemplate),
      source: rs,
    });
  }
  return revisions.sort(byRevisionDesc);
}

/**
 * StatefulSet、DaemonSet 的版本记录：受它控制的 ControllerRevision，按 revision 从大到小。
 * 当前版本：StatefulSet 取 status.updateRevision 指向的那一个（与 currentRevision 不同时标“更新中”）；
 * DaemonSet 没有这两个字段，取版本号最大者。
 */
export function controllerRevisions(owner: KubeObject, revs: readonly KubeObject[]): Revision[] {
  const status = (owner as KubeObject & { status?: { updateRevision?: string; currentRevision?: string } }).status;
  const updateRevision = owner.kind === 'StatefulSet' ? status?.updateRevision : undefined;
  const rolling = updateRevision !== undefined && status?.currentRevision !== undefined && status.currentRevision !== updateRevision;
  const revisions: Revision[] = [];
  for (const cr of revs) {
    const revision = (cr as KubeObject & { revision?: unknown }).revision;
    if (typeof revision !== 'number' || !Number.isInteger(revision) || !isControlledBy(cr, owner)) {
      continue;
    }
    revisions.push({
      revision,
      name: cr.metadata.name,
      created: cr.metadata.creationTimestamp,
      images: imagesOf(revisionTemplate(cr)),
      containers: containersOf(revisionTemplate(cr)),
      changeCause: cr.metadata.annotations?.[CHANGE_CAUSE_ANNOTATION],
      current: false,
      source: cr,
    });
  }
  revisions.sort(byRevisionDesc);
  const current =
    updateRevision !== undefined ? revisions.find((r) => r.name === updateRevision) : revisions[0];
  if (current !== undefined) {
    current.current = true;
    if (rolling) {
      current.updating = true;
    }
  }
  return revisions;
}

/** 选目标：指定版本取相等者，不指定（0）取版本号第二大者（kubectl 的 findHistory 与 deploymentRevision）。 */
function pickTarget(revisions: readonly Revision[], toRevision: number): Revision | SkipReason {
  if (toRevision > 0) {
    return revisions.find((r) => r.revision === toRevision) ?? 'notFound';
  }
  if (toRevision < 0) {
    return 'notFound';
  }
  // revisions 已按版本号从大到小排好。
  return revisions[1] ?? 'noHistory';
}

function resourceVersionOf(object: KubeObject): string {
  const rv = object.metadata.resourceVersion;
  if (rv === undefined || rv === '') {
    // 从服务端读到的对象一定有 resourceVersion；没有时宁可失败，也不发一个没有乐观并发的补丁。
    throw new Error(`${object.kind} ${object.metadata.name} has no resourceVersion`);
  }
  return rv;
}

function currentNumber(revisions: readonly Revision[]): number {
  return revisions.find((r) => r.current)?.revision ?? 0;
}

/** 按工作负载的种类选算法：Deployment 用 ReplicaSet，StatefulSet 与 DaemonSet 用 ControllerRevision。 */
export function planRollback(
  source: 'replicaSet' | 'controllerRevision',
  owner: KubeObject,
  history: readonly KubeObject[],
  toRevision = 0,
): RollbackPlan {
  return source === 'replicaSet'
    ? planDeploymentRollback(owner, history, toRevision)
    : planControllerRevisionRollback(owner, history, toRevision);
}

/** 按工作负载的种类整理版本记录。 */
export function workloadRevisions(source: 'replicaSet' | 'controllerRevision', owner: KubeObject, history: readonly KubeObject[]): Revision[] {
  return source === 'replicaSet' ? deploymentRevisions(owner, history) : controllerRevisions(owner, history);
}

/** Deployment 回滚（toRevision 为 0 时回到上一个版本）。 */
export function planDeploymentRollback(d: KubeObject, replicaSets: readonly KubeObject[], toRevision = 0): RollbackPlan {
  const revisions = deploymentRevisions(d, replicaSets);
  const target = pickTarget(revisions, toRevision);
  if (typeof target === 'string') {
    return { kind: 'skip', reason: target, revision: toRevision > 0 ? toRevision : undefined };
  }
  if (spec(d).paused === true) {
    return { kind: 'skip', reason: 'paused', revision: target.revision };
  }
  const template = withoutHash(templateOf(target.source)) ?? {};
  if (semanticEqual(template, withoutHash(templateOf(d)))) {
    return { kind: 'skip', reason: 'alreadyCurrent', revision: target.revision };
  }
  const annotations: Record<string, string> = {};
  const own = d.metadata.annotations ?? {};
  for (const key of ANNOTATIONS_TO_SKIP) {
    const value = own[key];
    if (value !== undefined) {
      annotations[key] = value;
    }
  }
  for (const [key, value] of Object.entries(target.source.metadata.annotations ?? {})) {
    if (!skipped.has(key)) {
      annotations[key] = value;
    }
  }
  return {
    kind: 'patch',
    type: 'json',
    patch: [
      { op: 'replace', path: '/metadata/resourceVersion', value: resourceVersionOf(d) },
      { op: 'replace', path: '/spec/template', value: template },
      { op: 'add', path: '/metadata/annotations', value: annotations },
    ],
    from: currentNumber(revisions),
    to: target.revision,
    target,
  };
}

/** StatefulSet、DaemonSet 回滚（toRevision 为 0 时回到上一个版本）。 */
export function planControllerRevisionRollback(owner: KubeObject, revs: readonly KubeObject[], toRevision = 0): RollbackPlan {
  const revisions = controllerRevisions(owner, revs);
  const target = pickTarget(revisions, toRevision);
  if (typeof target === 'string') {
    return { kind: 'skip', reason: target, revision: toRevision > 0 ? toRevision : undefined };
  }
  if (semanticEqual(revisionTemplate(target.source), templateOf(owner))) {
    return { kind: 'skip', reason: 'alreadyCurrent', revision: target.revision };
  }
  const data = (target.source as KubeObject & { data?: unknown }).data;
  const patch = { ...(isRecord(data) ? structuredClone(data) : {}) };
  patch.metadata = { ...(isRecord(patch.metadata) ? patch.metadata : {}), resourceVersion: resourceVersionOf(owner) };
  return {
    kind: 'patch',
    type: 'strategic',
    patch,
    from: currentNumber(revisions),
    to: target.revision,
    target,
  };
}
