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

import { createContext, useContext, type ReactNode } from 'react';

import type { HttpClient } from './http';
import { gatewayPaths } from './paths';
import type { KubeObject, ListOptions, ObjectList, PodList } from './types';

/** hub 上的一类平台资源：/apis/<组>/<版本>[/namespaces/<命名空间>]/<资源>。 */
export interface ResourceRef {
  group: string;
  version: string;
  /** 资源的复数名，例如 clusters。 */
  resource: string;
  /** 带命名空间的资源所在的命名空间；集群级资源不填。 */
  namespace?: string;
}

/** 列出某个成员集群里的 Pod。 */
export interface PodListOptions extends ListOptions {
  /** 平台 Cluster 的名字。 */
  cluster: string;
  /** 命名空间；不填时列出全部命名空间。 */
  namespace?: string;
}

/**
 * 类型化 API 客户端。插件对平台与集群的一切读写都经它发出，以用户身份执行（RFC 0003 §9.4）。
 *
 * TODO(总体设计 4.1“契约”；RFC 0003 §9.3)：由 OpenAPI v3 生成的 TypeScript SDK 取代这个手写接口，
 * 覆盖 /apis、/clusters/{name}、/query 三条路径；数据钩子（基于宿主内部的请求缓存库）随之提供。
 */
export interface ApiClient {
  readonly apis: {
    /**
     * 列出 hub 上的一类平台资源。平台资源的类型在 OpenAPI 生成之前不进 SDK，由调用方给出 T。
     */
    list<T extends KubeObject>(ref: ResourceRef, options?: ListOptions): Promise<ObjectList<T>>;
  };
  readonly pods: {
    /** 列出成员集群里的 Pod：/clusters/{name}/api/v1/[namespaces/{ns}/]pods，经集群代理走成员 apiserver。 */
    list(options: PodListOptions): Promise<PodList>;
  };
}

function listQuery(options: ListOptions = {}) {
  return {
    limit: options.limit,
    continue: options.continue,
    labelSelector: options.labelSelector,
    fieldSelector: options.fieldSelector,
  };
}

/** 平台资源的路径。 */
export function resourcePath(ref: ResourceRef): string {
  const base = `${gatewayPaths.apis}/${encodeURIComponent(ref.group)}/${encodeURIComponent(ref.version)}`;
  const ns = ref.namespace === undefined ? '' : `/namespaces/${encodeURIComponent(ref.namespace)}`;
  return `${base}${ns}/${encodeURIComponent(ref.resource)}`;
}

/** 成员集群里 Pod 列表的路径。 */
export function podsPath(options: Pick<PodListOptions, 'cluster' | 'namespace'>): string {
  const ns = options.namespace === undefined ? '' : `/namespaces/${encodeURIComponent(options.namespace)}`;
  return `${gatewayPaths.cluster(options.cluster)}/api/v1${ns}/pods`;
}

/** 在同源的网关客户端之上构造 ApiClient。 */
export function createApiClient(http: HttpClient): ApiClient {
  return {
    apis: {
      list: <T extends KubeObject>(ref: ResourceRef, options?: ListOptions) =>
        http.get<ObjectList<T>>(resourcePath(ref), { query: listQuery(options) }),
    },
    pods: {
      list: (options) => http.get<PodList>(podsPath(options), { query: listQuery(options) }),
    },
  };
}

const ApiClientContext = createContext<ApiClient | null>(null);

export interface ApiClientProviderProps {
  client: ApiClient;
  children?: ReactNode;
}

/** 由宿主提供 API 客户端；插件拿到的是宿主那一份（SDK 运行时是单例）。 */
export function ApiClientProvider({ client, children }: ApiClientProviderProps) {
  return <ApiClientContext value={client}>{children}</ApiClientContext>;
}

/** 读取 API 客户端。必须在 ApiClientProvider 之内调用。 */
export function useApiClient(): ApiClient {
  const client = useContext(ApiClientContext);
  if (client === null) {
    throw new Error('useApiClient must be used within an ApiClientProvider');
  }
  return client;
}
