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

/*
 * 页面上的操作与它在 Kubernetes 里对应的动词（长连接规格 W12）。访问检查按这张表发 SelfSubjectAccessReview，
 * 动词与控制台实际发出的请求一一对应，所以经控制台与经 kubectl 的权限结果由同一组 RBAC 决定：
 *
 * | 操作 | 请求 | 动词 |
 * |---|---|---|
 * | 创建 | POST 集合 | create |
 * | 编辑 YAML | PUT 对象 | update |
 * | 删除 | DELETE 对象 | delete |
 * | 扩缩 | PATCH …/scale | patch，子资源 scale |
 * | 回滚 | PATCH 对象（JSON 补丁或策略合并补丁） | patch |
 * | 进终端 | WebSocket GET 或 SPDY POST …/pods/<名字>/exec | pods/exec 的 get 与 create，两者都要 |
 *
 * exec 要两个动词：WebSocket 升级走 GET、SPDY 走 POST（验证 5），kube-apiserver 按请求的方法分别鉴权，
 * kubectl exec 与控制台终端可能走任一种。
 */

/** 对单个对象的操作。 */
export type ObjectAction = 'update' | 'delete' | 'scale' | 'rollback';

/** 一类资源的位置（访问检查只关心组与资源复数名）。 */
export interface AccessTarget {
  cluster: string;
  group: string;
  resource: string;
  /** 带命名空间的资源所在的命名空间；集群级资源不填。 */
  namespace?: string;
}

const objectVerbs: Readonly<Record<ObjectAction, { verb: string; subresource?: string }>> = {
  update: { verb: 'update' },
  delete: { verb: 'delete' },
  scale: { verb: 'patch', subresource: 'scale' },
  rollback: { verb: 'patch' },
};

/** 对某个对象做某个操作所需的访问检查。 */
export function objectActionAttributes(target: AccessTarget, name: string, action: ObjectAction): AccessReviewAttributes {
  const { verb, subresource } = objectVerbs[action];
  return {
    cluster: target.cluster,
    namespace: target.namespace,
    group: target.group,
    resource: target.resource,
    subresource,
    verb,
    name,
  };
}

/** 在某个命名空间（集群级资源不填）里创建这类资源所需的访问检查。 */
export function createAttributes(target: AccessTarget): AccessReviewAttributes {
  return { cluster: target.cluster, namespace: target.namespace, group: target.group, resource: target.resource, verb: 'create' };
}

/** 进 Pod 的终端（exec）所需的两个访问检查：pods/exec 的 get 与 create，两者都允许才显示入口。 */
export function execAttributes(cluster: string, namespace: string, pod: string): AccessReviewAttributes[] {
  return ['get', 'create'].map((verb) => ({ cluster, namespace, group: '', resource: 'pods', subresource: 'exec', verb, name: pod }));
}
