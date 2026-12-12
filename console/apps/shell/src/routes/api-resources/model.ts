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

import type { ApiResource, ResourceTableColumn } from '@matrspace/sdk';

import { browsableResources, type ResourceKind } from '../../resources/kinds';

/*
 * 通用资源浏览器（“全部资源”，长连接规格 W13；总体设计 4.8 路径 (a)）的纯函数：路由参数、目录的分组与搜索、
 * Table 单元格的显示。页面在同目录的 catalog.tsx、list.tsx、detail.tsx。
 */

/** 路由里核心组写作 core（路径段不能为空）。 */
export const CORE_GROUP_PARAM = 'core';

export function groupParam(group: string): string {
  return group === '' ? CORE_GROUP_PARAM : group;
}

export function groupFromParam(param: string): string {
  return param === CORE_GROUP_PARAM ? '' : param;
}

/** 平台资源组：经 hub 的 /apis 在平台页面里管理，目录里不列（与“从 YAML 创建”拒绝平台资源一致）。 */
export function isPlatformGroup(group: string): boolean {
  return group === 'matrspace.com' || group.endsWith('.matrspace.com');
}

/** 已有精修页面的资源（同组同名）：目录里直接链到精修页。 */
export function curatedKind(resource: Pick<ApiResource, 'group' | 'resource'>): ResourceKind | undefined {
  return browsableResources.find((k) => k.group === resource.group && k.resource === resource.resource);
}

/** 是否匹配搜索词：资源名、kind、简称、组或分类里包含它（不区分大小写）。 */
export function matchesQuery(resource: ApiResource, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (q === '') {
    return true;
  }
  return [resource.resource, resource.kind, resource.group, ...resource.shortNames, ...resource.categories].some((text) =>
    text.toLowerCase().includes(q),
  );
}

/** 目录里的一组：同一个 API 组的资源，按资源名排序。 */
export interface ApiGroupSection {
  group: string;
  version: string;
  resources: ApiResource[];
}

/** 按组分段：核心组在前，其余按组名；去掉平台资源组。 */
export function groupResources(resources: readonly ApiResource[], query = ''): ApiGroupSection[] {
  const groups = new Map<string, ApiResource[]>();
  for (const r of resources) {
    if (isPlatformGroup(r.group) || !matchesQuery(r, query)) {
      continue;
    }
    groups.set(r.group, [...(groups.get(r.group) ?? []), r]);
  }
  return [...groups.entries()]
    .sort(([a], [b]) => (a === '' ? -1 : b === '' ? 1 : a.localeCompare(b)))
    .map(([group, list]) => ({
      group,
      version: list[0]?.version ?? '',
      resources: [...list].sort((a, b) => a.resource.localeCompare(b.resource)),
    }));
}

/** 在发现结果里找某类资源。 */
export function findApiResource(resources: readonly ApiResource[] | undefined, group: string, version: string, resource: string): ApiResource | undefined {
  return resources?.find((r) => r.group === group && r.resource === resource && r.version === version) ??
    resources?.find((r) => r.group === group && r.resource === resource);
}

/** Table 里默认显示的列（priority 为 0）。 */
export function visibleColumns(columns: readonly ResourceTableColumn[]): { column: ResourceTableColumn; index: number }[] {
  return columns.map((column, index) => ({ column, index })).filter(({ column }) => column.priority === 0);
}

/** 名字列：format 为 name 的那一列；没有时第一列。 */
export function nameColumnIndex(columns: readonly ResourceTableColumn[]): number {
  const index = columns.findIndex((c) => c.format === 'name');
  return index < 0 ? 0 : index;
}

/**
 * 单元格的文字。单元格来自成员集群，只当作文字显示（React 转义），不当作 HTML；对象与数组写成 JSON。
 * date 类型的列由页面另按相对时间显示。
 */
export function cellText(value: unknown): string {
  if (value === null || value === undefined || value === '') {
    return '—';
  }
  if (typeof value === 'string') {
    return value;
  }
  if (typeof value === 'number' || typeof value === 'boolean') {
    return String(value);
  }
  return JSON.stringify(value);
}
