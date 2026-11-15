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

import { describe, expect, it } from 'vitest';

import { createExtensionRegistry } from './registry';
import { contributionTypes, type NavContribution, type RouteContribution } from './types';

const home: NavContribution = { type: 'nav', id: 'home', scope: 'platform', title: 'shell.nav.home', path: '/' };
const clusters: NavContribution = {
  type: 'nav',
  id: 'clusters',
  scope: 'platform',
  title: 'shell.nav.clusters',
  path: '/clusters',
  order: 100,
};
const clustersRoute: RouteContribution = {
  type: 'route',
  id: 'clusters',
  scope: 'platform',
  path: '/clusters',
  component: () => Promise.resolve({ default: () => null }),
};

describe('扩展点登记表', () => {
  it('按扩展点种类分开登记，并保持登记顺序', () => {
    const registry = createExtensionRegistry();
    registry.register(home);
    registry.register(clustersRoute);
    registry.register(clusters);
    expect(registry.list('nav')).toEqual([home, clusters]);
    expect(registry.list('route')).toEqual([clustersRoute]);
    expect(registry.list('resourceTab')).toEqual([]);
  });

  it('同一扩展点内 id 重复时抛错，不同扩展点之间可以同名', () => {
    const registry = createExtensionRegistry();
    registry.register(clusters);
    registry.register(clustersRoute);
    expect(() => registry.register({ ...clusters })).toThrow(/already registered/);
  });

  it('撤销函数移除登记项，重复撤销无副作用', () => {
    const registry = createExtensionRegistry();
    const unregister = registry.register(home);
    registry.register(clusters);
    unregister();
    unregister();
    expect(registry.list('nav')).toEqual([clusters]);
  });

  it('list 返回副本，调用方改动不影响登记表', () => {
    const registry = createExtensionRegistry();
    registry.register(home);
    const listed = registry.list('nav') as NavContribution[];
    listed.pop();
    expect(registry.list('nav')).toHaveLength(1);
  });

  it('覆盖总体设计 4.7 的九类前端扩展点', () => {
    expect(contributionTypes).toHaveLength(9);
    expect(new Set(contributionTypes).size).toBe(9);
  });
});
