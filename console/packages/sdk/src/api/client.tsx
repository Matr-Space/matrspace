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

import { selfSubjectAccessReview, type AccessReviewAttributes, type SelfSubjectAccessReview } from './access';
import { discoverResources, type ApiResource } from './discovery';
import type { HttpClient } from './http';
import { readLines } from './lines';
import { gatewayPaths } from './paths';
import { TABLE_ACCEPT, toResourceTable, type ResourceTable, type TableOptions } from './table';
import type { KubeObject, ListOptions, ObjectList, PodList } from './types';

/**
 * 一类资源的位置。
 *
 * - 不填 cluster：hub 上的平台资源，/apis/<组>/<版本>[/namespaces/<命名空间>]/<资源>（组限网关的白名单）。
 * - 填 cluster：成员集群的 Kubernetes API，经集群代理 /clusters/<集群>/...；核心组（group 为空串）走
 *   /api/v1，其余走 /apis/<组>/<版本>（RFC 0001 §4.1）。
 */
export interface ResourceRef {
  /** API 组；核心组写空串。 */
  group: string;
  version: string;
  /** 资源的复数名，例如 clusters、pods。 */
  resource: string;
  /** 带命名空间的资源所在的命名空间；集群级资源、或者列出全部命名空间时不填。 */
  namespace?: string;
  /** 平台 Cluster 的名字；不填时是 hub 上的平台资源。 */
  cluster?: string;
}

/** 一个具体对象的位置。 */
export interface ObjectRef extends ResourceRef {
  name: string;
}

/** 列出某个成员集群里的 Pod。 */
export interface PodListOptions extends ListOptions {
  /** 平台 Cluster 的名字。 */
  cluster: string;
  /** 命名空间；不填时列出全部命名空间。 */
  namespace?: string;
}

/** 读 Pod 日志的参数，与 Kubernetes 的 PodLogOptions 同名。 */
export interface PodLogOptions {
  cluster: string;
  namespace: string;
  /** Pod 的名字。 */
  name: string;
  container?: string;
  tailLines?: number;
  follow?: boolean;
  previous?: boolean;
  timestamps?: boolean;
  /** 中止读取（离开页面、换容器时）；中止后 log 安静地结束。 */
  signal?: AbortSignal;
}

/** PATCH 的种类与对应的 Content-Type。网关与成员集群都接受 merge patch（契约）。 */
export type PatchType = 'merge' | 'json' | 'strategic';

const patchContentTypes: Record<PatchType, string> = {
  merge: 'application/merge-patch+json',
  json: 'application/json-patch+json',
  strategic: 'application/strategic-merge-patch+json',
};

export interface PatchOptions {
  /** 默认 merge。 */
  type?: PatchType;
  /** 子资源，例如 scale、status。 */
  subresource?: string;
}

export interface DeleteOptions {
  /** 级联删除的方式；不填时用服务端默认。 */
  propagationPolicy?: 'Foreground' | 'Background' | 'Orphan';
}

/**
 * 类型化 API 客户端。插件对平台与集群的一切读写都经它发出，以用户身份执行（RFC 0003 §9.4）。
 * 错误一律是 ApiError（Kubernetes Status 解析而来），401 由宿主统一处理。
 *
 * TODO(总体设计 4.1“契约”；RFC 0003 §9.3)：由 OpenAPI v3 生成的 TypeScript SDK 取代这个手写接口，
 * 覆盖 /apis、/clusters/{name}、/query 三条路径；数据钩子（基于宿主内部的请求缓存库）随之提供。
 */
export interface ApiClient {
  readonly apis: {
    /**
     * 列出 hub 上的一类平台资源。平台资源的类型在 OpenAPI 生成之前不进 SDK，由调用方给出 T。
     * 与 resources.list 等价（ref 不带 cluster 时）。
     */
    list<T extends KubeObject>(ref: ResourceRef, options?: ListOptions): Promise<ObjectList<T>>;
  };
  /** 通用的增删改查：平台资源与成员集群的资源都用它，由 ref 决定路径。 */
  readonly resources: {
    list<T extends KubeObject>(ref: ResourceRef, options?: ListOptions): Promise<ObjectList<T>>;
    get<T extends KubeObject>(ref: ObjectRef): Promise<T>;
    /** POST 到集合路径；ref 不带名字。 */
    create<T extends KubeObject>(ref: ResourceRef, object: T): Promise<T>;
    /** PUT 完整对象；object 应带 metadata.resourceVersion，冲突时得到 409。 */
    update<T extends KubeObject>(ref: ObjectRef, object: T): Promise<T>;
    patch<T>(ref: ObjectRef, patch: unknown, options?: PatchOptions): Promise<T>;
    delete(ref: ObjectRef, options?: DeleteOptions): Promise<unknown>;
    /**
     * 以 Table 形式列出（Accept 带 as=Table，见 table.ts）：服务端按资源自己的打印列返回，任意资源（含 CRD）
     * 都有列表。limit 默认 100，下一页用返回的 metadata.continue。
     */
    table(ref: ResourceRef, options?: TableOptions): Promise<ResourceTable>;
  };
  /** 成员集群的 API 发现（见 discovery.ts）。 */
  readonly discovery: {
    /** 这个集群上全部可以列出的资源（各组的首选版本）：/clusters/<集群>/api 与 /apis。 */
    resources(cluster: string): Promise<ApiResource[]>;
  };
  /**
   * 访问检查（SelfSubjectAccessReview）。结果只决定界面上显示哪些操作，不是授权，见 access.ts。
   */
  readonly authorization: {
    /**
     * 当前用户能否在成员集群上做这个动作：POST /clusters/<集群>/apis/authorization.k8s.io/v1/selfsubjectaccessreviews，
     * 返回 status.allowed。请求失败时抛 ApiError，由调用方决定怎样处理（外壳按“允许”处理，由服务端裁决）。
     */
    review(attrs: AccessReviewAttributes): Promise<boolean>;
  };
  readonly pods: {
    /** 列出成员集群里的 Pod：/clusters/{name}/api/v1/[namespaces/{ns}/]pods，经集群代理走成员 apiserver。 */
    list(options: PodListOptions): Promise<PodList>;
    /**
     * 读 Pod 日志，按行回调：没有 follow 时读完即结束；follow 时直到服务端关闭连接或 signal 中止。
     * 用 fetch 的 ReadableStream 逐块读取，不经 WebSocket。
     */
    log(options: PodLogOptions, onLines: (lines: string[]) => void): Promise<void>;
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

/** 资源的集合路径（列出、创建）。 */
export function resourcePath(ref: ResourceRef): string {
  const prefix = ref.cluster === undefined ? '' : gatewayPaths.cluster(ref.cluster);
  const groupVersion =
    ref.group === ''
      ? `/api/${encodeURIComponent(ref.version)}`
      : `${gatewayPaths.apis}/${encodeURIComponent(ref.group)}/${encodeURIComponent(ref.version)}`;
  const ns = ref.namespace === undefined ? '' : `/namespaces/${encodeURIComponent(ref.namespace)}`;
  return `${prefix}${groupVersion}${ns}/${encodeURIComponent(ref.resource)}`;
}

/** 单个对象的路径；subresource 例如 scale、log。 */
export function objectPath(ref: ObjectRef, subresource?: string): string {
  const sub = subresource === undefined ? '' : `/${encodeURIComponent(subresource)}`;
  return `${resourcePath(ref)}/${encodeURIComponent(ref.name)}${sub}`;
}

/** 成员集群里 Pod 列表的路径。 */
export function podsPath(options: Pick<PodListOptions, 'cluster' | 'namespace'>): string {
  return resourcePath({ group: '', version: 'v1', resource: 'pods', ...options });
}

/** 在同源的网关客户端之上构造 ApiClient。 */
export function createApiClient(http: HttpClient): ApiClient {
  const list = <T extends KubeObject>(ref: ResourceRef, options?: ListOptions) =>
    http.get<ObjectList<T>>(resourcePath(ref), { query: listQuery(options) });

  return {
    apis: { list },
    resources: {
      list,
      get: <T extends KubeObject>(ref: ObjectRef) => http.get<T>(objectPath(ref)),
      create: <T extends KubeObject>(ref: ResourceRef, object: T) =>
        http.request<T>('POST', resourcePath(ref), { body: object }),
      update: <T extends KubeObject>(ref: ObjectRef, object: T) =>
        http.request<T>('PUT', objectPath(ref), { body: object }),
      patch: <T,>(ref: ObjectRef, patch: unknown, options: PatchOptions = {}) =>
        http.request<T>('PATCH', objectPath(ref, options.subresource), {
          body: patch,
          contentType: patchContentTypes[options.type ?? 'merge'],
        }),
      delete: (ref: ObjectRef, options: DeleteOptions = {}) =>
        http.request<unknown>(
          'DELETE',
          objectPath(ref),
          options.propagationPolicy === undefined
            ? {}
            : { body: { kind: 'DeleteOptions', apiVersion: 'v1', propagationPolicy: options.propagationPolicy } },
        ),
      table: async (ref: ResourceRef, options: TableOptions = {}) =>
        toResourceTable(
          await http.get<unknown>(resourcePath(ref), {
            accept: TABLE_ACCEPT,
            query: { limit: options.limit ?? 100, continue: options.continue, labelSelector: options.labelSelector },
          }),
        ),
    },
    discovery: {
      resources: (cluster: string) => discoverResources(http, cluster),
    },
    authorization: {
      review: async (attrs) => {
        const review = await http.request<SelfSubjectAccessReview>(
          'POST',
          resourcePath({ cluster: attrs.cluster, group: 'authorization.k8s.io', version: 'v1', resource: 'selfsubjectaccessreviews' }),
          { body: selfSubjectAccessReview(attrs) },
        );
        return review.status?.allowed === true;
      },
    },
    pods: {
      list: (options) => http.get<PodList>(podsPath(options), { query: listQuery(options) }),
      log: async (options, onLines) => {
        const path = objectPath(
          { group: '', version: 'v1', resource: 'pods', cluster: options.cluster, namespace: options.namespace, name: options.name },
          'log',
        );
        let response: Response;
        try {
          response = await http.raw('GET', path, {
            // kube-apiserver 的日志接口按内容协商只认 */* 与 JSON 类，带 text/plain 会得 406。
            accept: '*/*',
            signal: options.signal,
            query: {
              container: options.container,
              tailLines: options.tailLines,
              follow: options.follow === true ? true : undefined,
              previous: options.previous === true ? true : undefined,
              timestamps: options.timestamps === true ? true : undefined,
            },
          });
        } catch (error) {
          if (options.signal?.aborted === true) {
            return;
          }
          throw error;
        }
        await readLines(response, onLines, options.signal);
      },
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
