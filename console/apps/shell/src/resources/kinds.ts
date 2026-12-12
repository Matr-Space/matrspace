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

import type { KubeObject, ObjectRef, ResourceRef } from '@matrspace/sdk';

import * as col from './columns';
import type { ResourceColumn } from './columns';
import type { TemplateName } from './manifest';

/*
 * 资源浏览的配置：每类资源一项（GVR、作用范围、定制列与能力开关），列表页与详情页都按它渲染，
 * 不为每种资源单写页面。路由 /clusters/<集群>/<resource> 里的 resource 就是这里的 resource。
 */

export interface ResourceKind {
  /** 资源的复数名，也是路由与导航里的名字。 */
  resource: string;
  group: string;
  version: string;
  kind: string;
  namespaced: boolean;
  /** 名称、命名空间、创建时间之外的列。 */
  columns: readonly ResourceColumn[];
  /**
   * 只读：不提供创建、编辑与删除，也不发访问检查。只给没有写语义的资源（事件由集群产生）。
   * 其余资源的创建、编辑、删除、扩缩与回滚一律按 SelfSubjectAccessReview 的结果显示（api/access.ts，
   * 长连接规格 W12），不在这里写死：同一类资源在 hub 的系统命名空间里只读、在成员集群上可写。
   */
  readOnly?: boolean;
  /** 可以经 /scale 子资源扩缩。 */
  scalable?: boolean;
  /** 有日志页签（Pod）。 */
  logs?: boolean;
  /** 有“容器组”页签：按 spec.selector 列出它的 Pod，带看日志的入口（工作负载，长连接规格 W11）。 */
  pods?: true;
  /**
   * 有“版本记录”页签与回滚（长连接规格 W11）：Deployment 的历史是 ReplicaSet，StatefulSet 与 DaemonSet 的
   * 是 ControllerRevision。
   */
  rollout?: 'replicaSet' | 'controllerRevision';
  /** 敏感数据（Secret）：值默认隐藏，点“显示”才解码。 */
  sensitive?: boolean;
  /** “从 YAML 创建”默认用的模板。 */
  template?: TemplateName;
  /** 列表的默认排序；不给时按名字。 */
  compare?: (a: KubeObject, b: KubeObject) => number;
}

function c(
  id: string,
  value: ResourceColumn['value'],
  options: Pick<ResourceColumn, 'align' | 'mono' | 'wrap'> = {},
): ResourceColumn {
  return { id, title: `shell.col.${id}`, value, ...options };
}

export const browsableResources: readonly ResourceKind[] = [
  {
    resource: 'nodes',
    group: '',
    version: 'v1',
    kind: 'Node',
    namespaced: false,
    columns: [
      c('status', col.nodeStatus),
      c('roles', col.nodeRoles),
      c('version', col.nodeVersion),
      c('internalIP', col.nodeInternalIP, { mono: true }),
    ],
  },
  {
    resource: 'namespaces',
    group: '',
    version: 'v1',
    kind: 'Namespace',
    namespaced: false,
    columns: [c('status', col.namespacePhase), c('project', col.namespaceProject)],
  },
  {
    resource: 'deployments',
    group: 'apps',
    version: 'v1',
    kind: 'Deployment',
    namespaced: true,
    scalable: true,
    pods: true,
    rollout: 'replicaSet',
    template: 'Deployment',
    columns: [
      c('ready', col.replicasReady),
      c('upToDate', col.replicasUpdated, { align: 'end' }),
      c('available', col.replicasAvailable, { align: 'end' }),
    ],
  },
  {
    resource: 'statefulsets',
    group: 'apps',
    version: 'v1',
    kind: 'StatefulSet',
    namespaced: true,
    scalable: true,
    pods: true,
    rollout: 'controllerRevision',
    template: 'StatefulSet',
    columns: [c('ready', col.replicasReady)],
  },
  {
    resource: 'daemonsets',
    group: 'apps',
    version: 'v1',
    kind: 'DaemonSet',
    namespaced: true,
    pods: true,
    rollout: 'controllerRevision',
    template: 'Deployment',
    columns: [
      c('desired', col.daemonSetCounts('desiredNumberScheduled'), { align: 'end' }),
      c('current', col.daemonSetCounts('currentNumberScheduled'), { align: 'end' }),
      c('readyCount', col.daemonSetCounts('numberReady'), { align: 'end' }),
      c('upToDate', col.daemonSetCounts('updatedNumberScheduled'), { align: 'end' }),
      c('available', col.daemonSetCounts('numberAvailable'), { align: 'end' }),
    ],
  },
  {
    resource: 'jobs',
    group: 'batch',
    version: 'v1',
    kind: 'Job',
    namespaced: true,
    pods: true,
    template: 'Deployment',
    columns: [c('status', col.jobStatus), c('completions', col.jobCompletions), c('duration', col.jobDuration)],
  },
  {
    resource: 'cronjobs',
    group: 'batch',
    version: 'v1',
    kind: 'CronJob',
    namespaced: true,
    template: 'Deployment',
    columns: [
      c('schedule', col.cronJobSchedule, { mono: true }),
      c('suspend', col.cronJobSuspend),
      c('active', col.cronJobActive, { align: 'end' }),
      c('lastSchedule', col.cronJobLastSchedule),
    ],
  },
  {
    resource: 'pods',
    group: '',
    version: 'v1',
    kind: 'Pod',
    namespaced: true,
    logs: true,
    template: 'Deployment',
    columns: [
      c('ready', col.podReady),
      c('status', col.podStatus),
      c('restarts', col.podRestarts, { align: 'end' }),
      c('node', col.podNode),
      c('podIP', col.podIP, { mono: true }),
    ],
  },
  {
    resource: 'services',
    group: '',
    version: 'v1',
    kind: 'Service',
    namespaced: true,
    template: 'Service',
    columns: [
      c('type', col.serviceType),
      c('clusterIP', col.serviceClusterIP, { mono: true }),
      c('externalIP', col.serviceExternalIP, { mono: true }),
      c('ports', col.servicePorts, { mono: true }),
    ],
  },
  {
    resource: 'configmaps',
    group: '',
    version: 'v1',
    kind: 'ConfigMap',
    namespaced: true,
    template: 'ConfigMap',
    columns: [c('data', col.dataCount, { align: 'end' })],
  },
  {
    resource: 'secrets',
    group: '',
    version: 'v1',
    kind: 'Secret',
    namespaced: true,
    sensitive: true,
    template: 'Secret',
    columns: [c('secretType', col.secretType), c('data', col.dataCount, { align: 'end' })],
  },
  {
    resource: 'persistentvolumeclaims',
    group: '',
    version: 'v1',
    kind: 'PersistentVolumeClaim',
    namespaced: true,
    template: 'Deployment',
    columns: [
      c('status', col.pvcStatus),
      c('volume', col.pvcVolume),
      c('capacity', col.pvcCapacity),
      c('accessModes', col.pvcAccessModes),
      c('storageClass', col.pvcStorageClass),
    ],
  },
  {
    resource: 'events',
    group: '',
    version: 'v1',
    kind: 'Event',
    namespaced: true,
    readOnly: true,
    compare: col.compareEventsDesc,
    columns: [
      c('eventType', col.eventType),
      c('reason', col.eventReason),
      c('object', col.eventObject),
      c('message', col.eventMessage, { wrap: true }),
      c('count', col.eventCount, { align: 'end' }),
      c('lastSeen', (object) => ({ time: col.eventLastSeen(object) })),
    ],
  },
];

/** 按路由里的资源名取配置。 */
export function findResourceKind(resource: string): ResourceKind | undefined {
  return browsableResources.find((kind) => kind.resource === resource);
}

/** 资源标题的 i18n 键（导航、列表页标题共用）。 */
export function resourceTitleKey(resource: string): string {
  return `shell.resource.${resource}`;
}

/** 某个集群里一类资源的位置；namespace 不填时列出全部命名空间。 */
export function kindRef(kind: ResourceKind, cluster: string, namespace?: string): ResourceRef {
  return {
    cluster,
    group: kind.group,
    version: kind.version,
    resource: kind.resource,
    namespace: kind.namespaced ? namespace : undefined,
  };
}

/** 某个集群里一个对象的位置。 */
export function kindObjectRef(kind: ResourceKind, cluster: string, name: string, namespace?: string): ObjectRef {
  return { ...kindRef(kind, cluster, namespace), name };
}

/** 按名字过滤（包含，不区分大小写），再按配置的顺序排序。 */
export function filterAndSort<T extends KubeObject>(kind: ResourceKind, items: readonly T[], query: string): T[] {
  const q = query.trim().toLowerCase();
  const filtered = q === '' ? [...items] : items.filter((item) => item.metadata.name.toLowerCase().includes(q));
  const byName = (a: T, b: T) =>
    (a.metadata.namespace ?? '').localeCompare(b.metadata.namespace ?? '') || a.metadata.name.localeCompare(b.metadata.name);
  return filtered.sort(kind.compare ?? byName);
}
