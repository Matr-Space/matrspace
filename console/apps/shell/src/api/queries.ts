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

import { useApiClient, type KubeObject, type ListOptions, type ObjectRef, type ResourceRef } from '@matrspace/sdk';
import { useQuery } from '@tanstack/react-query';

/*
 * 资源请求的缓存键与数据钩子。键的形状：['res', 集群或 hub, 组, 资源, 命名空间, (名字)]，
 * 带标签选择器的列表另加一段 {labelSelector}；变更之后按 ['res', 集群或 hub, 组, 资源] 前缀整体失效，
 * 列表与详情一起刷新。
 * TODO(RFC 0003 §9.3)：数据钩子随 OpenAPI 生成的客户端进入 SDK。
 */

/** 列表与详情的自动刷新间隔（react-query 定时重取，不用 watch）。 */
export const REFRESH_INTERVAL = 10_000;

/** 某个集群（或 hub）全部资源的键前缀。 */
export function clusterKey(cluster: string | undefined): unknown[] {
  return ['res', cluster ?? 'hub'];
}

/** 一类资源的键前缀（用于失效）。 */
export function kindKey(ref: Pick<ResourceRef, 'cluster' | 'group' | 'resource'>): unknown[] {
  return [...clusterKey(ref.cluster), ref.group, ref.resource];
}

export function listKey(ref: ResourceRef, selector?: Pick<ListOptions, 'labelSelector'>): unknown[] {
  const key = [...kindKey(ref), ref.namespace ?? ''];
  return selector?.labelSelector === undefined ? key : [...key, { labelSelector: selector.labelSelector }];
}

export function objectKey(ref: ObjectRef): unknown[] {
  return [...listKey(ref), ref.name];
}

export interface QueryOptions {
  /** 自动刷新；默认不刷新。 */
  refresh?: boolean;
  enabled?: boolean;
}

export interface ListQueryOptions extends QueryOptions {
  /** 只列出匹配的对象（查询参数 labelSelector，未编码）。 */
  labelSelector?: string;
}

export function useResourceList<T extends KubeObject>(ref: ResourceRef, options: ListQueryOptions = {}) {
  const client = useApiClient();
  const selector = options.labelSelector === undefined ? undefined : { labelSelector: options.labelSelector };
  return useQuery({
    queryKey: listKey(ref, selector),
    queryFn: () => client.resources.list<T>(ref, selector),
    refetchInterval: options.refresh === true ? REFRESH_INTERVAL : false,
    enabled: options.enabled,
  });
}

export function useResource<T extends KubeObject>(ref: ObjectRef, options: QueryOptions = {}) {
  const client = useApiClient();
  return useQuery({
    queryKey: objectKey(ref),
    queryFn: () => client.resources.get<T>(ref),
    refetchInterval: options.refresh === true ? REFRESH_INTERVAL : false,
    enabled: options.enabled,
  });
}
