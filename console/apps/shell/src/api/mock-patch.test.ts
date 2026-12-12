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

import { applyJsonPatch, mergePatch, parsePointer, PatchError, strategicMergePatch } from './mock-patch';

describe('merge patch', () => {
  it('RFC 7386', () => {
    expect(mergePatch({ a: 1, b: { c: 2, d: 3 } }, { b: { c: null, e: 4 }, f: [1] })).toEqual({ a: 1, b: { d: 3, e: 4 }, f: [1] });
    expect(mergePatch({ a: 1 }, 'x')).toBe('x');
  });
});

describe('JSON patch（RFC 6902）', () => {
  it.each<[string, unknown, unknown[], unknown]>([
    ['add 对象成员', { foo: 'bar' }, [{ op: 'add', path: '/baz', value: 'qux' }], { foo: 'bar', baz: 'qux' }],
    ['add 数组元素', { foo: ['bar', 'baz'] }, [{ op: 'add', path: '/foo/1', value: 'qux' }], { foo: ['bar', 'qux', 'baz'] }],
    ['add 到数组末尾', { foo: [1] }, [{ op: 'add', path: '/foo/-', value: 2 }], { foo: [1, 2] }],
    ['add 已有成员即替换', { a: { b: 1 } }, [{ op: 'add', path: '/a', value: { c: 2 } }], { a: { c: 2 } }],
    ['remove', { baz: 'qux', foo: 'bar' }, [{ op: 'remove', path: '/baz' }], { foo: 'bar' }],
    ['remove 数组元素', { foo: ['bar', 'qux', 'baz'] }, [{ op: 'remove', path: '/foo/1' }], { foo: ['bar', 'baz'] }],
    ['replace', { baz: 'qux', foo: 'bar' }, [{ op: 'replace', path: '/baz', value: 'boo' }], { baz: 'boo', foo: 'bar' }],
    [
      'move',
      { foo: { bar: 'baz', waldo: 'fred' }, qux: { corge: 'grault' } },
      [{ op: 'move', from: '/foo/waldo', path: '/qux/thud' }],
      { foo: { bar: 'baz' }, qux: { corge: 'grault', thud: 'fred' } },
    ],
    ['copy', { a: [1] }, [{ op: 'copy', from: '/a', path: '/b' }], { a: [1], b: [1] }],
    ['test 通过（键序无关）', { a: { x: 1, y: 2 } }, [{ op: 'test', path: '/a', value: { y: 2, x: 1 } }], { a: { x: 1, y: 2 } }],
    ['转义：~1 是 /，~0 是 ~', { 'a/b': 1, 'm~n': 2 }, [{ op: 'replace', path: '/a~1b', value: 3 }, { op: 'remove', path: '/m~0n' }], { 'a/b': 3 }],
    [
      '回滚补丁的形状',
      { metadata: { name: 'web', resourceVersion: '1' }, spec: { template: { a: 1 } } },
      [
        { op: 'replace', path: '/metadata/resourceVersion', value: '1' },
        { op: 'replace', path: '/spec/template', value: { b: 2 } },
        { op: 'add', path: '/metadata/annotations', value: { k: 'v' } },
      ],
      { metadata: { name: 'web', resourceVersion: '1', annotations: { k: 'v' } }, spec: { template: { b: 2 } } },
    ],
  ])('%s', (_name, document, patch, expected) => {
    const before = JSON.stringify(document);
    expect(applyJsonPatch(document, patch)).toEqual(expected);
    // 不改动传入的文档。
    expect(JSON.stringify(document)).toBe(before);
  });

  it.each<[string, unknown, unknown]>([
    ['replace 不存在的路径', { a: 1 }, [{ op: 'replace', path: '/b', value: 1 }]],
    ['remove 不存在的路径', { a: 1 }, [{ op: 'remove', path: '/b' }]],
    ['add 的父路径不存在', { a: 1 }, [{ op: 'add', path: '/x/y', value: 1 }]],
    ['test 不通过', { a: 1 }, [{ op: 'test', path: '/a', value: 2 }]],
    ['数组下标越界', { a: [1] }, [{ op: 'add', path: '/a/3', value: 1 }]],
    ['数组下标不是数字', { a: [1] }, [{ op: 'remove', path: '/a/x' }]],
    ['前导零', { a: [1, 2] }, [{ op: 'remove', path: '/a/01' }]],
    ['把值移进它自己的子节点', { a: { b: 1 } }, [{ op: 'move', from: '/a', path: '/a/c' }]],
    ['未知操作', { a: 1 }, [{ op: 'frobnicate', path: '/a' }]],
    ['缺 value', { a: 1 }, [{ op: 'add', path: '/b' }]],
    ['不是数组', { a: 1 }, { op: 'add', path: '/b', value: 1 }],
    ['路径不以 / 开头', { a: 1 }, [{ op: 'remove', path: 'a' }]],
  ])('%s 时报错', (_name, document, patch) => {
    expect(() => applyJsonPatch(document, patch)).toThrow(PatchError);
  });

  it('一组操作中途失败时整体不生效（调用方拿不到半途的结果）', () => {
    const document = { a: 1 };
    expect(() =>
      applyJsonPatch(document, [
        { op: 'replace', path: '/a', value: 2 },
        { op: 'test', path: '/a', value: 3 },
      ]),
    ).toThrow(PatchError);
    expect(document).toEqual({ a: 1 });
  });

  it('JSON Pointer', () => {
    expect(parsePointer('')).toEqual([]);
    expect(parsePointer('/a/~1b/~0c/')).toEqual(['a', '/b', '~c', '']);
  });
});

describe('策略合并补丁（近似）', () => {
  it('"$patch": "replace" 的对象整体替换，其余按 merge patch', () => {
    const live = {
      metadata: { name: 'redis', resourceVersion: '7', labels: { a: '1' } },
      spec: { replicas: 3, template: { metadata: { labels: { app: 'redis', extra: 'x' } }, spec: { containers: [{ name: 'redis', image: 'redis:8.2' }] } } },
    };
    const patch = {
      metadata: { resourceVersion: '7' },
      spec: { template: { $patch: 'replace', metadata: { labels: { app: 'redis' } }, spec: { containers: [{ name: 'redis', image: 'redis:8.0' }] } } },
    };
    expect(strategicMergePatch(live, patch)).toEqual({
      metadata: { name: 'redis', resourceVersion: '7', labels: { a: '1' } },
      spec: { replicas: 3, template: { metadata: { labels: { app: 'redis' } }, spec: { containers: [{ name: 'redis', image: 'redis:8.0' }] } } },
    });
  });

  it('不认识的指令报错，而不是悄悄当作普通字段', () => {
    expect(() => strategicMergePatch({ a: [1] }, { a: { $patch: 'delete' } })).toThrow(PatchError);
  });
});
