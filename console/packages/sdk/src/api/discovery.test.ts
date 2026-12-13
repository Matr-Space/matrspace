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
import {
  type ApiResource,
  DISCOVERY_ACCEPT,
  DiscoveryError,
  discoverResources,
  legacyGroupVersions,
  parseAggregatedDiscovery,
  parseApiResourceList,
} from './discovery';
import type { HttpClient, RequestOptions } from './http';

/** kube-apiserver 的 /api（聚合发现 v2）的节选。 */
const coreV2 = {
  kind: 'APIGroupDiscoveryList',
  apiVersion: 'apidiscovery.k8s.io/v2',
  metadata: {},
  items: [
    {
      metadata: { creationTimestamp: null },
      versions: [
        {
          version: 'v1',
          resources: [
            {
              resource: 'pods',
              responseKind: { group: '', version: '', kind: 'Pod' },
              scope: 'Namespaced',
              singularResource: 'pod',
              verbs: ['create', 'delete', 'deletecollection', 'get', 'list', 'patch', 'update', 'watch'],
              shortNames: ['po'],
              categories: ['all'],
              subresources: [{ subresource: 'exec', responseKind: { group: '', version: '', kind: 'PodExecOptions' }, verbs: ['create', 'get'] }],
            },
            {
              resource: 'bindings',
              responseKind: { group: '', version: '', kind: 'Binding' },
              scope: 'Namespaced',
              verbs: ['create'],
            },
            {
              resource: 'nodes',
              responseKind: { group: '', version: '', kind: 'Node' },
              scope: 'Cluster',
              verbs: ['get', 'list', 'watch'],
              shortNames: ['no'],
            },
          ],
          freshness: 'Current',
        },
      ],
    },
  ],
};

/** /apis（v2）的节选：apps 只有 v1；autoscaling 有 v2 与 v1，首选在前；一个 CRD 组。 */
const groupsV2 = {
  kind: 'APIGroupDiscoveryList',
  apiVersion: 'apidiscovery.k8s.io/v2',
  metadata: {},
  items: [
    {
      metadata: { name: 'apps' },
      versions: [
        {
          version: 'v1',
          resources: [
            {
              resource: 'deployments',
              responseKind: { group: '', version: '', kind: 'Deployment' },
              scope: 'Namespaced',
              verbs: ['create', 'delete', 'get', 'list', 'patch', 'update', 'watch'],
              shortNames: ['deploy'],
              categories: ['all'],
            },
          ],
        },
      ],
    },
    {
      metadata: { name: 'autoscaling' },
      versions: [
        { version: 'v2', resources: [{ resource: 'horizontalpodautoscalers', responseKind: { kind: 'HorizontalPodAutoscaler' }, scope: 'Namespaced', verbs: ['list'] }] },
        { version: 'v1', resources: [{ resource: 'horizontalpodautoscalers', responseKind: { kind: 'HorizontalPodAutoscaler' }, scope: 'Namespaced', verbs: ['list'] }] },
      ],
    },
    {
      metadata: { name: 'example.com' },
      versions: [{ version: 'v1', freshness: 'Stale', resources: [{ resource: 'widgets', responseKind: { kind: 'Widget' }, scope: 'Namespaced', verbs: ['get', 'list'] }] }],
    },
    // 形状不对的项跳过。
    null,
    { metadata: { name: 'broken' }, versions: [{ resources: [] }] },
    { metadata: { name: 'broken2' }, versions: [{ version: 'v1', resources: [{ resource: 'x', verbs: ['list'] }, 'nope'] }] },
  ],
};

describe('聚合发现 v2', () => {
  it('核心组的名字为空串；跳过没有 list 动词的资源；子资源不在资源列表里', () => {
    expect(parseAggregatedDiscovery(coreV2)).toEqual([
      {
        group: '',
        version: 'v1',
        resource: 'pods',
        kind: 'Pod',
        namespaced: true,
        verbs: ['create', 'delete', 'deletecollection', 'get', 'list', 'patch', 'update', 'watch'],
        shortNames: ['po'],
        categories: ['all'],
      },
      { group: '', version: 'v1', resource: 'nodes', kind: 'Node', namespaced: false, verbs: ['get', 'list', 'watch'], shortNames: ['no'], categories: [] },
    ]);
  });

  it('多个版本取第一个（首选）；CRD 的组照常；形状不对的项跳过', () => {
    expect(parseAggregatedDiscovery(groupsV2).map((r) => `${r.group}/${r.version}/${r.resource}:${r.kind}`)).toEqual([
      'apps/v1/deployments:Deployment',
      'autoscaling/v2/horizontalpodautoscalers:HorizontalPodAutoscaler',
      'example.com/v1/widgets:Widget',
    ]);
  });

  it('不是 APIGroupDiscoveryList 时报错', () => {
    expect(() => parseAggregatedDiscovery({ kind: 'APIGroupList', groups: [] })).toThrow(DiscoveryError);
    expect(() => parseAggregatedDiscovery('x')).toThrow(DiscoveryError);
  });
});

describe('旧格式', () => {
  it('APIVersions 与 APIGroupList 给出要读的组与首选版本', () => {
    expect(legacyGroupVersions({ kind: 'APIVersions', versions: ['v1'] })).toEqual([{ group: '', version: 'v1' }]);
    expect(
      legacyGroupVersions({
        kind: 'APIGroupList',
        groups: [
          { name: 'apps', versions: [{ groupVersion: 'apps/v1', version: 'v1' }], preferredVersion: { groupVersion: 'apps/v1', version: 'v1' } },
          { name: 'autoscaling', versions: [{ version: 'v2' }, { version: 'v1' }] },
          { name: '', versions: [{ version: 'v1' }] },
        ],
      }),
    ).toEqual([
      { group: 'apps', version: 'v1' },
      { group: 'autoscaling', version: 'v2' },
    ]);
    expect(() => legacyGroupVersions({ kind: 'Status' })).toThrow(DiscoveryError);
  });

  it('APIResourceList：跳过子资源（名字带 /）与没有 list 的资源', () => {
    expect(
      parseApiResourceList(
        {
          kind: 'APIResourceList',
          groupVersion: 'apps/v1',
          resources: [
            { name: 'deployments', singularName: 'deployment', namespaced: true, kind: 'Deployment', verbs: ['get', 'list'], shortNames: ['deploy'] },
            { name: 'deployments/scale', namespaced: true, kind: 'Scale', verbs: ['get', 'list', 'patch'] },
            { name: 'controllerrevisions', namespaced: true, kind: 'ControllerRevision', verbs: ['get'] },
          ],
        },
        'apps',
        'v1',
      ),
    ).toEqual([
      { group: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespaced: true, verbs: ['get', 'list'], shortNames: ['deploy'], categories: [] },
    ]);
  });
});

describe('要拼进路径的名字', () => {
  it('组、版本或资源是 . 或 .. 时跳过（浏览器会折叠这两段，请求出了集群的前缀）', () => {
    const resource = (name: string) => ({ resource: name, responseKind: { kind: 'X' }, scope: 'Cluster', verbs: ['list'] });
    expect(
      parseAggregatedDiscovery({
        kind: 'APIGroupDiscoveryList',
        items: [
          { metadata: { name: '..' }, versions: [{ version: 'v1', resources: [resource('a')] }] },
          { metadata: { name: 'ok.example.com' }, versions: [{ version: '..', resources: [resource('b')] }] },
          { metadata: { name: 'ok.example.com' }, versions: [{ version: 'v1', resources: [resource('.'), resource('c')] }] },
          // 组名不是字符串时不能当成核心组。
          { metadata: { name: 5 }, versions: [{ version: 'v1', resources: [resource('d')] }] },
        ],
      }).map((r) => `${r.group}/${r.version}/${r.resource}`),
    ).toEqual(['ok.example.com/v1/c']);
    expect(legacyGroupVersions({ kind: 'APIVersions', versions: ['..', 'v1'] })).toEqual([]);
    expect(legacyGroupVersions({ kind: 'APIGroupList', groups: [{ name: '..', preferredVersion: { version: 'v1' } }, { name: 'g', versions: [{ version: '.' }] }] })).toEqual([]);
    expect(parseApiResourceList({ kind: 'APIResourceList', resources: [{ name: '..', kind: 'X', verbs: ['list'] }] }, 'g', 'v1')).toEqual([]);
  });
});

/** 解析出的资源都能直接用：字段类型正确，组、版本、资源能放进路径，能 list、不是子资源。 */
function expectUsable(resources: readonly ApiResource[]) {
  for (const r of resources) {
    for (const segment of [r.version, r.resource]) {
      expect(typeof segment === 'string' && segment !== '' && segment !== '.' && segment !== '..', segment).toBe(true);
    }
    expect(typeof r.group === 'string' && r.group !== '.' && r.group !== '..').toBe(true);
    expect(r.resource.includes('/')).toBe(false);
    expect(typeof r.kind === 'string' && r.kind !== '').toBe(true);
    expect(typeof r.namespaced).toBe('boolean');
    for (const list of [r.verbs, r.shortNames, r.categories]) {
      expect(Array.isArray(list) && list.every((v) => typeof v === 'string')).toBe(true);
    }
    expect(r.verbs).toContain('list');
  }
}

describe('API 发现的模糊测试（成员集群的响应不受信任）', () => {
  const strings = [
    'APIGroupDiscoveryList',
    'APIResourceList',
    'APIVersions',
    'APIGroupList',
    'Namespaced',
    'Cluster',
    '',
    '.',
    '..',
    'v1',
    'apps',
    'pods',
    'pods/log',
    'Pod',
    'list',
    'get',
  ];
  const keys = [
    'kind',
    'apiVersion',
    'metadata',
    'items',
    'name',
    'versions',
    'version',
    'resources',
    'resource',
    'responseKind',
    'scope',
    'verbs',
    'shortNames',
    'categories',
    'namespaced',
    'groups',
    'preferredVersion',
    'groupVersion',
    '__proto__',
  ];
  const legacyResources = {
    kind: 'APIResourceList',
    groupVersion: 'apps/v1',
    resources: [
      { name: 'deployments', namespaced: true, kind: 'Deployment', verbs: ['get', 'list'], shortNames: ['deploy'], categories: ['all'] },
      { name: 'deployments/scale', namespaced: true, kind: 'Scale', verbs: ['get', 'list'] },
    ],
  };
  const groupList = {
    kind: 'APIGroupList',
    groups: [
      { name: 'apps', versions: [{ groupVersion: 'apps/v1', version: 'v1' }], preferredVersion: { groupVersion: 'apps/v1', version: 'v1' } },
      { name: 'autoscaling', versions: [{ version: 'v2' }, { version: 'v1' }] },
    ],
  };
  const versions = { kind: 'APIVersions', versions: ['v1'] };

  /** 只允许约定的 DiscoveryError；别的异常（TypeError 之类）会让发现整个失败、目录页出错。 */
  function attempt<T>(input: unknown, parse: () => T): T | undefined {
    try {
      return parse();
    } catch (error) {
      expect(error, JSON.stringify(input)).toBeInstanceOf(DiscoveryError);
      return undefined;
    }
  }

  function check(input: unknown) {
    expectUsable(attempt(input, () => parseAggregatedDiscovery(input)) ?? []);
    expectUsable(attempt(input, () => parseApiResourceList(input, 'g', 'v1')) ?? []);
    for (const gv of attempt(input, () => legacyGroupVersions(input)) ?? []) {
      expect(typeof gv.group === 'string' && gv.group !== '.' && gv.group !== '..').toBe(true);
      expect(typeof gv.version === 'string' && gv.version !== '' && gv.version !== '.' && gv.version !== '..').toBe(true);
    }
  }

  it('任意 JSON 值：要么抛 DiscoveryError，要么给出能用的资源', () => {
    const f = fuzzer(20261212, strings, keys);
    for (let i = 0; i < 3000; i += 1) {
      check(f.value(4));
    }
  });

  it('合法文档（v2、APIResourceList、APIGroupList、APIVersions）的变体：同上', () => {
    const f = fuzzer(7, strings, keys);
    const seeds = [coreV2, groupsV2, legacyResources, groupList, versions];
    for (let i = 0; i < 4000; i += 1) {
      check(f.mutate(seeds[i % seeds.length]));
    }
  });
});

describe('discoverResources', () => {
  function fakeHttp(responses: Record<string, unknown>) {
    const calls: { path: string; options: RequestOptions | undefined }[] = [];
    const http: HttpClient = {
      request: () => Promise.reject(new Error('unexpected')),
      get: <T,>(path: string, options?: RequestOptions) => {
        calls.push({ path, options });
        const response = responses[path];
        return response instanceof Error ? Promise.reject(response) : Promise.resolve(response as T);
      },
      raw: () => Promise.reject(new Error('unexpected')),
    };
    return { http, calls };
  }

  it('v2：两次请求，Accept 带 v2 与旧格式的回落', async () => {
    const { http, calls } = fakeHttp({ '/clusters/m/api': coreV2, '/clusters/m/apis': groupsV2 });
    const resources = await discoverResources(http, 'm');
    expect(resources).toHaveLength(5);
    expect(calls.map((c) => [c.path, c.options?.accept])).toEqual([
      ['/clusters/m/api', DISCOVERY_ACCEPT],
      ['/clusters/m/apis', DISCOVERY_ACCEPT],
    ]);
    expect(DISCOVERY_ACCEPT).toBe('application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList,application/json;q=0.9');
  });

  it('服务端回落到旧格式时逐个组读 APIResourceList；某个组读不到时跳过它', async () => {
    const { http, calls } = fakeHttp({
      '/clusters/m/api': { kind: 'APIVersions', versions: ['v1'] },
      '/clusters/m/apis': {
        kind: 'APIGroupList',
        groups: [
          { name: 'apps', preferredVersion: { version: 'v1' } },
          { name: 'metrics.k8s.io', preferredVersion: { version: 'v1beta1' } },
        ],
      },
      '/clusters/m/api/v1': { kind: 'APIResourceList', resources: [{ name: 'pods', namespaced: true, kind: 'Pod', verbs: ['list'] }] },
      '/clusters/m/apis/apps/v1': { kind: 'APIResourceList', resources: [{ name: 'deployments', namespaced: true, kind: 'Deployment', verbs: ['list'] }] },
      '/clusters/m/apis/metrics.k8s.io/v1beta1': new Error('503 service unavailable'),
    });
    const resources = await discoverResources(http, 'm');
    expect(resources.map((r) => `${r.group}/${r.version}/${r.resource}`)).toEqual(['/v1/pods', 'apps/v1/deployments']);
    expect(calls.map((c) => c.path)).toContain('/clusters/m/apis/metrics.k8s.io/v1beta1');
  });

  it('/api 或 /apis 本身失败时整体失败（交给页面显示错误）', async () => {
    const { http } = fakeHttp({ '/clusters/m/api': coreV2, '/clusters/m/apis': new Error('403') });
    await expect(discoverResources(http, 'm')).rejects.toThrow('403');
  });
});
