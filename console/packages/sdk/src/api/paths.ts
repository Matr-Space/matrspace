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

/** 路径的一段是 . 或 ..。 */
export class PathSegmentError extends Error {
  constructor(segment: string) {
    super(`invalid path segment ${JSON.stringify(segment)}`);
    this.name = 'PathSegmentError';
  }
}

/**
 * 编码路径的一段。encodeURIComponent 不编码点：. 与 .. 会原样留在路径里，浏览器按 WHATWG URL 把它们折叠成
 * 当前与上一级目录，请求就出了本该在的前缀（例如 /clusters/<集群>/ 之下）。这些段里有成员集群给的值
 * （API 发现里的组、版本与资源，Table 里的名字），kube-apiserver 本来也不接受这两个名字，这里直接拒绝。
 */
export function encodeSegment(segment: string): string {
  if (segment === '.' || segment === '..') {
    throw new PathSegmentError(segment);
  }
  return encodeURIComponent(segment);
}

/**
 * 网关上控制台会用到的同源路径（RFC 0001 §4.1 的 URL 空间）。
 * 控制台与网关同源，不开 CORS；浏览器只持有会话 cookie（总体设计 4.8）。
 */
export const gatewayPaths = {
  /**
   * 控制台自身的页面：/console/...。这个前缀不与网关的任何其他路径重合（与网关 internal/gateway/console 的
   * Prefix 一致），插件的 route 也挂在它之下（RFC 0003 §9.4、§9.6）。
   */
  console: '/console',
  /** hub 上的平台资源：/apis/<组>/... */
  apis: '/apis',
  /** 成员集群的 Kubernetes API：/clusters/{name}/... */
  cluster: (name: string): string => `/clusters/${encodeSegment(name)}`,
  /** 分页、搜索、过滤视图（总体设计 4.1 查询下推） */
  query: '/query',
  /** 扩展 API：/ext/{extension}/... */
  extension: (name: string): string => `/ext/${encodeSegment(name)}`,
  /** 前端插件的静态资源：/plugins/<扩展名>/<子制品 digest>/...（RFC 0003 §9.5） */
  plugin: (name: string, digest: string): string =>
    `/plugins/${encodeSegment(name)}/${encodeSegment(digest)}/`,
} as const;
