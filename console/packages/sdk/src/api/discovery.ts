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

import type { HttpClient } from './http';
import { encodeSegment, gatewayPaths } from './paths';

/*
 * API 发现（通用资源浏览器，长连接规格 W13）：经集群代理读成员集群的 /api 与 /apis，得到这个集群上
 * 能列出的全部资源（含 CRD 与聚合 API），供“全部资源”的目录与“从 YAML 创建”的 kind → 资源映射。
 *
 * 优先用聚合发现（apidiscovery.k8s.io/v2 的 APIGroupDiscoveryList：两次请求拿到全部组、版本与资源；
 * Kubernetes 1.30 起为 GA，纳管档的 1.35 起都支持）；Accept 里另给 application/json;q=0.9，服务端不支持时
 * 回落到旧格式（/api 的 APIVersions、/apis 的 APIGroupList），这时再按每个组的首选版本读 APIResourceList。
 * 两种格式都只取首选版本（v2 的 versions[0]，旧格式的 preferredVersion），跳过没有 list 动词的资源与
 * 子资源（旧格式里名字带 /，v2 里在 subresources 下，本来就不在资源列表里）。
 *
 * 响应来自成员集群，按不受信任的输入解析：形状不对的项跳过（组、版本、资源还要能放进路径，见 pathSegment），
 * 整体不是认识的格式时抛 DiscoveryError。
 */

/** 聚合发现的 Accept：v2 优先，旧格式兜底。 */
export const DISCOVERY_ACCEPT = 'application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList,application/json;q=0.9';

/** 一类可以列出的资源（首选版本）。 */
export interface ApiResource {
  /** API 组；核心组为空串。 */
  group: string;
  /** 首选版本。 */
  version: string;
  /** 复数名。 */
  resource: string;
  kind: string;
  namespaced: boolean;
  verbs: string[];
  shortNames: string[];
  categories: string[];
}

/** 发现文档的格式不对。 */
export class DiscoveryError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'DiscoveryError';
  }
}

type Json = Record<string, unknown>;

function isRecord(value: unknown): value is Json {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function strings(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((v): v is string => typeof v === 'string') : [];
}

function nonEmptyString(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined;
}

/**
 * 要拼进请求路径的一段（组、版本、资源）：非空，且不是 . 或 ..。encodeURIComponent 不编码点，浏览器会把
 * 这两段当成当前与上一级目录折叠掉，请求就出了 /clusters/<集群>/ 的前缀（kube-apiserver 同样不接受这两个名字）。
 */
function pathSegment(value: unknown): string | undefined {
  const text = nonEmptyString(value);
  return text === '.' || text === '..' ? undefined : text;
}

/** 能在浏览器里列出的资源：有 list 动词、不是子资源。 */
function listable(resource: string, verbs: readonly string[]): boolean {
  return !resource.includes('/') && verbs.includes('list');
}

/** 解析聚合发现 v2（APIGroupDiscoveryList）。核心组的 metadata.name 为空。 */
export function parseAggregatedDiscovery(document: unknown): ApiResource[] {
  if (!isRecord(document) || document.kind !== 'APIGroupDiscoveryList' || !Array.isArray(document.items)) {
    throw new DiscoveryError('not an APIGroupDiscoveryList');
  }
  const result: ApiResource[] = [];
  for (const item of document.items) {
    if (!isRecord(item)) {
      continue;
    }
    // 核心组的名字为空（或缺省）；其余的组名同样要能放进路径。
    const name = isRecord(item.metadata) ? item.metadata.name : undefined;
    const group = name === undefined || name === '' ? '' : pathSegment(name);
    const preferred = Array.isArray(item.versions) ? item.versions.find(isRecord) : undefined;
    const version = preferred === undefined ? undefined : pathSegment(preferred.version);
    if (group === undefined || preferred === undefined || version === undefined || !Array.isArray(preferred.resources)) {
      continue;
    }
    for (const r of preferred.resources) {
      if (!isRecord(r)) {
        continue;
      }
      const resource = pathSegment(r.resource);
      const kind = isRecord(r.responseKind) ? nonEmptyString(r.responseKind.kind) : undefined;
      const verbs = strings(r.verbs);
      if (resource === undefined || kind === undefined || !listable(resource, verbs)) {
        continue;
      }
      result.push({
        group,
        version,
        resource,
        kind,
        namespaced: r.scope === 'Namespaced',
        verbs,
        shortNames: strings(r.shortNames),
        categories: strings(r.categories),
      });
    }
  }
  return result;
}

/** 解析旧格式的 APIResourceList（/api/<v>、/apis/<组>/<v>）。 */
export function parseApiResourceList(document: unknown, group: string, version: string): ApiResource[] {
  if (!isRecord(document) || document.kind !== 'APIResourceList' || !Array.isArray(document.resources)) {
    throw new DiscoveryError('not an APIResourceList');
  }
  const result: ApiResource[] = [];
  for (const r of document.resources) {
    if (!isRecord(r)) {
      continue;
    }
    const resource = pathSegment(r.name);
    const kind = nonEmptyString(r.kind);
    const verbs = strings(r.verbs);
    if (resource === undefined || kind === undefined || !listable(resource, verbs)) {
      continue;
    }
    result.push({
      group,
      version,
      resource,
      kind,
      namespaced: r.namespaced === true,
      verbs,
      shortNames: strings(r.shortNames),
      categories: strings(r.categories),
    });
  }
  return result;
}

/** 旧格式里要逐个读的组与版本：/api 的 APIVersions 取第一个版本，/apis 的 APIGroupList 取各组的首选版本。 */
export function legacyGroupVersions(document: unknown): { group: string; version: string }[] {
  if (isRecord(document) && document.kind === 'APIVersions') {
    const version = Array.isArray(document.versions) ? pathSegment(document.versions[0]) : undefined;
    return version === undefined ? [] : [{ group: '', version }];
  }
  if (isRecord(document) && document.kind === 'APIGroupList' && Array.isArray(document.groups)) {
    const result: { group: string; version: string }[] = [];
    for (const g of document.groups) {
      if (!isRecord(g)) {
        continue;
      }
      const group = pathSegment(g.name);
      const preferred = isRecord(g.preferredVersion) ? pathSegment(g.preferredVersion.version) : undefined;
      const first = Array.isArray(g.versions) ? g.versions.find(isRecord) : undefined;
      const version = preferred ?? (first === undefined ? undefined : pathSegment(first.version));
      if (group !== undefined && version !== undefined) {
        result.push({ group, version });
      }
    }
    return result;
  }
  throw new DiscoveryError('not an APIVersions or APIGroupList');
}

function groupVersionPath(cluster: string, group: string, version: string): string {
  const prefix = gatewayPaths.cluster(cluster);
  return group === ''
    ? `${prefix}/api/${encodeSegment(version)}`
    : `${prefix}/apis/${encodeSegment(group)}/${encodeSegment(version)}`;
}

/** 一个发现文档（/api 或 /apis）里的资源：v2 直接解析，旧格式再逐个组读 APIResourceList。 */
async function resourcesOf(http: HttpClient, cluster: string, document: unknown): Promise<ApiResource[]> {
  if (isRecord(document) && document.kind === 'APIGroupDiscoveryList') {
    return parseAggregatedDiscovery(document);
  }
  const groupVersions = legacyGroupVersions(document);
  // 某个组读不到（例如聚合 API 的后端不可用，503）时跳过它，其余照常（kubectl 同样只报部分发现失败）。
  const lists = await Promise.all(
    groupVersions.map(async ({ group, version }) => {
      try {
        return parseApiResourceList(await http.get(groupVersionPath(cluster, group, version)), group, version);
      } catch {
        return [];
      }
    }),
  );
  return lists.flat();
}

/** 读某个集群的全部可列出资源：/clusters/<集群>/api 与 /clusters/<集群>/apis。 */
export async function discoverResources(http: HttpClient, cluster: string): Promise<ApiResource[]> {
  const prefix = gatewayPaths.cluster(cluster);
  const [core, groups] = await Promise.all([
    http.get(`${prefix}/api`, { accept: DISCOVERY_ACCEPT }),
    http.get(`${prefix}/apis`, { accept: DISCOVERY_ACCEPT }),
  ]);
  const [coreResources, groupResources] = await Promise.all([resourcesOf(http, cluster, core), resourcesOf(http, cluster, groups)]);
  return [...coreResources, ...groupResources];
}
