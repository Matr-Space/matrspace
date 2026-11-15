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

import type { ApiClient, KubeObject, ObjectList, ResourceRef } from '@matrspace/sdk';

import { clusterResource, type Cluster } from './cluster';

/**
 * 不发网络请求的模拟客户端，只在测试与显式的模拟开关（构建时 PUBLIC_MATR_MOCK_API=true）下使用；
 * 外壳默认用经网关的 HTTP 客户端（app.tsx）。
 */

/** 模拟数据：一个 hub、一个纳管集群。 */
export const mockClusters: readonly Cluster[] = [
  {
    apiVersion: 'cluster.matrspace.com/v1alpha1',
    kind: 'Cluster',
    metadata: { name: 'hub', creationTimestamp: '2026-11-14T00:00:00Z' },
    status: {
      conditions: [
        { type: 'AgentConnected', status: 'True', lastTransitionTime: '2026-11-14T00:00:00Z', reason: 'Mock', message: '' },
      ],
    },
  },
  {
    apiVersion: 'cluster.matrspace.com/v1alpha1',
    kind: 'Cluster',
    metadata: { name: 'member-a', creationTimestamp: '2026-11-14T00:00:00Z' },
    status: {
      conditions: [
        { type: 'AgentConnected', status: 'Unknown', lastTransitionTime: '2026-11-14T00:00:00Z', reason: 'Mock', message: '' },
      ],
    },
  },
];

export interface MockApiClientOptions {
  /** 覆盖模拟的集群，供测试使用。 */
  clusters?: readonly Cluster[];
}

function sameResource(a: ResourceRef, b: ResourceRef): boolean {
  return a.group === b.group && a.version === b.version && a.resource === b.resource;
}

function list<T extends KubeObject>(kind: string, items: readonly T[]): ObjectList<T> {
  return { apiVersion: 'v1', kind, metadata: {}, items: items.map((item) => structuredClone(item)) };
}

/** 创建模拟客户端：平台 Cluster 返回模拟数据，其余一律返回空列表；每次返回副本。 */
export function createMockApiClient(options: MockApiClientOptions = {}): ApiClient {
  const clusters = options.clusters ?? mockClusters;
  return {
    apis: {
      list: <T extends KubeObject>(ref: ResourceRef) =>
        Promise.resolve(
          sameResource(ref, clusterResource)
            ? (list('ClusterList', clusters) as unknown as ObjectList<T>)
            : list<T>('List', []),
        ),
    },
    pods: {
      list: () => Promise.resolve(list('PodList', [])),
    },
  };
}
