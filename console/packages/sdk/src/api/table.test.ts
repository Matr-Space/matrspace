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

import { fuzzer } from '../../test/fuzz';
import { TABLE_ACCEPT, TableFormatError, toResourceTable, type ResourceTable } from './table';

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

  it('行里的元数据只留有类型的字段：namespace 是对象等类型不对的值丢掉，标签与注解要是字符串映射', () => {
    const table = toResourceTable({
      ...replicaSetTable,
      rows: [
        {
          cells: ['a'],
          object: {
            metadata: {
              name: 'a',
              namespace: {},
              uid: 7,
              resourceVersion: '9',
              creationTimestamp: ['x'],
              labels: { app: 'web', bad: 1 },
              annotations: { note: 'ok' },
              managedFields: [{}],
            },
          },
        },
        { cells: ['b'], object: { metadata: { name: 3 } } },
      ],
    });
    expect(table.rows[0]?.object?.metadata).toEqual({ name: 'a', resourceVersion: '9', annotations: { note: 'ok' } });
    expect(table.rows[1]?.object).toBeUndefined();
  });

  it('形状不对的列定义换成不显示的占位，单元格仍按下标对应各列', () => {
    const table = toResourceTable({
      ...replicaSetTable,
      columnDefinitions: [replicaSetTable.columnDefinitions[0], 'oops', null, replicaSetTable.columnDefinitions[3]],
    });
    expect(table.columnDefinitions.map((c) => [c.name, c.priority])).toEqual([
      ['Name', 0],
      ['', 1],
      ['', 1],
      ['Images', 1],
    ]);
    // 第 4 列 Images 对应第 4 个单元格。
    expect(table.rows[0]?.cells[3]).toBe('nginx:1.29');
  });

  it('Accept 要 Table，回落到 JSON', () => {
    expect(TABLE_ACCEPT).toBe('application/json;as=Table;v=v1;g=meta.k8s.io,application/json;q=0.9');
  });
});

/** 解析结果的形状：界面只按这些类型使用（名字与命名空间进链接与行键，列定义按下标对应单元格）。 */
function expectWellFormed(table: ResourceTable, input: unknown) {
  expect(table.kind).toBe('Table');
  expect(typeof table.apiVersion).toBe('string');
  for (const value of [table.metadata.resourceVersion, table.metadata.continue]) {
    expect(value === undefined || typeof value === 'string').toBe(true);
  }
  expect(table.metadata.remainingItemCount === undefined || typeof table.metadata.remainingItemCount === 'number').toBe(true);
  for (const c of table.columnDefinitions) {
    expect([typeof c.name, typeof c.type, typeof c.format, typeof c.description, typeof c.priority]).toEqual([
      'string',
      'string',
      'string',
      'string',
      'number',
    ]);
  }
  const document = input as { kind?: unknown; columnDefinitions?: unknown[] };
  if (document.kind === 'Table') {
    expect(table.columnDefinitions).toHaveLength(document.columnDefinitions?.length ?? -1);
  }
  for (const row of table.rows) {
    expect(Array.isArray(row.cells)).toBe(true);
    const metadata = row.object?.metadata;
    if (metadata === undefined) {
      continue;
    }
    expect(typeof metadata.name).toBe('string');
    for (const value of [metadata.namespace, metadata.uid, metadata.resourceVersion, metadata.creationTimestamp]) {
      expect(value === undefined || typeof value === 'string').toBe(true);
    }
    for (const map of [metadata.labels, metadata.annotations]) {
      expect(map === undefined || Object.values(map).every((v) => typeof v === 'string')).toBe(true);
    }
  }
}

describe('Table 的模糊测试（成员集群的响应不受信任）', () => {
  const strings = ['Table', 'List', 'PodList', '', 'name', 'date', 'integer', 'string', 'x', 'shop', 'next', '2026-12-01T00:00:00Z'];
  const keys = [
    'kind',
    'apiVersion',
    'metadata',
    'columnDefinitions',
    'rows',
    'items',
    'cells',
    'object',
    'name',
    'namespace',
    'uid',
    'resourceVersion',
    'creationTimestamp',
    'labels',
    'annotations',
    'type',
    'format',
    'description',
    'priority',
    'continue',
    'remainingItemCount',
    '__proto__',
    'constructor',
  ];
  const list = {
    kind: 'WidgetList',
    apiVersion: 'example.com/v1',
    metadata: { continue: 'c', resourceVersion: '1' },
    items: [{ metadata: { name: 'w1', namespace: 'n', creationTimestamp: '2026-12-01T00:00:00Z', labels: { a: 'b' } } }],
  };

  function check(input: unknown) {
    let table: ResourceTable;
    try {
      table = toResourceTable(input);
    } catch (error) {
      // 只允许约定的错误：别的异常（TypeError 之类）会让页面整个出错。
      expect(error, JSON.stringify(input)).toBeInstanceOf(TableFormatError);
      return;
    }
    expectWellFormed(table, input);
  }

  it('任意 JSON 值：要么抛 TableFormatError，要么给出类型正确的表', () => {
    const f = fuzzer(20261212, strings, keys);
    for (let i = 0; i < 3000; i += 1) {
      check(f.value(4));
    }
  });

  it('合法 Table 与普通列表的变体：同上，且列定义的个数与输入相同', () => {
    const f = fuzzer(42, strings, keys);
    for (let i = 0; i < 3000; i += 1) {
      check(f.mutate(f.random() < 0.7 ? replicaSetTable : list));
    }
  });
});
