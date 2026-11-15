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
import { ClustersPage } from './routes/clusters';
import { HomePage } from './routes/home';
import { NotFoundPage } from './routes/not-found';

/*
 * 宿主的路由表（代码定义，不用文件路由生成）。
 *
 * 页面都在 /console 之下（basepath，gatewayPaths.console）：这个前缀不与网关的任何其他路径重合，所以集群
 * 列表 /console/clusters 与将来的集群详情页不会落进成员集群的 API /clusters/{name}/...（RFC 0001 §4.1、
 * RFC 0003 §9.6 判定标准第 1 项）。路由表里的路径与导航登记项的 path 都相对于这个前缀。
 *
 * 宿主内部用 TanStack Router 是工作假设，路由库不进插件 API；插件只用 SDK 的路由原语
 * （RFC 0003 §9.6）。
 * TODO(RFC 0003 §9.6、§17 验证 7)：插件的 route 登记项在运行时挂到宿主的通配路由下，
 * 按深链接、前进后退、懒加载、停用后移除四项判定标准验证后再定是否保留 TanStack Router。
 */

const rootRoute = createRootRoute({
  component: RootLayout,
  notFoundComponent: NotFoundPage,
});

const homeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/',
  component: HomePage,
});

const clustersRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/clusters',
  component: ClustersPage,
});

export const routeTree = rootRoute.addChildren([homeRoute, clustersRoute]);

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
