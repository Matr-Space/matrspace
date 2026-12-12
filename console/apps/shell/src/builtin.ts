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

import {
  createExtensionRegistry,
  type ExtensionRegistry,
  type NavContribution,
  type ScopeKind,
} from '@matrspace/sdk';

/**
 * 外壳的内置导航，与插件走同一个登记接口（总体设计 4.8：内置页面与扩展使用同一套 SDK）。
 *
 * path 的含义随作用域：
 * - platform：相对于控制台的前缀 /console（router.tsx 的 basepath）；
 * - cluster：相对于当前集群的页面 /console/clusters/<集群>，例如 /pods 落到 /console/clusters/host/pods。
 * 插件按 RFC 0003 §9.4 声明的 path 同样按作用域解释。
 * TODO(RFC 0003 §9.4)：workspace、project 作用域的导航与 path 的解释随项目视图补上。
 * TODO(总体设计 3.2、4.7)：内置模块（基础监控、GPU 监控、集群创建向导）按扩展点编写后在这里登记。
 */
function platform(id: string, title: string, path: string, order: number): NavContribution {
  return { type: 'nav', id: `shell.${id}`, scope: 'platform', title, path, order };
}

function cluster(resource: string, order: number): NavContribution {
  return {
    type: 'nav',
    id: `shell.cluster.${resource}`,
    scope: 'cluster',
    title: `shell.resource.${resource}`,
    path: `/${resource}`,
    order,
  };
}

export const builtinNav: readonly NavContribution[] = [
  platform('overview', 'shell.nav.overview', '/', 0),
  platform('clusters', 'shell.nav.clusters', '/clusters', 100),
  platform('workspaces', 'shell.nav.workspaces', '/workspaces', 200),
  platform('users', 'shell.nav.users', '/users', 300),
  cluster('nodes', 100),
  cluster('namespaces', 200),
  cluster('deployments', 300),
  cluster('statefulsets', 310),
  cluster('daemonsets', 320),
  cluster('jobs', 330),
  cluster('cronjobs', 340),
  cluster('pods', 400),
  cluster('services', 500),
  cluster('configmaps', 600),
  cluster('secrets', 610),
  cluster('persistentvolumeclaims', 700),
  cluster('events', 800),
  // 其余资源经通用资源浏览器（长连接规格 W13）。
  {
    type: 'nav',
    id: 'shell.cluster.apiResources',
    scope: 'cluster',
    title: 'shell.nav.allResources',
    path: '/api-resources',
    order: 900,
  },
];

/**
 * 侧栏里的分组：导航项 id → 分组标题的 i18n 键。分组只是外壳的展示方式，不进扩展点的契约；
 * 不在表里的（含插件的导航项）不分组。
 */
export const builtinNavGroups: Readonly<Record<string, string>> = {
  'shell.cluster.deployments': 'shell.navGroup.workloads',
  'shell.cluster.statefulsets': 'shell.navGroup.workloads',
  'shell.cluster.daemonsets': 'shell.navGroup.workloads',
  'shell.cluster.jobs': 'shell.navGroup.workloads',
  'shell.cluster.cronjobs': 'shell.navGroup.workloads',
  'shell.cluster.configmaps': 'shell.navGroup.config',
  'shell.cluster.secrets': 'shell.navGroup.config',
  'shell.cluster.persistentvolumeclaims': 'shell.navGroup.storage',
};

/** 创建外壳的登记表，并登记内置项。 */
export function createShellRegistry(): ExtensionRegistry {
  const registry = createExtensionRegistry();
  for (const item of builtinNav) {
    registry.register(item);
  }
  return registry;
}

/** 取某个作用域的导航项，按 order 升序，order 相同按 id。 */
export function navForScope(items: readonly NavContribution[], scope: ScopeKind): NavContribution[] {
  return items
    .filter((item) => item.scope === scope)
    .sort((a, b) => (a.order ?? 0) - (b.order ?? 0) || a.id.localeCompare(b.id));
}

/** 侧栏的一段：不分组的单项，或者同一分组的相邻几项。 */
export interface NavSection {
  /** 分组标题的 i18n 键；不分组时为 undefined。 */
  group?: string;
  items: NavContribution[];
}

/** 按 builtinNavGroups 把相邻的同组导航项归成一段，保持原有顺序。 */
export function groupNav(
  items: readonly NavContribution[],
  groups: Readonly<Record<string, string>> = builtinNavGroups,
): NavSection[] {
  const sections: NavSection[] = [];
  for (const item of items) {
    const group = groups[item.id];
    const last = sections.at(-1);
    if (group !== undefined && last?.group === group) {
      last.items.push(item);
    } else {
      sections.push({ group, items: [item] });
    }
  }
  return sections;
}

/** 集群作用域的导航项在路由里的路径：/clusters/<集群><path>。 */
export function clusterNavPath(clusterName: string, path: string): string {
  return `/clusters/${encodeURIComponent(clusterName)}${path.startsWith('/') ? path : `/${path}`}`;
}
