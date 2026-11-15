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
 * path 相对于控制台的前缀 /console（router.tsx 的 basepath）；插件按 RFC 0003 §9.4 声明的 path 同样挂在这个前缀之下。
 * TODO(总体设计 3.2、4.7)：内置模块（基础监控、GPU 监控、集群创建向导）按扩展点编写后在这里登记。
 */
export const builtinNav: readonly NavContribution[] = [
  { type: 'nav', id: 'shell.home', scope: 'platform', title: 'shell.nav.home', path: '/', order: 0 },
  { type: 'nav', id: 'shell.clusters', scope: 'platform', title: 'shell.nav.clusters', path: '/clusters', order: 100 },
];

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
