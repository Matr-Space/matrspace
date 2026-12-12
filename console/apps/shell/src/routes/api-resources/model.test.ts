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
import { describe, expect, it } from 'vitest';

import { cellText, curatedKind, findApiResource, groupFromParam, groupParam, groupResources, matchesQuery, nameColumnIndex, visibleColumns } from './model';

const r = (group: string, resource: string, kind: string, extra: Partial<ApiResource> = {}): ApiResource => ({
  group,
  version: 'v1',
  resource,
  kind,
  namespaced: true,
  verbs: ['list'],
  shortNames: [],
  categories: [],
  ...extra,
});

describe('通用资源浏览器的纯函数', () => {
  it('核心组在路由里写作 core，往返不变', () => {
    expect(groupParam('')).toBe('core');
    expect(groupFromParam('core')).toBe('');
    expect(groupFromParam(groupParam('apps'))).toBe('apps');
  });

  it('按组分段：核心组在前，其余按组名；组内按资源名；平台资源组不列', () => {
    const sections = groupResources([
      r('apps', 'replicasets', 'ReplicaSet'),
      r('example.com', 'widgets', 'Widget'),
      r('', 'pods', 'Pod'),
      r('apps', 'deployments', 'Deployment'),
      r('', 'configmaps', 'ConfigMap'),
      r('cluster.matrspace.com', 'clusters', 'Cluster', { version: 'v1alpha1' }),
      r('matrspace.com', 'x', 'X'),
    ]);
    expect(sections.map((s) => [s.group, s.resources.map((x) => x.resource)])).toEqual([
      ['', ['configmaps', 'pods']],
      ['apps', ['deployments', 'replicasets']],
      ['example.com', ['widgets']],
    ]);
  });

  it('搜索：资源名、kind、简称、组与分类，不区分大小写', () => {
    const widget = r('example.com', 'widgets', 'Widget', { shortNames: ['wd'], categories: ['toys'] });
    for (const q of ['WIDG', 'widget', 'wd', 'example', 'toys', '  ']) {
      expect(matchesQuery(widget, q)).toBe(true);
    }
    expect(matchesQuery(widget, 'pod')).toBe(false);
    expect(groupResources([widget, r('', 'pods', 'Pod', { shortNames: ['po'] })], 'po').map((s) => s.group)).toEqual(['']);
  });

  it('有精修页的资源（同组同名）', () => {
    expect(curatedKind({ group: 'apps', resource: 'deployments' })?.kind).toBe('Deployment');
    expect(curatedKind({ group: 'apps', resource: 'replicasets' })).toBeUndefined();
    // 同名不同组不算（events.k8s.io 的 events 没有精修页）。
    expect(curatedKind({ group: 'events.k8s.io', resource: 'events' })).toBeUndefined();
  });

  it('在发现结果里找资源：同版本优先，版本对不上时按组与名字', () => {
    const list = [r('autoscaling', 'horizontalpodautoscalers', 'HorizontalPodAutoscaler', { version: 'v2' })];
    expect(findApiResource(list, 'autoscaling', 'v2', 'horizontalpodautoscalers')?.version).toBe('v2');
    expect(findApiResource(list, 'autoscaling', 'v1', 'horizontalpodautoscalers')?.version).toBe('v2');
    expect(findApiResource(list, 'autoscaling', 'v2', 'nope')).toBeUndefined();
    expect(findApiResource(undefined, 'a', 'v1', 'b')).toBeUndefined();
  });

  it('Table：只显示 priority 为 0 的列；名字列按 format 找', () => {
    const col = (name: string, priority: number, format = ''): ResourceTableColumn => ({ name, type: 'string', format, description: '', priority });
    const columns = [col('Desired', 0), col('Name', 0, 'name'), col('Images', 1)];
    expect(visibleColumns(columns).map(({ column, index }) => [column.name, index])).toEqual([
      ['Desired', 0],
      ['Name', 1],
    ]);
    expect(nameColumnIndex(columns)).toBe(1);
    expect(nameColumnIndex([col('A', 0)])).toBe(0);
  });

  it('单元格只当文字：对象写成 JSON，空值写“—”', () => {
    expect(cellText('<b>x</b>')).toBe('<b>x</b>');
    expect(cellText(3)).toBe('3');
    expect(cellText(false)).toBe('false');
    expect(cellText(null)).toBe('—');
    expect(cellText('')).toBe('—');
    expect(cellText({ a: [1] })).toBe('{"a":[1]}');
  });
});
