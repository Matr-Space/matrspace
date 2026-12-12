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

import type { NavContribution } from '@matrspace/sdk';
import { describe, expect, it } from 'vitest';

import { builtinNav, clusterNavPath, createShellRegistry, groupNav, navForScope } from './builtin';
import { shellMessages } from './i18n/messages';

describe('内置导航', () => {
  it('登记到外壳的登记表里', () => {
    expect(createShellRegistry().list('nav')).toEqual(builtinNav);
  });

  it('标题都是外壳消息表里的键', () => {
    for (const item of builtinNav) {
      expect(Object.keys(shellMessages['zh-CN'])).toContain(item.title);
    }
  });

  it('按作用域过滤，按 order 再按 id 排序', () => {
    const items: NavContribution[] = [
      { type: 'nav', id: 'b', scope: 'platform', title: 'x.b', path: '/b', order: 10 },
      { type: 'nav', id: 'a', scope: 'platform', title: 'x.a', path: '/a', order: 10 },
      { type: 'nav', id: 'c', scope: 'platform', title: 'x.c', path: '/c' },
      { type: 'nav', id: 'p', scope: 'project', title: 'x.p', path: '/p' },
    ];
    expect(navForScope(items, 'platform').map((item) => item.id)).toEqual(['c', 'a', 'b']);
    expect(navForScope(items, 'project').map((item) => item.id)).toEqual(['p']);
    expect(navForScope(items, 'cluster')).toEqual([]);
  });

  it('相邻的同组导航项归成一段，其余单列', () => {
    const sections = groupNav(navForScope(builtinNav, 'cluster'));
    expect(sections.map((s) => [s.group ?? '', s.items.map((i) => i.path)])).toEqual([
      ['', ['/nodes']],
      ['', ['/namespaces']],
      ['shell.navGroup.workloads', ['/deployments', '/statefulsets', '/daemonsets', '/jobs', '/cronjobs']],
      ['', ['/pods']],
      ['', ['/services']],
      ['shell.navGroup.config', ['/configmaps', '/secrets']],
      ['shell.navGroup.storage', ['/persistentvolumeclaims']],
      ['', ['/events']],
      ['', ['/api-resources']],
    ]);
  });

  it('集群作用域的 path 挂在 /clusters/<集群> 之下', () => {
    expect(clusterNavPath('host', '/pods')).toBe('/clusters/host/pods');
    expect(clusterNavPath('a/b', 'pods')).toBe('/clusters/a%2Fb/pods');
  });
});
