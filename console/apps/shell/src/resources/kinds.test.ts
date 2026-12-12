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
import { describe, expect, it } from 'vitest';

import { builtinNav } from '../builtin';
import { browsableResources, filterAndSort, findResourceKind, kindObjectRef, kindRef } from './kinds';
import { lookupResource } from './manifest';

const o = (name: string, namespace?: string): KubeObject => ({ apiVersion: 'v1', kind: 'X', metadata: { name, namespace } });

describe('资源浏览的配置', () => {
  it('每类资源都在 kind 映射表里，作用范围一致', () => {
    for (const kind of browsableResources) {
      const info = lookupResource(kind.group, kind.resource);
      expect(info?.kind).toBe(kind.kind);
      expect(info?.namespaced).toBe(kind.namespaced);
    }
  });

  it('集群导航的每一项都对应一类资源（“全部资源”除外）', () => {
    for (const item of builtinNav.filter((n) => n.scope === 'cluster' && n.id !== 'shell.cluster.apiResources')) {
      expect(findResourceKind(item.path.slice(1))).toBeDefined();
    }
  });

  it('列 id 在同一类资源里不重复', () => {
    for (const kind of browsableResources) {
      const ids = kind.columns.map((c) => c.id);
      expect(new Set(ids).size).toBe(ids.length);
    }
  });

  it('集群级资源忽略命名空间', () => {
    const nodes = findResourceKind('nodes');
    const pods = findResourceKind('pods');
    if (nodes === undefined || pods === undefined) {
      throw new Error('missing kinds');
    }
    expect(kindRef(nodes, 'host', 'ignored')).toEqual({ cluster: 'host', group: '', version: 'v1', resource: 'nodes', namespace: undefined });
    expect(kindObjectRef(pods, 'host', 'p', 'n')).toEqual({
      cluster: 'host',
      group: '',
      version: 'v1',
      resource: 'pods',
      namespace: 'n',
      name: 'p',
    });
  });

  it('按名字过滤（不区分大小写），按命名空间再按名字排序', () => {
    const pods = findResourceKind('pods');
    if (pods === undefined) {
      throw new Error('missing pods');
    }
    const items = [o('web-2', 'b'), o('Web-1', 'b'), o('db', 'a'), o('web-0', 'a')];
    expect(filterAndSort(pods, items, '').map((i) => i.metadata.name)).toEqual(['db', 'web-0', 'Web-1', 'web-2']);
    expect(filterAndSort(pods, items, ' WEB ').map((i) => i.metadata.name)).toEqual(['web-0', 'Web-1', 'web-2']);
  });
});
