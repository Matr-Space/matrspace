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

import type { Condition, KubeObject, ResourceRef } from '@matrspace/sdk';

/*
 * 外壳内部的平台 Cluster 类型，不进 SDK（不属于插件 API，RFC 0003 §9.1）。
 *
 * 字段与 Go 一侧的 api/cluster/v1alpha1 及 v0.3.0-alpha.1 的前后端契约一致。
 * TODO(总体设计 4.1“契约”；RFC 0003 §9.3)：平台资源的类型由 CRD 的 OpenAPI 生成后进入 SDK，届时删除本文件。
 */

/** 平台 Cluster 的资源（cluster.matrspace.com/v1alpha1，集群级）。 */
export const clusterResource: ResourceRef = {
  group: 'cluster.matrspace.com',
  version: 'v1alpha1',
  resource: 'clusters',
};

/** hub 自己注册成的平台集群的名字（单集群模式下唯一的集群）。 */
export const hubClusterName = 'host';

/** 集群类型：hub、自建集群、纳管集群。alpha.1 只有 Hub。 */
export const clusterTypes = ['Hub', 'SelfBuilt', 'Managed'] as const;
export type ClusterType = (typeof clusterTypes)[number];

/** 平台 Cluster（cluster.matrspace.com/v1alpha1）。 */
export interface Cluster extends KubeObject {
  apiVersion: 'cluster.matrspace.com/v1alpha1';
  kind: 'Cluster';
  spec?: {
    /** 取值见 clusterTypes；未知的值原样显示。 */
    type?: string;
    clusterID?: string;
    displayName?: string;
    description?: string;
    impersonation?: { mode?: string };
  };
  status?: {
    observedGeneration?: number;
    kubernetesVersion?: string;
    nodeCount?: number;
    readyNodeCount?: number;
    lastProbeTime?: string;
    conditions?: Condition[];
  };
}

/** 集群类型的 i18n 键；不认识的类型返回 undefined，由调用方原样显示。 */
export function clusterTypeKey(type: string | undefined): string | undefined {
  return type !== undefined && (clusterTypes as readonly string[]).includes(type) ? `shell.cluster.type.${type}` : undefined;
}

/** 按 type 取条件。 */
export function findCondition(conditions: readonly Condition[] | undefined, type: string): Condition | undefined {
  return conditions?.find((c) => c.type === type);
}
