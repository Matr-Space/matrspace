// 宿主的路由（TanStack Router，代码定义）。插件的 route 登记项在启动时、按网关返回的已启用插件挂成通配路由：
// "/widgets/*" 挂成 "/widgets/$"（也匹配 "/widgets"），组件按需加载（RFC 0003 §9.6）。停用的插件在下一次页面加载时
// 不在列表里，它的路径落到根路由的 notFoundComponent（判定标准第 4 项）。
import {
  NotFoundProvider,
  PluginRouteBaseProvider,
  RouterAdapterProvider,
  useScope,
  type LinkProps,
  type NavigateFn,
  type RouteComponentProps,
  type RouteContribution,
  type RouterAdapter,
} from '@matrspace/sdk';
import { Notice, Page, Spinner } from '@matrspace/ui';
import {
  createRootRoute,
  createRoute,
  createRouter,
  Link as TanLink,
  Outlet,
  useLocation,
  useNavigate as useTanNavigate,
  type AnyRoute,
  type RouterHistory,
} from '@tanstack/react-router';
import { Component, lazy, Suspense, useMemo, type ComponentType, type ReactNode } from 'react';

import { Layout } from './layout';
import { GadgetCreatePage } from './pages/gadget-create';
import { GadgetDetailPage } from './pages/gadget-detail';
import { GadgetListPage } from './pages/gadget-list';
import { HomePage } from './pages/home';
import { NotFoundPage } from './pages/not-found';
import { OverviewPage } from './pages/overview';
import { labRoutes } from './lab/routes';
import type { LoadedPlugin } from './plugins/loader';

const CONSOLE = '/console';

function stripBase(pathname: string): string {
  if (pathname === CONSOLE) return '/';
  return pathname.startsWith(`${CONSOLE}/`) ? pathname.slice(CONSOLE.length) : pathname;
}

function toStrings(search: unknown): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries((search ?? {}) as Record<string, unknown>)) {
    out[k] = typeof v === 'string' ? v : JSON.stringify(v);
  }
  return out;
}

// SDK 的路由原语在 TanStack Router 上的实现。插件只看到 SDK 的接口。
const adapter: RouterAdapter = {
  Link: ({ to, search, replace, children, 'aria-label': ariaLabel }: LinkProps) => (
    <TanLink to={to as never} search={(search ?? {}) as never} replace={replace} aria-label={ariaLabel}>
      {children}
    </TanLink>
  ),
  useNavigate: (): NavigateFn => {
    const navigate = useTanNavigate();
    return (to, options) => {
      void navigate({ to: to as never, search: (options?.search ?? {}) as never, replace: options?.replace });
    };
  },
  usePathname: () => stripBase(useLocation().pathname),
  useSearch: () => toStrings(useLocation().search),
};

export function HostRouterAdapter({ children }: { children?: ReactNode }) {
  return (
    <RouterAdapterProvider adapter={adapter}>
      <NotFoundProvider element={<NotFoundPage />}>{children}</NotFoundProvider>
    </RouterAdapterProvider>
  );
}

class PluginErrorBoundary extends Component<{ name: string; children?: ReactNode }, { error: Error | null }> {
  override state = { error: null as Error | null };
  static getDerivedStateFromError(error: Error) {
    return { error };
  }
  override render() {
    if (this.state.error !== null) {
      return (
        <Page title={this.props.name}>
          <Notice tone="danger" title="插件暂不可用">
            {this.state.error.message}
          </Notice>
        </Page>
      );
    }
    return this.props.children;
  }
}

export { PluginErrorBoundary };

/** "/widgets/*" → "/widgets" */
function routeBase(path: string): string {
  return path.replace(/\/\*$/, '');
}

function pluginRouteComponent(plugin: LoadedPlugin, c: RouteContribution): () => ReactNode {
  const Lazy = lazy(c.component) as ComponentType<RouteComponentProps>;
  const base = routeBase(c.path);
  return function PluginRoute() {
    const { scope } = useScope();
    const params = useMemo(() => ({}), []);
    return (
      <PluginRouteBaseProvider base={base}>
        <PluginErrorBoundary name={plugin.name}>
          <Suspense fallback={<Spinner label="loading plugin" />}>
            <Lazy scope={scope} params={params} />
          </Suspense>
        </PluginErrorBoundary>
      </PluginRouteBaseProvider>
    );
  };
}

export interface CreateHostRouterOptions {
  plugins: readonly LoadedPlugin[];
  history?: RouterHistory;
}

export function createHostRouter({ plugins, history }: CreateHostRouterOptions) {
  const rootRoute = createRootRoute({
    component: () => (
      <Layout>
        <Outlet />
      </Layout>
    ),
    notFoundComponent: NotFoundPage,
  });

  const builtin: AnyRoute[] = [
    createRoute({ getParentRoute: () => rootRoute, path: '/', component: HomePage }),
    createRoute({ getParentRoute: () => rootRoute, path: '/overview', component: OverviewPage }),
    createRoute({ getParentRoute: () => rootRoute, path: '/gadgets', component: GadgetListPage }),
    createRoute({ getParentRoute: () => rootRoute, path: '/gadgets/new', component: GadgetCreatePage }),
    createRoute({ getParentRoute: () => rootRoute, path: '/gadgets/$name', component: GadgetDetailPage }),
    ...labRoutes(rootRoute),
  ];

  const pluginRoutes: AnyRoute[] = [];
  for (const plugin of plugins) {
    for (const c of plugin.contributions) {
      if (c.type !== 'route') continue;
      const component = pluginRouteComponent(plugin, c);
      const base = routeBase(c.path);
      // 通配路由 "/widgets/$" 也匹配 "/widgets" 本身（另挂一条 "/widgets" 时 TanStack Router 在开发模式下警告重复）。
      pluginRoutes.push(createRoute({ getParentRoute: () => rootRoute, path: `${base}/$`, component }));
    }
  }

  const routeTree = rootRoute.addChildren([...builtin, ...pluginRoutes]);
  return createRouter({ routeTree, history, basepath: CONSOLE, defaultPreload: false });
}
