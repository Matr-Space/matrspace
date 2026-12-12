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

import { ApiClientProvider, createApiClient, createHttpClient, type AccessReviewAttributes } from '@matrspace/sdk';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it } from 'vitest';

import { execAttributes } from '../resources/actions';
import { accessKey, useCan, useCanAll } from './access';
import { viewerAuthorizer } from './mock-access';
import { createMockGateway, type MockGateway } from './mock-gateway';

function wrapperFor(gateway: Pick<MockGateway, 'fetch'>) {
  const client = createApiClient(createHttpClient({ fetch: gateway.fetch, csrfToken: () => 't' }));
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return function Wrapper({ children }: { children: ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        <ApiClientProvider client={client}>{children}</ApiClientProvider>
      </QueryClientProvider>
    );
  };
}

const reviews = (gateway: MockGateway) => gateway.requests.filter((r) => r.url.endsWith('/selfsubjectaccessreviews'));

const scaleWeb: AccessReviewAttributes = {
  cluster: 'host',
  namespace: 'shop-storefront-dev',
  group: 'apps',
  resource: 'deployments',
  subresource: 'scale',
  verb: 'patch',
  name: 'web',
};

describe('访问检查的缓存键', () => {
  it('含集群、命名空间、组、资源、子资源、动词与名字，缺省的写空串', () => {
    expect(accessKey(scaleWeb)).toEqual(['access', 'host', 'shop-storefront-dev', 'apps', 'deployments', 'scale', 'patch', 'web']);
    expect(accessKey({ cluster: 'm', group: '', resource: 'nodes', verb: 'create' })).toEqual([
      'access',
      'm',
      '',
      '',
      'nodes',
      '',
      'create',
      '',
    ]);
  });

  it('任一属性不同，键就不同（不会把一个对象的结果用到另一个对象上）', () => {
    const variants: AccessReviewAttributes[] = [
      { ...scaleWeb, cluster: 'member-1' },
      { ...scaleWeb, namespace: 'kube-system' },
      { ...scaleWeb, group: 'extensions' },
      { ...scaleWeb, resource: 'statefulsets' },
      { ...scaleWeb, subresource: undefined },
      { ...scaleWeb, verb: 'update' },
      { ...scaleWeb, name: 'worker' },
    ];
    const keys = new Set([scaleWeb, ...variants].map((a) => JSON.stringify(accessKey(a))));
    expect(keys.size).toBe(variants.length + 1);
  });
});

describe('useCan', () => {
  it('按模拟网关的授权回答：hub 的项目环境可写，系统命名空间不可写', async () => {
    const gateway = createMockGateway();
    const wrapper = wrapperFor(gateway);
    const allowed = renderHook(() => useCan(scaleWeb), { wrapper });
    const denied = renderHook(() => useCan({ ...scaleWeb, namespace: 'kube-system', name: 'coredns' }), { wrapper });
    await waitFor(() => {
      expect(allowed.result.current).toBe(true);
    });
    await waitFor(() => {
      expect(denied.result.current).toBe(false);
    });
    expect(reviews(gateway)[0]?.body).toEqual({
      apiVersion: 'authorization.k8s.io/v1',
      kind: 'SelfSubjectAccessReview',
      spec: {
        resourceAttributes: {
          namespace: 'shop-storefront-dev',
          verb: 'patch',
          group: 'apps',
          resource: 'deployments',
          subresource: 'scale',
          name: 'web',
        },
      },
    });
  });

  it('同一组属性只问一次（缓存一分钟）', async () => {
    const gateway = createMockGateway();
    const wrapper = wrapperFor(gateway);
    const a = renderHook(() => useCan(scaleWeb), { wrapper });
    const b = renderHook(() => useCan({ ...scaleWeb }), { wrapper });
    await waitFor(() => {
      expect(a.result.current).toBe(true);
      expect(b.result.current).toBe(true);
    });
    expect(reviews(gateway)).toHaveLength(1);
  });

  it('自查失败（例如 503、自查本身 403）按允许处理，由服务端裁决', async () => {
    for (const status of [503, 403, 500]) {
      const fetch: typeof globalThis.fetch = () =>
        Promise.resolve(
          new Response(JSON.stringify({ kind: 'Status', apiVersion: 'v1', status: 'Failure', code: status, reason: 'x', message: 'x' }), {
            status,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      const { result } = renderHook(() => useCan(scaleWeb), { wrapper: wrapperFor({ fetch }) });
      await waitFor(() => {
        expect(result.current).toBe(true);
      });
    }
  });

  it('网络错误同样按允许处理', async () => {
    const fetch: typeof globalThis.fetch = () => Promise.reject(new TypeError('Failed to fetch'));
    const { result } = renderHook(() => useCan(scaleWeb), { wrapper: wrapperFor({ fetch }) });
    await waitFor(() => {
      expect(result.current).toBe(true);
    });
  });

  it('不给属性时不发请求，返回 undefined', async () => {
    const gateway = createMockGateway();
    const { result } = renderHook(() => useCan(undefined), { wrapper: wrapperFor(gateway) });
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(result.current).toBeUndefined();
    expect(reviews(gateway)).toHaveLength(0);
  });
});

describe('useCanAll', () => {
  it('进终端的两个检查：项目环境里都允许，系统命名空间里不允许', async () => {
    const gateway = createMockGateway();
    const wrapper = wrapperFor(gateway);
    const env = renderHook(() => useCanAll(execAttributes('host', 'shop-storefront-dev', 'redis-0')), { wrapper });
    const system = renderHook(() => useCanAll(execAttributes('host', 'kube-system', 'etcd-matr-node-1')), { wrapper });
    await waitFor(() => {
      expect(env.result.current).toBe(true);
      expect(system.result.current).toBe(false);
    });
    expect(reviews(gateway)).toHaveLength(4);
  });

  it('任一不允许即 false（只读用户没有 exec）；不给检查时 undefined', async () => {
    const gateway = createMockGateway({ authorize: viewerAuthorizer });
    const { result } = renderHook(() => useCanAll(execAttributes('host', 'shop-storefront-dev', 'redis-0')), { wrapper: wrapperFor(gateway) });
    await waitFor(() => {
      expect(result.current).toBe(false);
    });
    expect(renderHook(() => useCanAll(undefined), { wrapper: wrapperFor(gateway) }).result.current).toBeUndefined();
  });
});
