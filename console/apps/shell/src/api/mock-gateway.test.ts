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

import { ApiError, createApiClient, createHttpClient, type KubeObject, type ObjectRef, type ResourceRef } from '@matrspace/sdk';
import { describe, expect, it } from 'vitest';

import { labelSelectorString } from '../resources/selector';
import { planControllerRevisionRollback, planDeploymentRollback } from '../resources/rollout';
import { createMockGateway } from './mock-gateway';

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

const env = 'shop-storefront-dev';
const ref = (group: string, resource: string): ResourceRef => ({ cluster: 'host', group, version: 'v1', resource, namespace: env });
const obj = (group: string, resource: string, name: string): ObjectRef => ({ ...ref(group, resource), name });
type Workload = KubeObject & {
  spec: { selector: { matchLabels: Record<string, string> }; template: { spec: { containers: { image: string }[] } } };
  status?: { currentRevision?: string; updateRevision?: string };
};
const images = (o: Workload) => o.spec.template.spec.containers.map((c) => c.image);

describe('模拟网关的工作负载控制器与 PATCH', () => {
  it('Deployment 回滚：按 kubectl 的 JSON 补丁回到版本 2，旧 ReplicaSet 沿用并成为版本 4，Pod 换成旧镜像', async () => {
    const { api, gateway } = client();
    const d = await api.resources.get<Workload>(obj('apps', 'deployments', 'web'));
    const selector = labelSelectorString(d.spec.selector) ?? '';
    const replicaSets = await api.resources.list(ref('apps', 'replicasets'), { labelSelector: selector });
    const plan = planDeploymentRollback(d, replicaSets.items);
    expect(plan).toMatchObject({ kind: 'patch', from: 3, to: 2 });
    if (plan.kind !== 'patch') {
      return;
    }
    await api.resources.patch(obj('apps', 'deployments', 'web'), plan.patch, { type: plan.type });
    const after = await api.resources.get<Workload>(obj('apps', 'deployments', 'web'));
    expect(images(after)).toEqual(['nginx:1.28']);
    expect(after.metadata.annotations).toMatchObject({
      'deployment.kubernetes.io/revision': '4',
      'kubernetes.io/change-cause': 'kubectl set image deployment/web web=nginx:1.28',
    });
    const rs = gateway.store.get('host', 'apps', 'replicasets', env, 'web-7d5c8f6b9') as Workload & { spec: { replicas: number } };
    expect(rs.metadata.annotations).toMatchObject({
      'deployment.kubernetes.io/revision': '4',
      'deployment.kubernetes.io/revision-history': '2',
    });
    expect(rs.spec.replicas).toBe(2);
    expect((gateway.store.get('host', 'apps', 'replicasets', env, 'web-5f7d9c8b6') as Workload & { spec: { replicas: number } }).spec.replicas).toBe(0);
    const pods = gateway.store.list('host', '', 'pods', env).filter((p) => p.metadata.labels?.app === 'web') as (KubeObject & {
      spec: { containers: { image: string }[] };
    })[];
    expect(pods.map((p) => p.spec.containers.map((c) => c.image))).toEqual([
      ['nginx:1.28'],
      ['nginx:1.28'],
    ]);
    // 回滚之后再回滚到上一个版本（版本 3 的 1.29）：kubectl 的“第二大”此时是 3。
    const again = planDeploymentRollback(after, (await api.resources.list(ref('apps', 'replicasets'), { labelSelector: selector })).items);
    expect(again).toMatchObject({ kind: 'patch', from: 4, to: 3 });
  });

  it('补丁带的 resourceVersion 不是当前的：409，对象不变', async () => {
    const { api, gateway } = client();
    const d = await api.resources.get<Workload>(obj('apps', 'deployments', 'web'));
    const replicaSets = await api.resources.list(ref('apps', 'replicasets'), { labelSelector: 'app=web' });
    const plan = planDeploymentRollback(d, replicaSets.items, 1);
    // 别人先改了一次。
    await api.resources.patch(obj('apps', 'deployments', 'web'), { metadata: { labels: { touched: 'yes' } } });
    if (plan.kind !== 'patch') {
      throw new Error('expected a patch');
    }
    await expect(api.resources.patch(obj('apps', 'deployments', 'web'), plan.patch, { type: 'json' })).rejects.toMatchObject({
      status: 409,
      reason: 'Conflict',
    });
    expect(images(gateway.store.get('host', 'apps', 'deployments', env, 'web') as Workload)).toEqual(['nginx:1.29']);
  });

  it('改镜像（merge patch）生成新的 ReplicaSet，版本号加一', async () => {
    const { api, gateway } = client();
    await api.resources.patch(obj('apps', 'deployments', 'web'), {
      spec: { template: { spec: { containers: [{ name: 'web', image: 'nginx:1.30' }] } } },
    });
    const owned = gateway.store
      .list('host', 'apps', 'replicasets', env)
      .filter((rs) => rs.metadata.ownerReferences?.[0]?.name === 'web')
      .map((rs) => [rs.metadata.annotations?.['deployment.kubernetes.io/revision'], images(rs as Workload)]);
    expect(owned).toContainEqual(['4', ['nginx:1.30']]);
    expect(owned).toHaveLength(4);
  });

  it('StatefulSet 回滚：策略合并补丁，旧的 ControllerRevision 成为版本 3，Pod 按新模板重建', async () => {
    const { api, gateway } = client();
    const sts = await api.resources.get<Workload>(obj('apps', 'statefulsets', 'redis'));
    const revs = await api.resources.list(ref('apps', 'controllerrevisions'), { labelSelector: labelSelectorString(sts.spec.selector) });
    const plan = planControllerRevisionRollback(sts, revs.items);
    expect(plan).toMatchObject({ kind: 'patch', type: 'strategic', from: 2, to: 1 });
    if (plan.kind !== 'patch') {
      return;
    }
    await api.resources.patch(obj('apps', 'statefulsets', 'redis'), plan.patch, { type: 'strategic' });
    const after = await api.resources.get<Workload>(obj('apps', 'statefulsets', 'redis'));
    expect(images(after)).toEqual(['redis:8.0', 'oliver006/redis_exporter:v1.80.0']);
    expect(after.status?.updateRevision).toBe('redis-7b9c5d8f4');
    expect((gateway.store.get('host', 'apps', 'controllerrevisions', env, 'redis-7b9c5d8f4') as (KubeObject & { revision: number }) | undefined)?.revision).toBe(3);
    const pod = gateway.store.get('host', '', 'pods', env, 'redis-0') as KubeObject & { spec: { containers: { image: string }[] } };
    expect(pod.spec.containers[0]?.image).toBe('redis:8.0');
    expect(pod.metadata.labels?.['controller-revision-hash']).toBe('redis-7b9c5d8f4');
  });

  it('不认识的补丁类型 415，补丁本身出错 422', async () => {
    const { http } = client();
    const path = '/clusters/host/apis/apps/v1/namespaces/shop-storefront-dev/deployments/web';
    await expect(http.request('PATCH', path, { body: {}, contentType: 'application/apply-patch+yaml' })).rejects.toMatchObject({
      status: 415,
    });
    await expect(
      http.request('PATCH', path, { body: [{ op: 'remove', path: '/spec/nope' }], contentType: 'application/json-patch+json' }),
    ).rejects.toMatchObject({ status: 422 });
  });

  it('labelSelector 支持集合写法；写错时 400', async () => {
    const { api } = client();
    const pods = await api.resources.list(ref('', 'pods'), { labelSelector: 'app in (web,redis),pod-template-hash!=nope' });
    expect(pods.items.map((p) => p.metadata.name)).toEqual(['redis-0', 'web-5f7d9c8b6-2xkzq', 'web-5f7d9c8b6-h8m4t']);
    await expect(api.resources.list(ref('', 'pods'), { labelSelector: 'app in (web' })).rejects.toMatchObject({ status: 400 });
  });

  it('删除 Deployment 时连同 ReplicaSet 与 Pod 回收', async () => {
    const { api, gateway } = client();
    await api.resources.delete(obj('apps', 'deployments', 'web'));
    expect(gateway.store.list('host', 'apps', 'replicasets', env).filter((rs) => rs.metadata.name.startsWith('web-'))).toEqual([]);
    expect(gateway.store.list('host', '', 'pods', env).filter((p) => p.metadata.name.startsWith('web-'))).toEqual([]);
  });

  it('自查（SelfSubjectAccessReview）按同一个授权函数回答', async () => {
    const { api } = client();
    await expect(
      api.authorization.review({ cluster: 'host', namespace: env, group: 'apps', resource: 'deployments', verb: 'patch', name: 'web' }),
    ).resolves.toBe(true);
    await expect(
      api.authorization.review({ cluster: 'host', namespace: 'kube-system', group: 'apps', resource: 'deployments', verb: 'patch' }),
    ).resolves.toBe(false);
    await expect(api.authorization.review({ cluster: 'member-1', group: '', resource: 'nodes', verb: 'delete' })).resolves.toBe(true);
  });
});

describe('模拟网关的 API 发现与 Table（W13）', () => {
  it('聚合发现 v2：含 CRD；hub 上另有平台资源组；不能 list 的资源经 SDK 过滤掉', async () => {
    const { api } = client();
    const host = await api.discovery.resources('host');
    const names = host.map((r) => `${r.group}/${r.resource}`);
    expect(names).toContain('example.com/widgets');
    expect(names).toContain('cluster.matrspace.com/clusters');
    expect(names).toContain('/pods');
    expect(names).not.toContain('authorization.k8s.io/selfsubjectaccessreviews');
    const member = await api.discovery.resources('member-1');
    expect(member.some((r) => r.group.endsWith('.matrspace.com'))).toBe(false);
  });

  it('服务端回落到旧格式时，SDK 得到与 v2 相同的资源', async () => {
    const gateway = createMockGateway();
    // 去掉 Accept 里的 v2，模拟不支持聚合发现的服务端。
    const legacyFetch: typeof fetch = (input, init) => {
      const headers = new Headers(init?.headers);
      headers.set('Accept', 'application/json');
      return gateway.fetch(input, { ...init, headers });
    };
    const legacy = createApiClient(createHttpClient({ fetch: legacyFetch, csrfToken: () => 't' }));
    const modern = createApiClient(createHttpClient({ fetch: gateway.fetch, csrfToken: () => 't' }));
    const key = (r: { group: string; version: string; resource: string; kind: string; namespaced: boolean }) =>
      `${r.group}/${r.version}/${r.resource}/${r.kind}/${String(r.namespaced)}`;
    const a = (await legacy.discovery.resources('host')).map(key).sort();
    const b = (await modern.discovery.resources('host')).map(key).sort();
    expect(a).toEqual(b);
    expect(gateway.requests.some((r) => r.url === '/clusters/host/apis/apps/v1')).toBe(true);
  });

  it('Accept 要 Table 时列表与读取都给 Table；平台路径不受影响', async () => {
    const { api } = client();
    const table = await api.resources.table({ cluster: 'host', group: 'apps', version: 'v1', resource: 'controllerrevisions', namespace: env });
    expect(table.columnDefinitions.map((c) => c.name)).toEqual(['Name', 'Controller', 'Revision', 'Age']);
    expect(table.rows.map((r) => r.cells.slice(0, 3))).toEqual([
      ['redis-5d4f8b7c6', 'statefulset.apps/redis', 2],
      ['redis-7b9c5d8f4', 'statefulset.apps/redis', 1],
    ]);
    const generic = await api.resources.table({ cluster: 'host', group: '', version: 'v1', resource: 'configmaps', namespace: env });
    expect(generic.columnDefinitions.map((c) => `${c.name}:${c.type}`)).toEqual(['Name:string', 'Created At:date']);
  });
});
