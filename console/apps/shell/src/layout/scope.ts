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

import { platformScope, type Scope } from '@matrspace/sdk';

/** 路由参数里与作用域有关的部分。 */
export interface ScopeParams {
  cluster?: string;
  workspace?: string;
  project?: string;
}

/**
 * 由当前路由推出作用域（总体设计 4.8 的作用域上下文）：项目页 → 项目，企业空间页 → 企业空间，
 * /clusters/<集群>/... → 集群，其余 → 平台。
 */
export function scopeFromParams(params: ScopeParams): Scope {
  if (params.workspace !== undefined && params.project !== undefined) {
    return { kind: 'project', workspace: params.workspace, project: params.project };
  }
  if (params.workspace !== undefined) {
    return { kind: 'workspace', workspace: params.workspace };
  }
  if (params.cluster !== undefined) {
    return { kind: 'cluster', cluster: params.cluster };
  }
  return platformScope;
}

/** 平台导航项是否算“当前页”：路由 id 等于 path，或者是它的子页面（集群里的资源页除外，它们属于集群导航）。 */
export function isPlatformNavActive(path: string, routeId: string | undefined): boolean {
  if (routeId === undefined) {
    return false;
  }
  if (path === '/') {
    return routeId === '/';
  }
  if (routeId.startsWith('/clusters/$cluster/')) {
    return false;
  }
  return routeId === path || routeId.startsWith(`${path}/`);
}
