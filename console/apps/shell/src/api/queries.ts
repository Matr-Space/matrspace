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

import {
  useApiClient,
  type ApiClient,
  type ApiResource,
  type KubeObject,
  type ListOptions,
  type ObjectRef,
  type ResourceRef,
  type ResourceTable,
} from '@matrspace/sdk';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';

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
  /**
   * 挂载时总是重读，即使缓存还算新鲜（react-query 的 refetchOnMount: 'always'）。
   * 要用“挂载之后读到的数据”时打开（配合 isFetchedAfterMount），例如回滚对话框打开时的快照。
   */
  refetchOnMount?: boolean;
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
    refetchOnMount: options.refetchOnMount === true ? 'always' : true,
  });
}

export function useResource<T extends KubeObject>(ref: ObjectRef, options: QueryOptions = {}) {
  const client = useApiClient();
  return useQuery({
    queryKey: objectKey(ref),
    queryFn: () => client.resources.get<T>(ref),
    refetchInterval: options.refresh === true ? REFRESH_INTERVAL : false,
    enabled: options.enabled,
    refetchOnMount: options.refetchOnMount === true ? 'always' : true,
  });
}

/** API 发现结果缓存 5 分钟：资源的种类很少变；在这个集群上创建对象（可能是 CRD）后随集群前缀一起失效。 */
export const DISCOVERY_STALE_TIME = 5 * 60_000;

/** 某个集群的 API 发现的键（在集群前缀之下，“从 YAML 创建”之后随之失效）。 */
export function discoveryKey(cluster: string): unknown[] {
  return [...clusterKey(cluster), '#discovery'];
}

/** 读 API 发现的查询（useQuery 与 queryClient.fetchQuery 共用）。 */
export function discoveryQuery(client: ApiClient, cluster: string) {
  return {
    queryKey: discoveryKey(cluster),
    queryFn: () => client.discovery.resources(cluster),
    staleTime: DISCOVERY_STALE_TIME,
  };
}

export function useDiscovery(cluster: string) {
  const client = useApiClient();
  return useQuery<ApiResource[]>(discoveryQuery(client, cluster));
}

/** Table 形式的列表的键（在这类资源的前缀之下，变更后一起失效）。 */
export function tableKey(ref: ResourceRef): unknown[] {
  return [...listKey(ref), '#table'];
}

/** 每页的条数（Table 列表，“加载更多”按 continue 取下一页）。 */
export const TABLE_PAGE_SIZE = 100;

/**
 * Table 形式的分页列表（通用资源浏览器）。自动刷新时 react-query 从第一页起按新的 continue 依次重取已加载的页。
 */
export function useResourceTable(ref: ResourceRef, options: QueryOptions = {}) {
  const client = useApiClient();
  return useInfiniteQuery<ResourceTable>({
    queryKey: tableKey(ref),
    queryFn: ({ pageParam }) =>
      client.resources.table(ref, { limit: TABLE_PAGE_SIZE, continue: typeof pageParam === 'string' ? pageParam : undefined }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.metadata.continue,
    refetchInterval: options.refresh === true ? REFRESH_INTERVAL : false,
    enabled: options.enabled,
    refetchOnMount: options.refetchOnMount === true ? 'always' : true,
  });
}
