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

import { createApiClient, createHttpClient, type KubeObject, type ObjectList } from '@matrspace/sdk';
import { describe, expect, it } from 'vitest';

import { countFromFirstPage, countResources } from './count';
import { createMockGateway } from './mock-gateway';

function page(items: number, meta: ObjectList<KubeObject>['metadata']): ObjectList<KubeObject> {
  return {
    apiVersion: 'v1',
    kind: 'List',
    metadata: meta,
    items: Array.from({ length: items }, (_, i) => ({ apiVersion: 'v1', kind: 'Pod', metadata: { name: `p${i}` } })),
  };
}

describe('计数', () => {
  it('没有下一页时就是本页的条数', () => {
    expect(countFromFirstPage(page(0, {}))).toBe(0);
    expect(countFromFirstPage(page(1, { continue: '' }))).toBe(1);
  });

  it('有下一页时加上 remainingItemCount；没有时推不出', () => {
    expect(countFromFirstPage(page(1, { continue: 'x', remainingItemCount: 41 }))).toBe(42);
    expect(countFromFirstPage(page(1, { continue: 'x' }))).toBeUndefined();
  });

  it('经模拟网关数出 hub 上的命名空间', async () => {
    const gateway = createMockGateway();
    const client = createApiClient(createHttpClient({ fetch: gateway.fetch }));
    const n = await countResources(client, { cluster: 'host', group: '', version: 'v1', resource: 'namespaces' });
    expect(n).toBe(gateway.store.list('host', '', 'namespaces').length);
    expect(gateway.requests.at(-1)?.url).toBe('/clusters/host/api/v1/namespaces?limit=1');
  });
});
