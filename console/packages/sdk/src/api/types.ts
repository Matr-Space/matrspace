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
 * 手写的最小 API 类型：只有 Kubernetes 的通用类型与切片要用的核心类型（Pod）的最小子集。
 *
 * 平台资源（cluster.matrspace.com 等）的类型不在这里：按 RFC 0003 §9.1，SDK 的导出属于版本化的插件 API；
 * 按总体设计 4.1“契约”，OpenAPI 是唯一事实来源。平台资源的字段还待 RFC 评审（Go 一侧多数 Spec 是空的），
 * 先在 SDK 里定下字段就成了第二个事实来源。
 *
 * TODO(总体设计 4.1“契约”；RFC 0003 §9.3)：平台资源的类型由 CRD 的 OpenAPI 生成后再进入 SDK；核心类型同样
 * 改由 OpenAPI 生成，手写部分届时删除。在那之前，这里不加 Go 类型或 Kubernetes 类型里没有的字段。
 */

/** Kubernetes 对象元数据中控制台用到的子集。 */
export interface ObjectMeta {
  name: string;
  namespace?: string;
  uid?: string;
  resourceVersion?: string;
  generation?: number;
  creationTimestamp?: string;
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
}

/** 标准条件（与 metav1.Condition 同形）。 */
export interface Condition {
  type: string;
  status: 'True' | 'False' | 'Unknown';
  observedGeneration?: number;
  lastTransitionTime: string;
  reason: string;
  message: string;
}

/** 任意 Kubernetes 对象。 */
export interface KubeObject {
  apiVersion: string;
  kind: string;
  metadata: ObjectMeta;
}

/** 列表元数据。带选择器的请求不返回 remainingItemCount（总体设计 4.8）。 */
export interface ListMeta {
  resourceVersion?: string;
  continue?: string;
  remainingItemCount?: number;
}

export interface ObjectList<T extends KubeObject> {
  apiVersion: string;
  kind: string;
  metadata: ListMeta;
  items: T[];
}

/** 列表请求的选项：只有 apiserver 原生的分页与选择器（总体设计 4.8 路径 (a)）。 */
export interface ListOptions {
  limit?: number;
  continue?: string;
  labelSelector?: string;
  fieldSelector?: string;
}

/** Kubernetes 的 Status（metav1.Status）：网关与 apiserver 的错误响应体。 */
export interface Status {
  kind: 'Status';
  apiVersion: string;
  status?: 'Success' | 'Failure';
  message?: string;
  reason?: string;
  code?: number;
}

/**
 * core/v1 的 Pod，只有切片要显示的最小子集，字段名与 Kubernetes 一致。
 * TODO(总体设计 4.1“契约”)：改由 OpenAPI 生成。
 */
export interface Pod extends KubeObject {
  apiVersion: 'v1';
  kind: 'Pod';
  spec?: {
    nodeName?: string;
  };
  status?: {
    phase?: 'Pending' | 'Running' | 'Succeeded' | 'Failed' | 'Unknown';
    podIP?: string;
    conditions?: { type: string; status: 'True' | 'False' | 'Unknown' }[];
  };
}

export type PodList = ObjectList<Pod>;
