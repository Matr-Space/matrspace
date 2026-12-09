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
 * 外壳内部的平台 Cluster 占位类型，只供集群列表占位页使用，不进 SDK（不属于插件 API，RFC 0003 §9.1）。
 *
 * 字段与 Go 一侧的 api/cluster/v1alpha1 一致：ClusterSpec 还是空的，ClusterStatus 只有 observedGeneration
 * 与 conditions。这里不加 Go 类型没有的字段，免得写进去的字段被 apiserver 剪掉、或先于 Go 类型定下字段。
 *
 * TODO(总体设计 4.1“契约”；RFC 0003 §9.3)：平台资源的类型由 CRD 的 OpenAPI 生成后进入 SDK，届时删除本文件。
 * TODO(RFC 0002 §8.1、§8.2)：spec 与 status 的字段随实现写定，以 RFC 定稿文本为准。
 */

/** 平台 Cluster 的资源（cluster.matrspace.com/v1alpha1，集群级）。 */
export const clusterResource: ResourceRef = {
  group: 'cluster.matrspace.com',
  version: 'v1alpha1',
  resource: 'clusters',
};

/** 平台 Cluster（cluster.matrspace.com/v1alpha1）。 */
export interface Cluster extends KubeObject {
  apiVersion: 'cluster.matrspace.com/v1alpha1';
  kind: 'Cluster';
  spec?: Record<string, never>;
  status?: {
    observedGeneration?: number;
    conditions?: Condition[];
  };
}
