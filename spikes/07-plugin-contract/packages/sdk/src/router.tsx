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

/*
 * 路由原语（RFC 0003 §9.6）：插件只用这里的 Link、useNavigate、useParams、useSearch，不直接导入任何路由库。
 *
 * SDK 本身不依赖路由库：宿主把自己内部路由库的实现经 RouterAdapterProvider 注入（验证 7 的原型里是
 * TanStack Router）。宿主换路由库时只换适配器，插件不变。
 *
 * 插件的 route 登记项（plugin.json 里形如 "/widgets/*"）由宿主挂成一条通配路由；通配之下的子路径由
 * PluginRoutes 按插件自己写的相对模式匹配。
 */

import { createContext, useContext, useMemo, type ComponentType, type ReactNode } from 'react';

export interface LinkProps {
  /** 控制台之内的绝对路径（相对于 /console），例如 "/widgets/demo-1"。 */
  to: string;
  search?: Readonly<Record<string, string>>;
  replace?: boolean;
  children?: ReactNode;
  'aria-label'?: string;
}

export interface NavigateOptions {
  search?: Readonly<Record<string, string>>;
  replace?: boolean;
}

export type NavigateFn = (to: string, options?: NavigateOptions) => void;

/** 宿主提供的路由实现。 */
export interface RouterAdapter {
  Link: ComponentType<LinkProps>;
  useNavigate: () => NavigateFn;
  /** 当前路径（相对于 /console）。 */
  usePathname: () => string;
  /** 当前查询参数，值一律为字符串。 */
  useSearch: () => Readonly<Record<string, string>>;
}

const RouterAdapterContext = createContext<RouterAdapter | null>(null);

export interface RouterAdapterProviderProps {
  adapter: RouterAdapter;
  children?: ReactNode;
}

export function RouterAdapterProvider({ adapter, children }: RouterAdapterProviderProps) {
  return <RouterAdapterContext value={adapter}>{children}</RouterAdapterContext>;
}

function useAdapter(): RouterAdapter {
  const adapter = useContext(RouterAdapterContext);
  if (adapter === null) {
    throw new Error('router primitives must be used within a RouterAdapterProvider');
  }
  return adapter;
}

export function Link(props: LinkProps) {
  const { Link: Impl } = useAdapter();
  return <Impl {...props} />;
}

export function useNavigate(): NavigateFn {
  return useAdapter().useNavigate();
}

export function useSearch(): Readonly<Record<string, string>> {
  return useAdapter().useSearch();
}

export function usePathname(): string {
  return useAdapter().usePathname();
}

/** 插件路由的挂载点：宿主在挂载插件的 route 组件时提供，值为通配之前的前缀，例如 "/widgets"。 */
const PluginRouteBaseContext = createContext<string | null>(null);

export interface PluginRouteBaseProviderProps {
  base: string;
  children?: ReactNode;
}

export function PluginRouteBaseProvider({ base, children }: PluginRouteBaseProviderProps) {
  return <PluginRouteBaseContext value={base}>{children}</PluginRouteBaseContext>;
}

/** 插件路由的前缀；插件据此拼出自己的链接。 */
export function usePluginRouteBase(): string {
  const base = useContext(PluginRouteBaseContext);
  if (base === null) {
    throw new Error('usePluginRouteBase must be used within a plugin route');
  }
  return base;
}

const ParamsContext = createContext<Readonly<Record<string, string>>>({});

/** 当前匹配到的路由参数（PluginRoutes 的 ":name" 段）。 */
export function useParams(): Readonly<Record<string, string>> {
  return useContext(ParamsContext);
}

export interface PluginRouteDef {
  /** 相对于插件路由前缀的模式，例如 "/"、"/:name"、"/:name/edit"。 */
  path: string;
  element: ReactNode;
}

/** 按顺序匹配，返回第一个匹配项的参数；都不匹配时返回 null。 */
export function matchPluginPath(pattern: string, path: string): Record<string, string> | null {
  const split = (p: string) => p.split('/').filter((s) => s.length > 0);
  const want = split(pattern);
  const got = split(path);
  if (want.length !== got.length) {
    return null;
  }
  const params: Record<string, string> = {};
  for (let i = 0; i < want.length; i++) {
    const w = want[i] ?? '';
    const g = got[i] ?? '';
    if (w.startsWith(':')) {
      params[w.slice(1)] = decodeURIComponent(g);
    } else if (w !== g) {
      return null;
    }
  }
  return params;
}

export interface PluginRoutesProps {
  routes: readonly PluginRouteDef[];
  /** 都不匹配时显示的内容；不填时显示宿主经 NotFoundProvider 提供的“页面不存在”。 */
  fallback?: ReactNode;
}

const NotFoundContext = createContext<ReactNode>(null);

export function NotFoundProvider({ element, children }: { element: ReactNode; children?: ReactNode }) {
  return <NotFoundContext value={element}>{children}</NotFoundContext>;
}

/** 插件内部的子路由。 */
export function PluginRoutes({ routes, fallback }: PluginRoutesProps) {
  const base = usePluginRouteBase();
  const pathname = usePathname();
  const notFound = useContext(NotFoundContext);
  const rest = pathname.startsWith(base) ? pathname.slice(base.length) : pathname;
  const matched = useMemo(() => {
    for (const route of routes) {
      const params = matchPluginPath(route.path, rest);
      if (params !== null) {
        return { route, params };
      }
    }
    return null;
  }, [routes, rest]);
  if (matched === null) {
    return <>{fallback ?? notFound}</>;
  }
  return <ParamsContext value={matched.params}>{matched.route.element}</ParamsContext>;
}
