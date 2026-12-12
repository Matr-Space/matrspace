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

import { TABLE_ACCEPT, TableFormatError, toResourceTable } from './table';

/** kube-apiserver 对 replicasets 的 Table 响应的节选。 */
const replicaSetTable = {
  kind: 'Table',
  apiVersion: 'meta.k8s.io/v1',
  metadata: { resourceVersion: '123', continue: 'next-token' },
  columnDefinitions: [
    { name: 'Name', type: 'string', format: 'name', description: 'Name must be unique within a namespace.', priority: 0 },
    { name: 'Desired', type: 'integer', format: '', description: 'Number of desired pods.', priority: 0 },
    { name: 'Age', type: 'string', format: '', description: 'CreationTimestamp', priority: 0 },
    { name: 'Images', type: 'string', format: '', description: 'Images', priority: 1 },
  ],
  rows: [
    {
      cells: ['web-5f7d9c8b6', 2, '2d', 'nginx:1.29'],
      object: { kind: 'PartialObjectMetadata', apiVersion: 'meta.k8s.io/v1', metadata: { name: 'web-5f7d9c8b6', namespace: 'shop' } },
    },
  ],
};

describe('Table', () => {
  it('原样保留列定义、单元格、对象元数据与 continue', () => {
    const table = toResourceTable(replicaSetTable);
    expect(table.columnDefinitions.map((c) => [c.name, c.priority])).toEqual([
      ['Name', 0],
      ['Desired', 0],
      ['Age', 0],
      ['Images', 1],
    ]);
    expect(table.rows[0]?.cells).toEqual(['web-5f7d9c8b6', 2, '2d', 'nginx:1.29']);
    expect(table.rows[0]?.object?.metadata).toEqual({ name: 'web-5f7d9c8b6', namespace: 'shop' });
    expect(table.metadata).toEqual({ resourceVersion: '123', continue: 'next-token', remainingItemCount: undefined });
  });

  it('空的 continue 视为没有下一页；rows 为 null 时是空表', () => {
    const table = toResourceTable({ ...replicaSetTable, metadata: { continue: '' }, rows: null });
    expect(table.metadata.continue).toBeUndefined();
    expect(table.rows).toEqual([]);
  });

  it('服务端回落到普通列表时转成名字与创建时间两列', () => {
    const table = toResourceTable({
      kind: 'WidgetList',
      apiVersion: 'example.com/v1',
      metadata: { continue: 'c' },
      items: [{ metadata: { name: 'w1', namespace: 'n', creationTimestamp: '2026-12-01T00:00:00Z' } }, { nope: true }],
    });
    expect(table.columnDefinitions.map((c) => `${c.name}:${c.type}:${c.format}`)).toEqual(['Name:string:name', 'Created At:date:']);
    expect(table.rows).toEqual([{ cells: ['w1', '2026-12-01T00:00:00Z'], object: { metadata: { name: 'w1', namespace: 'n', creationTimestamp: '2026-12-01T00:00:00Z' } } }]);
    expect(table.metadata.continue).toBe('c');
  });

  it.each<[string, unknown]>([
    ['不是对象', 'x'],
    ['未知的 kind', { kind: 'Status' }],
    ['缺列定义', { kind: 'Table', rows: [] }],
    ['行没有 cells', { kind: 'Table', columnDefinitions: [], rows: [{}] }],
  ])('%s 时报错', (_name, document) => {
    expect(() => toResourceTable(document)).toThrow(TableFormatError);
  });

  it('Accept 要 Table，回落到 JSON', () => {
    expect(TABLE_ACCEPT).toBe('application/json;as=Table;v=v1;g=meta.k8s.io,application/json;q=0.9');
  });
});
