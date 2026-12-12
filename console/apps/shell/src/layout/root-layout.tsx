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

import { ScopeProvider, type ScopeContextValue } from '@matrspace/sdk';
import { Outlet, useNavigate, useParams, useRouterState } from '@tanstack/react-router';
import { useMemo, useState } from 'react';

import { hubClusterName } from '../api/cluster';
import { NowProvider } from '../components/now';
import { scopeFromParams } from './scope';
import { Sidebar } from './sidebar';
import { Topbar } from './topbar';

/**
 * 外壳的整体布局：顶栏（产品名、集群切换、作用域、语言、用户菜单）、左侧导航与内容区。
 * 作用域随路由切换：内容区外层按当前路由重新提供作用域上下文（总体设计 4.8）。
 * TODO(总体设计 4.8)：命令面板（⌘K）、AI 助手侧栏。
 */
export function RootLayout() {
  const params = useParams({ strict: false });
  const routeId = useRouterState({ select: (state) => state.matches.at(-1)?.routeId });
  const navigate = useNavigate();
  // 不在集群页面时，侧栏的集群导航沿用上次选的集群；单集群模式下就是 host。
  const [selectedCluster, setSelectedCluster] = useState(hubClusterName);
  const cluster = params.cluster ?? selectedCluster;
  const scopeValue = useMemo<ScopeContextValue>(
    () => ({ scope: scopeFromParams({ cluster: params.cluster, workspace: params.workspace, project: params.project }) }),
    [params.cluster, params.workspace, params.project],
  );

  // 切换集群（长连接规格 W12）：资源页跳到新集群的同类资源列表；“全部资源”里保留组、版本与资源
  // （对象与命名空间属于原集群，不带过去）；其余页面跳到新集群的详情。
  const onClusterChange = (next: string) => {
    setSelectedCluster(next);
    if (routeId?.startsWith('/clusters/$cluster/api-resources/') === true && params.group !== undefined && params.version !== undefined && params.resource !== undefined) {
      void navigate({
        to: '/clusters/$cluster/api-resources/$group/$version/$resource',
        params: { cluster: next, group: params.group, version: params.version, resource: params.resource },
      });
    } else if (routeId === '/clusters/$cluster/api-resources') {
      void navigate({ to: '/clusters/$cluster/api-resources', params: { cluster: next } });
    } else if (params.cluster !== undefined && params.resource !== undefined) {
      void navigate({ to: '/clusters/$cluster/$resource', params: { cluster: next, resource: params.resource } });
    } else {
      void navigate({ to: '/clusters/$cluster', params: { cluster: next } });
    }
  };

  return (
    <NowProvider>
      <div className="flex h-screen flex-col bg-bg text-fg">
        <Topbar cluster={cluster} onClusterChange={onClusterChange} scope={scopeValue.scope} />
        <div className="flex min-h-0 flex-1">
          <Sidebar cluster={cluster} />
          <main className="min-w-0 flex-1 overflow-y-auto">
            <ScopeProvider value={scopeValue}>
              <Outlet />
            </ScopeProvider>
          </main>
        </div>
      </div>
    </NowProvider>
  );
}
