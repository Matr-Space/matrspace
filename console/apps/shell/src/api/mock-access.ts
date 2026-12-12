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

import { hubClusterName } from './cluster';

/*
 * 模拟网关的授权：同一个函数既裁决模拟网关收到的请求，也回答 SelfSubjectAccessReview，
 * 所以“按权限显示的按钮”与“点了之后的结果”默认一致；测试另可让两者不一致（MockGatewayOptions.review），
 * 模拟受限 impersonation 下 impersonator 上限比用户的 RBAC 窄的情形（RFC 0001 §9.2）。
 */

/** 判断某个集群里的命名空间是不是项目环境（模拟网关按种子与“控制器”建出的命名空间回答）。 */
export interface MockAccessContext {
  isEnvironmentNamespace(cluster: string, namespace: string | undefined): boolean;
}

export type MockAuthorizer = (attrs: AccessReviewAttributes, context: MockAccessContext) => boolean;

/** 只读动词。 */
const readVerbs = new Set(['get', 'list', 'watch']);

/** 连接类子资源：hub 上只在项目环境命名空间里放行（hub-read 不含它们，长连接规格 §1）。 */
const connectSubresources = new Set(['exec', 'attach', 'portforward', 'proxy']);

/**
 * hub 集群在成员路径上的权限（v0.3.0-alpha.1 的前后端契约，平台管理员的视角）：
 * - 平台资源组（*.matrspace.com）一律拒绝，平台资源只经 /apis；
 * - 全集群只读；Secret、日志与连接类子资源只在项目环境命名空间里可读；
 * - 写操作只在项目环境命名空间里可以做。
 */
export const hubContractAuthorizer: MockAuthorizer = (attrs, context) => {
  if (attrs.group.endsWith('.matrspace.com')) {
    return false;
  }
  const env = context.isEnvironmentNamespace(attrs.cluster, attrs.namespace);
  if (attrs.resource === 'secrets' && !env) {
    return false;
  }
  if (attrs.subresource === 'log' || (attrs.subresource !== undefined && connectSubresources.has(attrs.subresource))) {
    return env;
  }
  if (readVerbs.has(attrs.verb)) {
    return true;
  }
  return env;
};

/** 成员集群上的平台管理员：全局角色 platform-admin 在成员集群上对应 cluster-admin（决定 K-26）。 */
export const clusterAdminAuthorizer: MockAuthorizer = () => true;

/** 默认：hub（host）按契约，其余集群按 cluster-admin。 */
export const defaultMockAuthorizer: MockAuthorizer = (attrs, context) =>
  attrs.cluster === hubClusterName ? hubContractAuthorizer(attrs, context) : clusterAdminAuthorizer(attrs, context);

/** 只读用户（Kubernetes 的 view 角色的近似）：只有读动词，Secret 与连接类子资源也不行。 */
export const viewerAuthorizer: MockAuthorizer = (attrs) =>
  readVerbs.has(attrs.verb) &&
  attrs.resource !== 'secrets' &&
  !(attrs.subresource !== undefined && connectSubresources.has(attrs.subresource));

/** 403 的 Status.message，与 kube-apiserver 的写法一致。 */
export function forbiddenMessage(user: string, attrs: AccessReviewAttributes): string {
  const groupResource = attrs.group === '' ? attrs.resource : `${attrs.resource}.${attrs.group}`;
  const resource = attrs.subresource === undefined ? attrs.resource : `${attrs.resource}/${attrs.subresource}`;
  return (
    `${groupResource}${attrs.name === undefined ? '' : ` "${attrs.name}"`} is forbidden: User "${user}" cannot ${attrs.verb} ` +
    `resource "${resource}" in API group "${attrs.group}"` +
    (attrs.namespace === undefined ? ' at the cluster scope' : ` in the namespace "${attrs.namespace}"`)
  );
}
