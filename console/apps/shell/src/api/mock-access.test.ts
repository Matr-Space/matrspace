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

import type { AccessReviewAttributes } from '@matrspace/sdk';
import { describe, expect, it } from 'vitest';

import {
  defaultMockAuthorizer,
  forbiddenMessage,
  hubContractAuthorizer,
  viewerAuthorizer,
  type MockAccessContext,
} from './mock-access';

const env = 'shop-storefront-dev';
const context: MockAccessContext = { isEnvironmentNamespace: (_cluster, namespace) => namespace === env };
const a = (verb: string, resource: string, extra: Partial<AccessReviewAttributes> = {}): AccessReviewAttributes => ({
  cluster: 'host',
  group: '',
  resource,
  verb,
  ...extra,
});

describe('hub 集群在成员路径上的权限（契约）', () => {
  it.each<[string, AccessReviewAttributes, boolean]>([
    ['全集群读 Pod', a('list', 'pods'), true],
    ['系统命名空间读 Deployment', a('get', 'deployments', { group: 'apps', namespace: 'kube-system', name: 'coredns' }), true],
    ['系统命名空间删 Deployment', a('delete', 'deployments', { group: 'apps', namespace: 'kube-system', name: 'coredns' }), false],
    ['系统命名空间扩缩', a('patch', 'deployments', { group: 'apps', namespace: 'kube-system', subresource: 'scale' }), false],
    ['环境命名空间扩缩', a('patch', 'deployments', { group: 'apps', namespace: env, subresource: 'scale' }), true],
    ['环境命名空间创建', a('create', 'configmaps', { namespace: env }), true],
    ['集群级资源的写', a('create', 'namespaces'), false],
    ['删除节点', a('delete', 'nodes', { name: 'n' }), false],
    ['全集群读 Secret', a('list', 'secrets'), false],
    ['环境命名空间读 Secret', a('get', 'secrets', { namespace: env, name: 's' }), true],
    ['系统命名空间读日志', a('get', 'pods', { namespace: 'kube-system', subresource: 'log' }), false],
    ['环境命名空间读日志', a('get', 'pods', { namespace: env, subresource: 'log' }), true],
    ['系统命名空间 exec（get）', a('get', 'pods', { namespace: 'kube-system', subresource: 'exec' }), false],
    ['环境命名空间 exec（create）', a('create', 'pods', { namespace: env, subresource: 'exec' }), true],
    ['平台资源组', a('list', 'workspaces', { group: 'tenant.matrspace.com' }), false],
  ])('%s', (_name, attrs, allowed) => {
    expect(hubContractAuthorizer(attrs, context)).toBe(allowed);
    expect(defaultMockAuthorizer(attrs, context)).toBe(allowed);
  });

  it('成员集群上平台管理员是 cluster-admin', () => {
    expect(defaultMockAuthorizer(a('delete', 'nodes', { cluster: 'member-1', name: 'n' }), context)).toBe(true);
    expect(defaultMockAuthorizer(a('create', 'deployments', { cluster: 'member-1', group: 'apps', namespace: 'kube-system' }), context)).toBe(true);
  });

  it('只读用户：读可以，写、Secret 与 exec 不行', () => {
    expect(viewerAuthorizer(a('list', 'pods'), context)).toBe(true);
    expect(viewerAuthorizer(a('patch', 'deployments', { group: 'apps', namespace: env }), context)).toBe(false);
    expect(viewerAuthorizer(a('get', 'secrets', { namespace: env }), context)).toBe(false);
    expect(viewerAuthorizer(a('get', 'pods', { namespace: env, subresource: 'exec' }), context)).toBe(false);
  });

  it('403 的说明与 kube-apiserver 同形', () => {
    expect(forbiddenMessage('admin', a('patch', 'deployments', { group: 'apps', namespace: 'kube-system', subresource: 'scale', name: 'coredns' }))).toBe(
      'deployments.apps "coredns" is forbidden: User "admin" cannot patch resource "deployments/scale" in API group "apps" in the namespace "kube-system"',
    );
    expect(forbiddenMessage('admin', a('create', 'namespaces'))).toBe(
      'namespaces is forbidden: User "admin" cannot create resource "namespaces" in API group "" at the cluster scope',
    );
  });
});
