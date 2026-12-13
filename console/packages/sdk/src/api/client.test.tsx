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

import { ApiClientProvider, createApiClient, objectPath, podsPath, resourcePath, useApiClient } from './client';
import type { HttpClient, RequestOptions } from './http';
import { encodeSegment, gatewayPaths, PathSegmentError } from './paths';

/** 记下每次请求的假传输层。 */
function recordingHttp(rawBody = '') {
  const calls: { method: string; path: string; options: RequestOptions | undefined }[] = [];
  const http: HttpClient = {
    request: <T,>(method: string, path: string, options?: RequestOptions) => {
      calls.push({ method, path, options });
      return Promise.resolve({} as T);
    },
    get: <T,>(path: string, options?: RequestOptions) => {
      calls.push({ method: 'GET', path, options });
      return Promise.resolve({ kind: 'List', apiVersion: 'v1', metadata: {}, items: [] } as T);
    },
    raw: (method: string, path: string, options?: RequestOptions) => {
      calls.push({ method, path, options });
      return Promise.resolve(new Response(rawBody, { status: 200 }));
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

  it('成员集群资源的路径：核心组走 /api/v1，其余走 /apis/<组>/<版本>', () => {
    expect(resourcePath({ cluster: 'host', group: '', version: 'v1', resource: 'namespaces' })).toBe(
      '/clusters/host/api/v1/namespaces',
    );
    expect(
      resourcePath({ cluster: 'host', group: 'apps', version: 'v1', resource: 'deployments', namespace: 'shop-dev' }),
    ).toBe('/clusters/host/apis/apps/v1/namespaces/shop-dev/deployments');
    expect(
      objectPath({ cluster: 'host', group: 'apps', version: 'v1', resource: 'deployments', namespace: 'd', name: 'web' }, 'scale'),
    ).toBe('/clusters/host/apis/apps/v1/namespaces/d/deployments/web/scale');
    expect(objectPath({ group: 'tenant.matrspace.com', version: 'v1alpha1', resource: 'workspaces', name: 'shop' })).toBe(
      '/apis/tenant.matrspace.com/v1alpha1/workspaces/shop',
    );
  });

  it('增删改与扩缩用对应的方法、路径与 Content-Type', async () => {
    const { http, calls } = recordingHttp();
    const client = createApiClient(http);
    const ref = { cluster: 'host', group: 'apps', version: 'v1', resource: 'deployments', namespace: 'd' };
    const obj = { apiVersion: 'apps/v1', kind: 'Deployment', metadata: { name: 'web', resourceVersion: '7' } };
    await client.resources.create(ref, obj);
    await client.resources.update({ ...ref, name: 'web' }, obj);
    await client.resources.patch({ ...ref, name: 'web' }, { spec: { replicas: 3 } }, { subresource: 'scale' });
    await client.resources.delete({ ...ref, name: 'web' });
    expect(calls.map((c) => `${c.method} ${c.path}`)).toEqual([
      'POST /clusters/host/apis/apps/v1/namespaces/d/deployments',
      'PUT /clusters/host/apis/apps/v1/namespaces/d/deployments/web',
      'PATCH /clusters/host/apis/apps/v1/namespaces/d/deployments/web/scale',
      'DELETE /clusters/host/apis/apps/v1/namespaces/d/deployments/web',
    ]);
    expect(calls[0]?.options?.body).toBe(obj);
    expect(calls[2]?.options?.contentType).toBe('application/merge-patch+json');
    expect(calls[2]?.options?.body).toEqual({ spec: { replicas: 3 } });
    expect(calls[3]?.options?.body).toBeUndefined();
  });

  it('读 Pod 日志：路径、查询参数与逐行回调', async () => {
    const { http, calls } = recordingHttp('a\nb\nc');
    const lines: string[] = [];
    await createApiClient(http).pods.log(
      { cluster: 'host', namespace: 'ns', name: 'web-0', container: 'app', tailLines: 100, follow: true },
      (batch) => lines.push(...batch),
    );
    expect(calls[0]?.path).toBe('/clusters/host/api/v1/namespaces/ns/pods/web-0/log');
    expect(calls[0]?.options?.accept).toBe('*/*');
    expect(calls[0]?.options?.query).toMatchObject({ container: 'app', tailLines: 100, follow: true, previous: undefined });
    expect(lines).toEqual(['a', 'b', 'c']);
  });

  it('访问检查：POST SelfSubjectAccessReview 到集群代理，只带给出的属性，返回 status.allowed', async () => {
    const calls: { method: string; path: string; options: RequestOptions | undefined }[] = [];
    const answers = [{ status: { allowed: true } }, { status: { allowed: false, denied: true } }, {}];
    const http: HttpClient = {
      request: <T,>(method: string, path: string, options?: RequestOptions) => {
        calls.push({ method, path, options });
        return Promise.resolve(answers.shift() as T);
      },
      get: () => Promise.reject(new Error('unexpected GET')),
      raw: () => Promise.reject(new Error('unexpected raw')),
    };
    const client = createApiClient(http);
    await expect(
      client.authorization.review({
        cluster: 'member-1',
        namespace: 'shop',
        group: 'apps',
        resource: 'deployments',
        subresource: 'scale',
        verb: 'patch',
        name: 'web',
      }),
    ).resolves.toBe(true);
    await expect(client.authorization.review({ cluster: 'host', group: '', resource: 'nodes', verb: 'delete' })).resolves.toBe(false);
    // 没有 status 的应答（不该出现）按不允许处理；外壳另把请求失败当作允许。
    await expect(client.authorization.review({ cluster: 'host', group: '', resource: 'pods', verb: 'list' })).resolves.toBe(false);
    expect(calls[0]?.method).toBe('POST');
    expect(calls[0]?.path).toBe('/clusters/member-1/apis/authorization.k8s.io/v1/selfsubjectaccessreviews');
    expect(calls[0]?.options?.body).toEqual({
      apiVersion: 'authorization.k8s.io/v1',
      kind: 'SelfSubjectAccessReview',
      spec: {
        resourceAttributes: { namespace: 'shop', verb: 'patch', group: 'apps', resource: 'deployments', subresource: 'scale', name: 'web' },
      },
    });
    // 集群级与“全部命名空间”：不带 namespace、subresource、name 三项（空串在 SSAR 里有含义）。
    expect(calls[1]?.options?.body).toEqual({
      apiVersion: 'authorization.k8s.io/v1',
      kind: 'SelfSubjectAccessReview',
      spec: { resourceAttributes: { verb: 'delete', group: '', resource: 'nodes' } },
    });
  });

  it('Table 列表：Accept 要 Table，limit 默认 100，带 continue 与 labelSelector', async () => {
    const calls: { path: string; options: RequestOptions | undefined }[] = [];
    const http: HttpClient = {
      request: () => Promise.reject(new Error('unexpected')),
      get: <T,>(path: string, options?: RequestOptions) => {
        calls.push({ path, options });
        return Promise.resolve({ kind: 'Table', apiVersion: 'meta.k8s.io/v1', metadata: {}, columnDefinitions: [], rows: [] } as T);
      },
      raw: () => Promise.reject(new Error('unexpected')),
    };
    const client = createApiClient(http);
    const ref = { cluster: 'host', group: 'apps', version: 'v1', resource: 'replicasets', namespace: 'shop' };
    await expect(client.resources.table(ref)).resolves.toMatchObject({ kind: 'Table', rows: [] });
    await client.resources.table(ref, { limit: 20, continue: 'tok', labelSelector: 'app=web' });
    expect(calls.map((c) => c.path)).toEqual([
      '/clusters/host/apis/apps/v1/namespaces/shop/replicasets',
      '/clusters/host/apis/apps/v1/namespaces/shop/replicasets',
    ]);
    expect(calls[0]?.options?.accept).toBe('application/json;as=Table;v=v1;g=meta.k8s.io,application/json;q=0.9');
    expect(calls[0]?.options?.query).toEqual({ limit: 100, continue: undefined, labelSelector: undefined });
    expect(calls[1]?.options?.query).toEqual({ limit: 20, continue: 'tok', labelSelector: 'app=web' });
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

  it('拒绝 . 与 ..：encodeURIComponent 不编码点，浏览器会折叠这两段，请求出了集群的前缀', () => {
    // 成员集群的发现说组与版本都是 ..，名字是 x：原样拼出来是 /clusters/m/apis/../../x，折叠后是 /clusters/x。
    expect(() => resourcePath({ cluster: 'm', group: '..', version: '..', resource: 'x' })).toThrow(PathSegmentError);
    expect(() => objectPath({ cluster: 'm', group: '', version: 'v1', resource: 'pods', namespace: 'n', name: '.' })).toThrow(
      PathSegmentError,
    );
    expect(() => objectPath({ cluster: 'm', group: '', version: 'v1', resource: 'pods', name: 'p' }, '..')).toThrow(PathSegmentError);
    expect(() => gatewayPaths.cluster('..')).toThrow(PathSegmentError);
    // 只有恰好是这两段才拒绝；带点的名字、编码过的点照常（%2e 编码成 %252e，不会被当成点）。
    expect(encodeSegment('...')).toBe('...');
    expect(encodeSegment('a..b')).toBe('a..b');
    expect(encodeSegment('%2e%2e')).toBe('%252e%252e');
    expect(objectPath({ cluster: 'm', group: 'example.com', version: 'v1', resource: 'widgets', name: 'w.1' })).toBe(
      '/clusters/m/apis/example.com/v1/widgets/w.1',
    );
  });

  it('控制台页面的前缀不与网关的其他路径重合', () => {
    for (const p of [gatewayPaths.apis, '/clusters', gatewayPaths.query, '/ext', '/plugins']) {
      expect(gatewayPaths.console.startsWith(p)).toBe(false);
    }
  });
});
