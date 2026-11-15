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

import { renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it } from 'vitest';

import { ApiClientProvider, createApiClient, podsPath, resourcePath, useApiClient } from './client';
import type { HttpClient, RequestOptions } from './http';
import { gatewayPaths } from './paths';

/** 记下每次请求的假传输层。 */
function recordingHttp() {
  const calls: { path: string; options: RequestOptions | undefined }[] = [];
  const http: HttpClient = {
    request: () => Promise.reject(new Error('unexpected')),
    get: <T,>(path: string, options?: RequestOptions) => {
      calls.push({ path, options });
      return Promise.resolve({ kind: 'List', apiVersion: 'v1', metadata: {}, items: [] } as T);
    },
  };
  return { http, calls };
}

describe('API 客户端', () => {
  it('列出成员集群里某个命名空间的 Pod，路径经集群代理', async () => {
    const { http, calls } = recordingHttp();
    await createApiClient(http).pods.list({ cluster: 'prod-1', namespace: 'shop', limit: 50 });
    expect(calls[0]?.path).toBe('/clusters/prod-1/api/v1/namespaces/shop/pods');
    expect(calls[0]?.options?.query).toMatchObject({ limit: 50 });
  });

  it('不给命名空间时列出全部命名空间', () => {
    expect(podsPath({ cluster: 'prod-1' })).toBe('/clusters/prod-1/api/v1/pods');
  });

  it('平台资源的路径', async () => {
    const { http, calls } = recordingHttp();
    await createApiClient(http).apis.list({ group: 'cluster.matrspace.com', version: 'v1alpha1', resource: 'clusters' });
    expect(calls[0]?.path).toBe('/apis/cluster.matrspace.com/v1alpha1/clusters');
    expect(
      resourcePath({ group: 'iam.matrspace.com', version: 'v1alpha1', resource: 'accesstokens', namespace: 'a/b' }),
    ).toBe('/apis/iam.matrspace.com/v1alpha1/namespaces/a%2Fb/accesstokens');
  });

  it('useApiClient 返回宿主提供的客户端，提供者之外调用时抛错', () => {
    const client = createApiClient(recordingHttp().http);
    function Wrapper({ children }: { children: ReactNode }) {
      return <ApiClientProvider client={client}>{children}</ApiClientProvider>;
    }
    expect(renderHook(() => useApiClient(), { wrapper: Wrapper }).result.current).toBe(client);
    expect(() => renderHook(() => useApiClient())).toThrow(/ApiClientProvider/);
  });
});

describe('网关路径', () => {
  it('对路径参数做编码', () => {
    expect(gatewayPaths.cluster('member-a')).toBe('/clusters/member-a');
    expect(gatewayPaths.cluster('a/b')).toBe('/clusters/a%2Fb');
    expect(gatewayPaths.extension('gitops')).toBe('/ext/gitops');
    expect(gatewayPaths.plugin('gitops', 'sha256:abc')).toBe('/plugins/gitops/sha256%3Aabc/');
  });

  it('控制台页面的前缀不与网关的其他路径重合', () => {
    for (const p of [gatewayPaths.apis, '/clusters', gatewayPaths.query, '/ext', '/plugins']) {
      expect(gatewayPaths.console.startsWith(p)).toBe(false);
    }
  });
});
