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

import { useContributions, useI18n } from '@matrspace/sdk';
import { Link, useParams, useRouterState, type LinkProps } from '@tanstack/react-router';
import type { ReactNode } from 'react';

import { clusterNavPath, groupNav, navForScope } from '../builtin';
import { isPlatformNavActive } from './scope';

function NavLink({ to, active, children }: { to: string; active: boolean; children: ReactNode }) {
  return (
    <Link
      // 登记项的 path 是运行时的字符串，不在路由表的类型里。
      to={to as LinkProps['to']}
      aria-current={active ? 'page' : undefined}
      className={
        'block rounded-md px-2 py-1.5 text-md hover:bg-bg focus-visible:outline-2 focus-visible:outline-focus-ring ' +
        (active ? 'bg-bg font-medium text-primary' : 'text-fg')
      }
    >
      {children}
    </Link>
  );
}

function SectionTitle({ children }: { children: ReactNode }) {
  return <p className="px-2 pt-3 pb-1 text-sm font-semibold tracking-wide text-fg-muted uppercase">{children}</p>;
}

/**
 * 左侧导航：平台作用域的导航项，加当前集群的资源导航（工作负载、配置、存储分组）。
 * 导航项来自扩展点登记表，内置页面与插件同一来源（总体设计 4.8）。
 */
export function Sidebar({ cluster }: { cluster: string }) {
  const { t } = useI18n();
  const all = useContributions('nav');
  const routeId = useRouterState({ select: (state) => state.matches.at(-1)?.routeId });
  const params = useParams({ strict: false });
  const platformItems = navForScope(all, 'platform');
  const clusterSections = groupNav(navForScope(all, 'cluster'));

  // “全部资源”的页面也带 $resource 参数（例如 /api-resources/core/v1/pods），只算“全部资源”这一项。
  const onApiResources = routeId?.startsWith('/clusters/$cluster/api-resources') === true;
  const clusterItemActive = (path: string) =>
    params.cluster === cluster &&
    (onApiResources ? path === '/api-resources' : params.resource !== undefined && `/${params.resource}` === path);

  return (
    <nav
      aria-label={t('shell.nav.label')}
      className="w-56 shrink-0 overflow-y-auto border-r border-border bg-surface px-2 pb-4"
    >
      <SectionTitle>{t('shell.nav.platform')}</SectionTitle>
      <ul className="flex flex-col gap-0.5">
        {platformItems.map((item) => (
          <li key={item.id}>
            <NavLink to={item.path} active={isPlatformNavActive(item.path, routeId)}>
              {t(item.title)}
            </NavLink>
          </li>
        ))}
      </ul>
      <SectionTitle>{t('shell.nav.cluster', { name: cluster })}</SectionTitle>
      <ul className="flex flex-col gap-0.5">
        {clusterSections.map((section) =>
          section.group === undefined ? (
            section.items.map((item) => (
              <li key={item.id}>
                <NavLink to={clusterNavPath(cluster, item.path)} active={clusterItemActive(item.path)}>
                  {t(item.title)}
                </NavLink>
              </li>
            ))
          ) : (
            <li key={section.group}>
              <p className="px-2 pt-2 pb-0.5 text-sm text-fg-muted">{t(section.group)}</p>
              <ul className="flex flex-col gap-0.5 pl-3">
                {section.items.map((item) => (
                  <li key={item.id}>
                    <NavLink to={clusterNavPath(cluster, item.path)} active={clusterItemActive(item.path)}>
                      {t(item.title)}
                    </NavLink>
                  </li>
                ))}
              </ul>
            </li>
          ),
        )}
      </ul>
    </nav>
  );
}
