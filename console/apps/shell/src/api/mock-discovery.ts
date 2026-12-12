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

import { formatDuration } from '../lib/time';
import { kindTable } from '../resources/manifest';

/*
 * 模拟网关的 API 发现与 Table 响应（通用资源浏览器，长连接规格 W13）：
 * - 成员路径上有哪些资源：kind 映射表里的内置资源，加一个模拟的 CRD（example.com/v1 Widget），
 *   一个只能 create 的资源（selfsubjectaccessreviews，发现里有、浏览器应跳过）；host（hub）上另有平台资源组。
 * - /api、/apis：Accept 要聚合发现 v2 时给 APIGroupDiscoveryList，否则给旧格式（APIVersions、APIGroupList），
 *   旧格式的 /api/<v>、/apis/<组>/<v> 给 APIResourceList（含 pods/log 这样的子资源）。
 * - Accept 带 as=Table 的列表与读取给 meta.k8s.io/v1 Table：ReplicaSet、ControllerRevision 与 Widget 有自己的列，
 *   其余按 kube-apiserver 的默认转换（Name、Created At）。
 */

export interface MockApiResource {
  group: string;
  version: string;
  resource: string;
  kind: string;
  namespaced: boolean;
  verbs: string[];
  shortNames?: string[];
  categories?: string[];
  subresources?: string[];
}

const allVerbs = ['create', 'delete', 'deletecollection', 'get', 'list', 'patch', 'update', 'watch'];

const shortNames: Readonly<Record<string, string[]>> = {
  pods: ['po'],
  services: ['svc'],
  configmaps: ['cm'],
  namespaces: ['ns'],
  nodes: ['no'],
  deployments: ['deploy'],
  replicasets: ['rs'],
  statefulsets: ['sts'],
  daemonsets: ['ds'],
  persistentvolumeclaims: ['pvc'],
  persistentvolumes: ['pv'],
  serviceaccounts: ['sa'],
  cronjobs: ['cj'],
  ingresses: ['ing'],
  horizontalpodautoscalers: ['hpa'],
  customresourcedefinitions: ['crd', 'crds'],
};

const subresources: Readonly<Record<string, string[]>> = {
  pods: ['log', 'exec', 'attach', 'portforward', 'status'],
  deployments: ['scale', 'status'],
  statefulsets: ['scale', 'status'],
  replicasets: ['scale', 'status'],
};

/** 模拟的 CRD 的组。 */
export const mockCrdGroup = 'example.com';

const memberResources: readonly MockApiResource[] = [
  ...kindTable.map(
    (k): MockApiResource => ({
      ...k,
      verbs: allVerbs,
      shortNames: shortNames[k.resource],
      categories: ['pods', 'services', 'deployments', 'statefulsets', 'daemonsets', 'replicasets', 'jobs', 'cronjobs'].includes(k.resource)
        ? ['all']
        : undefined,
      subresources: k.group === '' || k.group === 'apps' ? subresources[k.resource] : undefined,
    }),
  ),
  {
    group: 'authorization.k8s.io',
    version: 'v1',
    resource: 'selfsubjectaccessreviews',
    kind: 'SelfSubjectAccessReview',
    namespaced: false,
    verbs: ['create'],
  },
  { group: mockCrdGroup, version: 'v1', resource: 'widgets', kind: 'Widget', namespaced: true, verbs: allVerbs, shortNames: ['wd'] },
];

const platformResources: readonly MockApiResource[] = [
  { group: 'cluster.matrspace.com', version: 'v1alpha1', resource: 'clusters', kind: 'Cluster', namespaced: false, verbs: allVerbs },
  { group: 'tenant.matrspace.com', version: 'v1alpha1', resource: 'workspaces', kind: 'Workspace', namespaced: false, verbs: allVerbs },
  { group: 'tenant.matrspace.com', version: 'v1alpha1', resource: 'projects', kind: 'Project', namespaced: true, verbs: allVerbs },
  { group: 'iam.matrspace.com', version: 'v1alpha1', resource: 'users', kind: 'User', namespaced: false, verbs: allVerbs },
];

/** 某个集群上的资源。hub 自己（host）另有平台资源组的 CRD。 */
export function mockClusterResources(cluster: string, hub: string): readonly MockApiResource[] {
  return cluster === hub ? [...memberResources, ...platformResources] : memberResources;
}

/** 按组与资源名查（作用范围、kind）。 */
export function findMockResource(resources: readonly MockApiResource[], group: string, resource: string): MockApiResource | undefined {
  return resources.find((r) => r.group === group && r.resource === resource);
}

/** 按组与 kind 查。 */
export function findMockKind(resources: readonly MockApiResource[], group: string, kind: string): MockApiResource | undefined {
  return resources.find((r) => r.group === group && r.kind === kind);
}

function groupsOf(resources: readonly MockApiResource[]): Map<string, MockApiResource[]> {
  const groups = new Map<string, MockApiResource[]>();
  for (const r of resources) {
    groups.set(r.group, [...(groups.get(r.group) ?? []), r]);
  }
  return groups;
}

/** Accept 是否要聚合发现 v2。 */
export function wantsAggregatedDiscovery(accept: string | null): boolean {
  return (accept ?? '').split(',').some((part) => {
    const params = part.split(';').map((p) => p.trim());
    return params.includes('g=apidiscovery.k8s.io') && params.includes('v=v2') && params.includes('as=APIGroupDiscoveryList');
  });
}

/** Accept 是否要 Table。 */
export function wantsTable(accept: string | null): boolean {
  return (accept ?? '').split(',').some((part) => {
    const params = part.split(';').map((p) => p.trim());
    return params.includes('as=Table') && params.includes('g=meta.k8s.io');
  });
}

/** /api（core 为真）或 /apis 的聚合发现 v2。 */
export function aggregatedDiscovery(resources: readonly MockApiResource[], core: boolean): unknown {
  const items = [...groupsOf(resources)]
    .filter(([group]) => (group === '') === core)
    .map(([group, list]) => ({
      metadata: group === '' ? { creationTimestamp: null } : { name: group, creationTimestamp: null },
      versions: [
        {
          version: list[0]?.version ?? 'v1',
          resources: list.map((r) => ({
            resource: r.resource,
            responseKind: { group: '', version: '', kind: r.kind },
            scope: r.namespaced ? 'Namespaced' : 'Cluster',
            singularResource: r.kind.toLowerCase(),
            verbs: r.verbs,
            ...(r.shortNames === undefined ? {} : { shortNames: r.shortNames }),
            ...(r.categories === undefined ? {} : { categories: r.categories }),
            ...(r.subresources === undefined
              ? {}
              : {
                  subresources: r.subresources.map((sub) => ({
                    subresource: sub,
                    responseKind: { group: '', version: '', kind: r.kind },
                    verbs: ['get'],
                  })),
                }),
          })),
          freshness: 'Current',
        },
      ],
    }));
  return { kind: 'APIGroupDiscoveryList', apiVersion: 'apidiscovery.k8s.io/v2', metadata: {}, items };
}

/** 旧格式的 /api（APIVersions）或 /apis（APIGroupList）。 */
export function legacyDiscovery(resources: readonly MockApiResource[], core: boolean): unknown {
  if (core) {
    return { kind: 'APIVersions', versions: ['v1'], serverAddressByClientCIDRs: [] };
  }
  const groups = [...groupsOf(resources)]
    .filter(([group]) => group !== '')
    .map(([group, list]) => {
      const version = list[0]?.version ?? 'v1';
      const gv = { groupVersion: `${group}/${version}`, version };
      return { name: group, versions: [gv], preferredVersion: gv };
    });
  return { kind: 'APIGroupList', apiVersion: 'v1', groups };
}

/** 旧格式的 /api/<v>、/apis/<组>/<v>（APIResourceList，子资源写成 资源/子资源）；没有这个组版本时 undefined。 */
export function apiResourceList(resources: readonly MockApiResource[], group: string, version: string): unknown {
  const list = resources.filter((r) => r.group === group && r.version === version);
  if (list.length === 0) {
    return undefined;
  }
  return {
    kind: 'APIResourceList',
    apiVersion: 'v1',
    groupVersion: group === '' ? version : `${group}/${version}`,
    resources: list.flatMap((r) => [
      {
        name: r.resource,
        singularName: r.kind.toLowerCase(),
        namespaced: r.namespaced,
        kind: r.kind,
        verbs: r.verbs,
        ...(r.shortNames === undefined ? {} : { shortNames: r.shortNames }),
        ...(r.categories === undefined ? {} : { categories: r.categories }),
      },
      ...(r.subresources ?? []).map((sub) => ({ name: `${r.resource}/${sub}`, singularName: '', namespaced: r.namespaced, kind: r.kind, verbs: ['get'] })),
    ]),
  };
}

interface Column {
  name: string;
  type: string;
  format?: string;
  priority?: number;
  cell: (object: Obj, now: number) => unknown;
}

type Obj = KubeObject & Record<string, unknown>;

function age(object: KubeObject, now: number): string {
  const created = Date.parse(object.metadata.creationTimestamp ?? '');
  return Number.isNaN(created) ? '<unknown>' : formatDuration((now - created) / 1000);
}

function record(value: unknown): Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

function text(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function templateContainers(object: Obj): { name: string; image: string }[] {
  const containers = record(record(record(object.spec).template).spec).containers;
  return Array.isArray(containers) ? containers.map((c) => ({ name: text(record(c).name), image: text(record(c).image) })) : [];
}

const nameColumn: Column = { name: 'Name', type: 'string', format: 'name', cell: (o) => o.metadata.name };

const printers: Readonly<Record<string, readonly Column[]>> = {
  replicasets: [
    nameColumn,
    { name: 'Desired', type: 'integer', cell: (o) => Number(record(o.spec).replicas ?? 0) },
    { name: 'Current', type: 'integer', cell: (o) => Number(record(o.status).replicas ?? 0) },
    { name: 'Ready', type: 'integer', cell: (o) => Number(record(o.status).readyReplicas ?? 0) },
    { name: 'Age', type: 'string', cell: age },
    { name: 'Containers', type: 'string', priority: 1, cell: (o) => templateContainers(o).map((c) => c.name).join(',') },
    { name: 'Images', type: 'string', priority: 1, cell: (o) => templateContainers(o).map((c) => c.image).join(',') },
  ],
  controllerrevisions: [
    nameColumn,
    {
      name: 'Controller',
      type: 'string',
      cell: (o) => {
        const owner = o.metadata.ownerReferences?.find((r) => r.controller === true);
        return owner === undefined ? '<none>' : `${owner.kind.toLowerCase()}.${owner.apiVersion.split('/')[0] ?? ''}/${owner.name}`;
      },
    },
    { name: 'Revision', type: 'integer', cell: (o) => Number(o.revision ?? 0) },
    { name: 'Age', type: 'string', cell: age },
  ],
  widgets: [
    nameColumn,
    { name: 'Color', type: 'string', cell: (o) => text(record(o.spec).color) },
    { name: 'Size', type: 'integer', priority: 1, cell: (o) => Number(record(o.spec).size ?? 0) },
    { name: 'Age', type: 'date', cell: (o) => o.metadata.creationTimestamp ?? '' },
  ],
};

const defaultColumns: readonly Column[] = [nameColumn, { name: 'Created At', type: 'date', cell: (o) => o.metadata.creationTimestamp ?? '' }];

/** 把一组对象转成 Table；listMeta 是列表的元数据（单个对象时为空）。 */
export function toTable(resource: string, objects: readonly KubeObject[], listMeta: Record<string, unknown>, now = Date.now()): unknown {
  const columns = printers[resource] ?? defaultColumns;
  return {
    kind: 'Table',
    apiVersion: 'meta.k8s.io/v1',
    metadata: listMeta,
    columnDefinitions: columns.map((c) => ({
      name: c.name,
      type: c.type,
      format: c.format ?? '',
      description: '',
      priority: c.priority ?? 0,
    })),
    rows: objects.map((o) => ({
      cells: columns.map((c) => c.cell(o as Obj, now)),
      object: { kind: 'PartialObjectMetadata', apiVersion: 'meta.k8s.io/v1', metadata: o.metadata },
    })),
  };
}
