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

import { ApiError, createApiClient, createHttpClient } from '@matrspace/sdk';
import { describe, expect, it } from 'vitest';

import { createMockGateway, mergePatch } from './mock-gateway';

function client(options: Parameters<typeof createMockGateway>[0] = {}, csrf = true) {
  const gateway = createMockGateway(options);
  const http = createHttpClient({ fetch: gateway.fetch, csrfToken: () => (csrf ? 't' : undefined) });
  return { gateway, http, api: createApiClient(http) };
}

const deployments = (namespace?: string) => ({ cluster: 'host', group: 'apps', version: 'v1', resource: 'deployments', namespace });

describe('模拟网关', () => {
  it('按契约的 hub 权限：系统命名空间只读，环境命名空间可写', async () => {
    const { api } = client();
    await expect(api.resources.list(deployments())).resolves.toMatchObject({ kind: 'DeploymentList' });
    await expect(api.resources.delete({ ...deployments('kube-system'), name: 'coredns' })).rejects.toMatchObject({ status: 403 });
    await expect(api.resources.delete({ ...deployments('shop-storefront-dev'), name: 'web' })).resolves.toBeDefined();
  });

  it('Secret 全集群不可读；日志只在环境命名空间可读；平台组在成员路径上 403', async () => {
    const { api } = client();
    await expect(api.resources.list({ cluster: 'host', group: '', version: 'v1', resource: 'secrets' })).rejects.toMatchObject({
      status: 403,
    });
    await expect(
      api.pods.log({ cluster: 'host', namespace: 'kube-system', name: 'etcd-matr-node-1' }, () => undefined),
    ).rejects.toMatchObject({ status: 403 });
    await expect(
      api.resources.list({ cluster: 'host', group: 'tenant.matrspace.com', version: 'v1alpha1', resource: 'workspaces' }),
    ).rejects.toBeInstanceOf(ApiError);
  });

  it('非安全方法缺 CSRF 头时 403', async () => {
    const { api } = client({}, false);
    await expect(api.resources.delete({ ...deployments('shop-storefront-dev'), name: 'web' })).rejects.toMatchObject({
      status: 403,
      message: 'CSRF token missing or invalid',
    });
  });

  it('PUT 按 resourceVersion 检查冲突', async () => {
    const { api } = client();
    const ref = { cluster: 'host', group: '', version: 'v1', resource: 'configmaps', namespace: 'shop-storefront-dev', name: 'web-config' };
    const current = await api.resources.get(ref);
    await expect(api.resources.update(ref, current)).resolves.toMatchObject({ metadata: { name: 'web-config' } });
    await expect(api.resources.update(ref, current)).rejects.toMatchObject({ status: 409, reason: 'Conflict' });
  });

  it('创建项目时建好环境命名空间并补上 status', async () => {
    const { api, gateway } = client();
    await api.resources.create(
      { group: 'tenant.matrspace.com', version: 'v1alpha1', resource: 'projects', namespace: 'matr-ws-shop' },
      {
        apiVersion: 'tenant.matrspace.com/v1alpha1',
        kind: 'Project',
        metadata: { name: 'api' },
        spec: { environments: [{ name: 'prod', cluster: 'host' }] },
      } as never,
    );
    const ns = gateway.store.get('host', '', 'namespaces', undefined, 'shop-api-prod');
    expect(ns?.metadata.labels).toMatchObject({ 'matrspace.com/project-environment': 'true', 'matrspace.com/project': 'api' });
  });

  it('未登录时一律 401', async () => {
    const { http } = client({ unauthenticated: true });
    await expect(http.get('/oauth/userinfo')).rejects.toMatchObject({ status: 401 });
  });

  it('follow 的日志在中止后结束', async () => {
    const { api } = client({ logInterval: 5 });
    const controller = new AbortController();
    const lines: string[] = [];
    const done = api.pods.log(
      { cluster: 'host', namespace: 'shop-storefront-dev', name: 'redis-0', tailLines: 2, follow: true, signal: controller.signal },
      (batch) => {
        lines.push(...batch);
        if (lines.length >= 4) {
          controller.abort();
        }
      },
    );
    await expect(done).resolves.toBeUndefined();
    expect(lines.length).toBeGreaterThanOrEqual(4);
    expect(lines[0]).toContain('[redis] redis-0 handled request #59');
  });
});

describe('merge patch', () => {
  it('RFC 7386', () => {
    expect(mergePatch({ a: 1, b: { c: 2, d: 3 } }, { b: { c: null, e: 4 }, f: [1] })).toEqual({ a: 1, b: { d: 3, e: 4 }, f: [1] });
    expect(mergePatch({ a: 1 }, 'x')).toBe('x');
  });
});
