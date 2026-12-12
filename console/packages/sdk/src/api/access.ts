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

/*
 * 访问检查：经集群代理向成员 kube-apiserver 发 SelfSubjectAccessReview（authorization.k8s.io/v1），
 * 问“当前用户能不能对这个对象做这个动作”。
 *
 * 结果只用来决定界面上显示哪些操作，不是授权：
 * - 经网关的请求以受限 impersonation 执行，真实结果是“用户的 RBAC ∩ impersonator 的上限”
 *   （RFC 0001 §9.2），SelfSubjectAccessReview 只反映前者。两者不一致时按钮可见、服务端返回 403，
 *   界面照常显示错误（长连接规格 W12）。
 * - 只对成员集群（/clusters/<集群>/...）做：hub 上 /apis/authorization.k8s.io/... 不在网关 /apis 的
 *   白名单里，平台资源不做预检，照旧按错误显示。
 */

/** SelfSubjectAccessReview 的资源属性（authorization.k8s.io/v1 ResourceAttributes 的子集）加上集群。 */
export interface AccessReviewAttributes {
  /** 平台 Cluster 的名字。必填：hub 上的平台资源不做预检。 */
  cluster: string;
  /** 不填：集群级资源，或者“全部命名空间”。 */
  namespace?: string;
  /** API 组；核心组写空串。 */
  group: string;
  /** 资源的复数名。 */
  resource: string;
  /** 子资源，例如 scale、exec、log。 */
  subresource?: string;
  /** Kubernetes 的动词：get、list、watch、create、update、patch、delete 等。 */
  verb: string;
  /** 对象的名字；不填表示这类资源的任意对象。 */
  name?: string;
}

/** authorization.k8s.io/v1 SelfSubjectAccessReview 中用到的部分。 */
export interface SelfSubjectAccessReview {
  apiVersion: 'authorization.k8s.io/v1';
  kind: 'SelfSubjectAccessReview';
  spec: {
    resourceAttributes: {
      namespace?: string;
      verb: string;
      group: string;
      resource: string;
      subresource?: string;
      name?: string;
    };
  };
  status?: {
    allowed: boolean;
    denied?: boolean;
    reason?: string;
    evaluationError?: string;
  };
}

/** 请求体：没给的属性不出现（空串在 SelfSubjectAccessReview 里有“全部”的含义，不能随手填）。 */
export function selfSubjectAccessReview(attrs: AccessReviewAttributes): SelfSubjectAccessReview {
  const resourceAttributes: SelfSubjectAccessReview['spec']['resourceAttributes'] = {
    verb: attrs.verb,
    group: attrs.group,
    resource: attrs.resource,
  };
  if (attrs.namespace !== undefined) {
    resourceAttributes.namespace = attrs.namespace;
  }
  if (attrs.subresource !== undefined) {
    resourceAttributes.subresource = attrs.subresource;
  }
  if (attrs.name !== undefined) {
    resourceAttributes.name = attrs.name;
  }
  return {
    apiVersion: 'authorization.k8s.io/v1',
    kind: 'SelfSubjectAccessReview',
    spec: { resourceAttributes },
  };
}
