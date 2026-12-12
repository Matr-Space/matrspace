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

import { gatewayPaths } from '@matrspace/sdk';
import { createRootRoute, createRoute, createRouter, type RouterHistory } from '@tanstack/react-router';

import { RootLayout } from './layout/root-layout';
import { ApiResourcesPage } from './routes/api-resources/catalog';
import { ApiResourceDetailPage } from './routes/api-resources/detail';
import { ApiResourceListPage } from './routes/api-resources/list';
import { ClusterDetailPage } from './routes/cluster-detail';
import { ClustersPage } from './routes/clusters';
import { NotFoundPage } from './routes/not-found';
import { OverviewPage } from './routes/overview';
import { ProjectDetailPage } from './routes/project-detail';
import { ResourceDetailPage } from './routes/resource/detail';
import { validateObjectSearch } from './routes/resource/object-search';
import { ResourceListPage } from './routes/resource/list';
import { UsersPage } from './routes/users';
import { WorkspaceDetailPage } from './routes/workspace-detail';
import { WorkspacesPage } from './routes/workspaces';

/*
 * 宿主的路由表（代码定义，不用文件路由生成）。
 *
 * 页面都在 /console 之下（basepath，gatewayPaths.console）：这个前缀不与网关的任何其他路径重合，所以
 * /console/clusters/host/pods 这样的页面不会落进成员集群的 API /clusters/{name}/...（RFC 0001 §4.1、
 * RFC 0003 §9.6 判定标准第 1 项）。路由表里的路径与导航登记项的 path 都相对于这个前缀。
 *
 * 资源浏览按 GVR 配置驱动（resources/kinds.ts）：$resource 是资源的复数名，未知的资源显示“页面不存在”。
 * 带命名空间的对象的详情页把命名空间放进路径，与 Kubernetes 的 REST 路径同形。
 * 其余资源经“全部资源”（通用资源浏览器，长连接规格 W13）：/clusters/<集群>/api-resources[/<组>/<版本>/<资源>[/<名字>]]，
 * 核心组写作 core，命名空间在查询参数里。静态段 api-resources 优先于 $resource，不会被当成资源名。
 *
 * 宿主内部用 TanStack Router（RFC 0003 §9.6，已验证 7），路由库不进插件 API；插件只用 SDK 的路由原语
 * （RFC 0003 §9.2、§9.6，决定 H-5）。
 * TODO(RFC 0003 §9.6)：插件的 route 登记项在运行时挂到宿主的通配路由下，满足深链接、前进后退、懒加载、
 * 停用后移除四项判定标准。
 */

/** 资源列表的查询参数：命名空间筛选与名字搜索。都可省略。 */
export interface ResourceListSearch {
  namespace?: string;
  q?: string;
}

function optionalString(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined;
}

export function validateResourceListSearch(search: Record<string, unknown>): ResourceListSearch {
  return { namespace: optionalString(search.namespace), q: optionalString(search.q) };
}

const rootRoute = createRootRoute({
  component: RootLayout,
  notFoundComponent: NotFoundPage,
});

const overviewRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/',
  component: OverviewPage,
});

const clustersRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/clusters',
  component: ClustersPage,
});

const clusterRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/clusters/$cluster',
  component: ClusterDetailPage,
});

const resourceListRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/clusters/$cluster/$resource',
  validateSearch: validateResourceListSearch,
  component: ResourceListPage,
});

const clusterObjectRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/clusters/$cluster/$resource/$name',
  validateSearch: validateObjectSearch,
  component: ResourceDetailPage,
});

const namespacedObjectRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/clusters/$cluster/namespaces/$namespace/$resource/$name',
  validateSearch: validateObjectSearch,
  component: ResourceDetailPage,
});

/** “全部资源”的目录：搜索词。 */
export interface ApiResourcesSearch {
  q?: string;
}

export function validateApiResourcesSearch(search: Record<string, unknown>): ApiResourcesSearch {
  return { q: optionalString(search.q) };
}

/** “全部资源”的列表与详情：命名空间。 */
export interface ApiResourceSearch {
  namespace?: string;
}

export function validateApiResourceSearch(search: Record<string, unknown>): ApiResourceSearch {
  return { namespace: optionalString(search.namespace) };
}

const apiResourcesRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/clusters/$cluster/api-resources',
  validateSearch: validateApiResourcesSearch,
  component: ApiResourcesPage,
});

const apiResourceListRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/clusters/$cluster/api-resources/$group/$version/$resource',
  validateSearch: validateApiResourceSearch,
  component: ApiResourceListPage,
});

const apiResourceObjectRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/clusters/$cluster/api-resources/$group/$version/$resource/$name',
  validateSearch: validateApiResourceSearch,
  component: ApiResourceDetailPage,
});

const workspacesRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/workspaces',
  component: WorkspacesPage,
});

const workspaceRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/workspaces/$workspace',
  component: WorkspaceDetailPage,
});

const projectRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/workspaces/$workspace/projects/$project',
  component: ProjectDetailPage,
});

const usersRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/users',
  component: UsersPage,
});

export const routeTree = rootRoute.addChildren([
  overviewRoute,
  clustersRoute,
  clusterRoute,
  resourceListRoute,
  clusterObjectRoute,
  namespacedObjectRoute,
  apiResourcesRoute,
  apiResourceListRoute,
  apiResourceObjectRoute,
  workspacesRoute,
  workspaceRoute,
  projectRoute,
  usersRoute,
]);

export interface CreateShellRouterOptions {
  /** 测试时传入内存历史；默认用浏览器历史。 */
  history?: RouterHistory;
}

export function createShellRouter(options: CreateShellRouterOptions = {}) {
  return createRouter({ routeTree, history: options.history, basepath: gatewayPaths.console });
}

declare module '@tanstack/react-router' {
  interface Register {
    router: ReturnType<typeof createShellRouter>;
  }
}
