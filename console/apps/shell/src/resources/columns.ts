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

import type { Condition, KubeObject, Pod } from '@matrspace/sdk';
import type { Tone } from '@matrspace/ui';

import { formatDuration } from '../lib/time';
import { isEnvironmentNamespace, labelProject, labelWorkspace } from '../api/tenant';

/*
 * 资源列表的定制列：每列从对象里取一个单元格值，纯函数，便于单测。
 * 单元格值只有几种形状，由页面统一渲染（文字、带状态色的标签、相对时间、需要翻译的文字）。
 * 取值的算法参照 kubectl get 的默认列。
 */

/** 单元格的值。undefined 显示为“—”。 */
export type Cell =
  | string
  | number
  | { text: string; tone: Tone; title?: string }
  | { time: string | undefined }
  | { i18n: string }
  | undefined;

export interface ResourceColumn {
  id: string;
  /** 列标题的 i18n 键。 */
  title: string;
  /** now 是渲染时的时间（毫秒），只有与“现在”相关的列（例如还在运行的 Job 的耗时）用到。 */
  value: (object: KubeObject, now: number) => Cell;
  align?: 'start' | 'end';
  mono?: boolean;
  /** 长文字（例如事件的消息）允许换行。 */
  wrap?: boolean;
}

/* ---------- 资源的最小形状（只取列要用的字段，字段名与 Kubernetes 一致） ---------- */

interface NodeLike extends KubeObject {
  spec?: { unschedulable?: boolean };
  status?: {
    conditions?: { type: string; status: string }[];
    nodeInfo?: { kubeletVersion?: string; osImage?: string; containerRuntimeVersion?: string };
    addresses?: { type: string; address: string }[];
  };
}

interface NamespaceLike extends KubeObject {
  status?: { phase?: string };
}

interface ReplicasLike extends KubeObject {
  spec?: { replicas?: number };
  status?: { replicas?: number; readyReplicas?: number; updatedReplicas?: number; availableReplicas?: number };
}

interface DaemonSetLike extends KubeObject {
  status?: {
    desiredNumberScheduled?: number;
    currentNumberScheduled?: number;
    numberReady?: number;
    updatedNumberScheduled?: number;
    numberAvailable?: number;
  };
}

interface JobLike extends KubeObject {
  spec?: { completions?: number; parallelism?: number };
  status?: {
    active?: number;
    succeeded?: number;
    failed?: number;
    startTime?: string;
    completionTime?: string;
    conditions?: { type: string; status: string }[];
  };
}

interface CronJobLike extends KubeObject {
  spec?: { schedule?: string; suspend?: boolean };
  status?: { active?: unknown[]; lastScheduleTime?: string };
}

interface ServiceLike extends KubeObject {
  spec?: {
    type?: string;
    clusterIP?: string;
    externalIPs?: string[];
    ports?: { name?: string; port: number; targetPort?: number | string; nodePort?: number; protocol?: string }[];
  };
  status?: { loadBalancer?: { ingress?: { ip?: string; hostname?: string }[] } };
}

interface DataLike extends KubeObject {
  type?: string;
  data?: Record<string, string>;
  binaryData?: Record<string, string>;
}

interface PvcLike extends KubeObject {
  spec?: { accessModes?: string[]; storageClassName?: string; volumeName?: string };
  status?: { phase?: string; capacity?: Record<string, string> };
}

interface EventLike extends KubeObject {
  type?: string;
  reason?: string;
  message?: string;
  count?: number;
  involvedObject?: { kind?: string; name?: string; namespace?: string };
  lastTimestamp?: string;
  eventTime?: string;
  series?: { count?: number; lastObservedTime?: string };
}

/* ---------- 通用 ---------- */

/** 条件的状态色：True 为成功，False 为危险，其余为中性。 */
export function conditionTone(status: string | undefined): Tone {
  return status === 'True' ? 'success' : status === 'False' ? 'danger' : 'neutral';
}

/** Ready 条件的单元格。 */
export function readyConditionCell(conditions: readonly Condition[] | undefined): Cell {
  const ready = conditions?.find((c) => c.type === 'Ready');
  if (ready === undefined) {
    return { i18n: 'shell.status.unknown' };
  }
  return {
    text: ready.status === 'True' ? 'Ready' : ready.status === 'False' ? 'NotReady' : 'Unknown',
    tone: conditionTone(ready.status),
    title: [ready.reason, ready.message].filter((s) => s !== '').join(': ') || undefined,
  };
}

function ratio(ready: number | undefined, total: number | undefined): Cell {
  const r = ready ?? 0;
  const t = total ?? 0;
  return { text: `${r}/${t}`, tone: r === t ? (t === 0 ? 'neutral' : 'success') : 'warning' };
}

/* ---------- Node ---------- */

export function nodeStatus(object: KubeObject): Cell {
  const node = object as NodeLike;
  const ready = node.status?.conditions?.find((c) => c.type === 'Ready');
  const base = ready?.status === 'True' ? 'Ready' : ready === undefined ? 'Unknown' : 'NotReady';
  if (node.spec?.unschedulable === true) {
    return { text: `${base},SchedulingDisabled`, tone: 'warning' };
  }
  return { text: base, tone: base === 'Ready' ? 'success' : base === 'NotReady' ? 'danger' : 'neutral' };
}

const rolePrefix = 'node-role.kubernetes.io/';

export function nodeRoles(object: KubeObject): Cell {
  const roles = Object.keys(object.metadata.labels ?? {})
    .filter((key) => key.startsWith(rolePrefix))
    .map((key) => key.slice(rolePrefix.length))
    .filter((role) => role !== '')
    .sort();
  return roles.length === 0 ? undefined : roles.join(',');
}

export function nodeVersion(object: KubeObject): Cell {
  return (object as NodeLike).status?.nodeInfo?.kubeletVersion;
}

export function nodeInternalIP(object: KubeObject): Cell {
  return (object as NodeLike).status?.addresses?.find((a) => a.type === 'InternalIP')?.address;
}

/* ---------- Namespace ---------- */

export function namespacePhase(object: KubeObject): Cell {
  const phase = (object as NamespaceLike).status?.phase;
  if (phase === undefined) {
    return undefined;
  }
  return { text: phase, tone: phase === 'Active' ? 'success' : 'warning' };
}

/** 环境命名空间显示所属的“企业空间/项目”，其余显示“—”。 */
export function namespaceProject(object: KubeObject): Cell {
  const labels = object.metadata.labels;
  if (!isEnvironmentNamespace(labels)) {
    return undefined;
  }
  const workspace = labels?.[labelWorkspace] ?? '?';
  const project = labels?.[labelProject] ?? '?';
  return `${workspace}/${project}`;
}

/* ---------- Pod ---------- */

/** 就绪容器数/容器总数。 */
export function podReady(object: KubeObject): Cell {
  const pod = object as Pod;
  const total = pod.spec?.containers.length ?? pod.status?.containerStatuses?.length ?? 0;
  const ready = (pod.status?.containerStatuses ?? []).filter((c) => c.ready).length;
  return ratio(ready, total);
}

/** 全部容器的重启次数之和。 */
export function podRestarts(object: KubeObject): number {
  return ((object as Pod).status?.containerStatuses ?? []).reduce((sum, c) => sum + c.restartCount, 0);
}

/** Pod 的状态文字，算法同 kubectl get pods 的 STATUS 列（简化版）。 */
export function podStatusText(pod: Pod): string {
  if (pod.metadata.deletionTimestamp !== undefined) {
    return 'Terminating';
  }
  let reason: string = pod.status?.reason ?? pod.status?.phase ?? 'Unknown';

  const initStatuses = pod.status?.initContainerStatuses ?? [];
  const initTotal = pod.spec?.initContainers?.length ?? initStatuses.length;
  for (const [i, c] of initStatuses.entries()) {
    const terminated = c.state?.terminated;
    if (terminated?.exitCode === 0) {
      continue;
    }
    if (terminated !== undefined) {
      return `Init:${terminated.reason ?? `ExitCode:${terminated.exitCode}`}`;
    }
    const waiting = c.state?.waiting?.reason;
    if (waiting !== undefined && waiting !== '' && waiting !== 'PodInitializing') {
      return `Init:${waiting}`;
    }
    return `Init:${i}/${initTotal}`;
  }

  let hasRunning = false;
  for (const c of [...(pod.status?.containerStatuses ?? [])].reverse()) {
    const waiting = c.state?.waiting?.reason;
    const terminated = c.state?.terminated;
    if (waiting !== undefined && waiting !== '') {
      reason = waiting;
    } else if (terminated !== undefined) {
      reason =
        terminated.reason ??
        (terminated.signal !== undefined ? `Signal:${terminated.signal}` : `ExitCode:${terminated.exitCode}`);
    } else if (c.ready && c.state?.running !== undefined) {
      hasRunning = true;
    }
  }
  if (reason === 'Completed' && hasRunning) {
    reason = 'Running';
  }
  return reason;
}

const okStatuses = new Set(['Running']);
const doneStatuses = new Set(['Succeeded', 'Completed']);
const pendingStatuses = new Set(['Pending', 'ContainerCreating', 'PodInitializing', 'Terminating']);

export function podStatus(object: KubeObject): Cell {
  const pod = object as Pod;
  const text = podStatusText(pod);
  let tone: Tone;
  if (okStatuses.has(text)) {
    const statuses = pod.status?.containerStatuses ?? [];
    tone = statuses.length > 0 && statuses.every((c) => c.ready) ? 'success' : 'warning';
  } else if (doneStatuses.has(text) || text === 'Unknown') {
    tone = 'neutral';
  } else if (pendingStatuses.has(text) || text.startsWith('Init:')) {
    tone = text.startsWith('Init:') && !/^Init:\d+\/\d+$/.test(text) ? 'danger' : 'warning';
  } else {
    tone = 'danger';
  }
  return { text, tone };
}

export function podNode(object: KubeObject): Cell {
  return (object as Pod).spec?.nodeName;
}

export function podIP(object: KubeObject): Cell {
  return (object as Pod).status?.podIP;
}

/* ---------- 工作负载 ---------- */

export function replicasReady(object: KubeObject): Cell {
  const o = object as ReplicasLike;
  return ratio(o.status?.readyReplicas, o.spec?.replicas ?? 1);
}

export function replicasUpdated(object: KubeObject): Cell {
  return (object as ReplicasLike).status?.updatedReplicas ?? 0;
}

export function replicasAvailable(object: KubeObject): Cell {
  return (object as ReplicasLike).status?.availableReplicas ?? 0;
}

export function daemonSetCounts(field: keyof NonNullable<DaemonSetLike['status']>) {
  return (object: KubeObject): Cell => (object as DaemonSetLike).status?.[field] ?? 0;
}

export function jobCompletions(object: KubeObject): Cell {
  const job = object as JobLike;
  return ratio(job.status?.succeeded, job.spec?.completions ?? 1);
}

export function jobStatus(object: KubeObject): Cell {
  const job = object as JobLike;
  const conditions = job.status?.conditions ?? [];
  const has = (type: string) => conditions.some((c) => c.type === type && c.status === 'True');
  if (has('Complete')) {
    return { text: 'Complete', tone: 'success' };
  }
  if (has('Failed')) {
    return { text: 'Failed', tone: 'danger' };
  }
  if (has('Suspended')) {
    return { text: 'Suspended', tone: 'neutral' };
  }
  return (job.status?.active ?? 0) > 0 ? { text: 'Running', tone: 'warning' } : { text: 'Pending', tone: 'warning' };
}

/** Job 的耗时：开始到完成；还在运行时到 now。 */
export function jobDuration(object: KubeObject, now: number): Cell {
  const status = (object as JobLike).status;
  if (status?.startTime === undefined) {
    return undefined;
  }
  const end = status.completionTime === undefined ? now : Date.parse(status.completionTime);
  return formatDuration((end - Date.parse(status.startTime)) / 1000);
}

export function cronJobSchedule(object: KubeObject): Cell {
  return (object as CronJobLike).spec?.schedule;
}

export function cronJobSuspend(object: KubeObject): Cell {
  return (object as CronJobLike).spec?.suspend === true
    ? { text: 'True', tone: 'warning' }
    : { text: 'False', tone: 'neutral' };
}

export function cronJobActive(object: KubeObject): Cell {
  return (object as CronJobLike).status?.active?.length ?? 0;
}

export function cronJobLastSchedule(object: KubeObject): Cell {
  return { time: (object as CronJobLike).status?.lastScheduleTime };
}

/* ---------- Service ---------- */

export function serviceType(object: KubeObject): Cell {
  return (object as ServiceLike).spec?.type ?? 'ClusterIP';
}

export function serviceClusterIP(object: KubeObject): Cell {
  return (object as ServiceLike).spec?.clusterIP;
}

export function serviceExternalIP(object: KubeObject): Cell {
  const svc = object as ServiceLike;
  const ingress = (svc.status?.loadBalancer?.ingress ?? []).map((i) => i.ip ?? i.hostname ?? '').filter((s) => s !== '');
  const ips = [...ingress, ...(svc.spec?.externalIPs ?? [])];
  return ips.length === 0 ? undefined : ips.join(',');
}

/** 端口：port[:nodePort]/协议，多个用逗号分隔，与 kubectl 一致。 */
export function servicePorts(object: KubeObject): Cell {
  const ports = (object as ServiceLike).spec?.ports ?? [];
  if (ports.length === 0) {
    return undefined;
  }
  return ports
    .map((p) => `${p.port}${p.nodePort === undefined ? '' : `:${p.nodePort}`}/${p.protocol ?? 'TCP'}`)
    .join(',');
}

/* ---------- ConfigMap、Secret ---------- */

export function dataCount(object: KubeObject): Cell {
  const o = object as DataLike;
  return Object.keys(o.data ?? {}).length + Object.keys(o.binaryData ?? {}).length;
}

export function secretType(object: KubeObject): Cell {
  return (object as DataLike).type ?? 'Opaque';
}

/* ---------- PVC ---------- */

const accessModeShort: Readonly<Record<string, string>> = {
  ReadWriteOnce: 'RWO',
  ReadOnlyMany: 'ROX',
  ReadWriteMany: 'RWX',
  ReadWriteOncePod: 'RWOP',
};

export function pvcStatus(object: KubeObject): Cell {
  const phase = (object as PvcLike).status?.phase;
  if (phase === undefined) {
    return undefined;
  }
  return { text: phase, tone: phase === 'Bound' ? 'success' : phase === 'Pending' ? 'warning' : 'danger' };
}

export function pvcCapacity(object: KubeObject): Cell {
  return (object as PvcLike).status?.capacity?.storage;
}

export function pvcAccessModes(object: KubeObject): Cell {
  const modes = (object as PvcLike).spec?.accessModes ?? [];
  return modes.length === 0 ? undefined : modes.map((m) => accessModeShort[m] ?? m).join(',');
}

export function pvcStorageClass(object: KubeObject): Cell {
  return (object as PvcLike).spec?.storageClassName;
}

export function pvcVolume(object: KubeObject): Cell {
  return (object as PvcLike).spec?.volumeName;
}

/* ---------- Event ---------- */

/** 事件最近一次发生的时间：lastTimestamp、series、eventTime，都没有时取创建时间。 */
export function eventLastSeen(object: KubeObject): string | undefined {
  const e = object as EventLike;
  return e.lastTimestamp ?? e.series?.lastObservedTime ?? e.eventTime ?? e.metadata.creationTimestamp;
}

export function eventType(object: KubeObject): Cell {
  const type = (object as EventLike).type;
  return type === undefined ? undefined : { text: type, tone: type === 'Warning' ? 'warning' : 'neutral' };
}

export function eventReason(object: KubeObject): Cell {
  return (object as EventLike).reason;
}

export function eventObject(object: KubeObject): Cell {
  const involved = (object as EventLike).involvedObject;
  return involved?.kind === undefined ? undefined : `${involved.kind}/${involved.name ?? ''}`;
}

export function eventMessage(object: KubeObject): Cell {
  return (object as EventLike).message;
}

export function eventCount(object: KubeObject): Cell {
  const e = object as EventLike;
  return e.count ?? e.series?.count ?? 1;
}

/** 事件按最近发生时间倒序。 */
export function compareEventsDesc(a: KubeObject, b: KubeObject): number {
  return (Date.parse(eventLastSeen(b) ?? '') || 0) - (Date.parse(eventLastSeen(a) ?? '') || 0);
}
