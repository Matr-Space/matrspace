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

import { namespaceOptions, sortNamespaces } from './namespaces';

const ns = (name: string, env = false): KubeObject => ({
  apiVersion: 'v1',
  kind: 'Namespace',
  metadata: { name, labels: env ? { 'matrspace.com/project-environment': 'true' } : {} },
});

const t = (key: string, params?: Readonly<Record<string, string | number>>) =>
  key === 'shell.namespace.envOption' ? `${String(params?.name)} (env)` : key;

describe('命名空间下拉', () => {
  it('环境命名空间在前', () => {
    expect(sortNamespaces([ns('kube-system'), ns('shop-dev', true), ns('default')]).map((n) => n.metadata.name)).toEqual([
      'shop-dev',
      'default',
      'kube-system',
    ]);
  });

  it('“全部”在最前；当前值不在列表里时也列出', () => {
    expect(namespaceOptions(t, [ns('a'), ns('b', true)], undefined, 'all')).toEqual([
      { value: '', label: 'all' },
      { value: 'b', label: 'b (env)' },
      { value: 'a', label: 'a' },
    ]);
    expect(namespaceOptions(t, undefined, 'x')).toEqual([{ value: 'x', label: 'x' }]);
  });
});
