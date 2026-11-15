// CSP 实验页：每页单独一个按需加载的分块，互不影响。网关对全部响应下发同一份 CSP（script-src 'self'，不含 unsafe-eval）。
import { Spinner } from '@matrspace/ui';
import { createRoute, type AnyRoute } from '@tanstack/react-router';
import { lazy, Suspense, type ComponentType } from 'react';

const pages: Record<string, () => Promise<{ default: ComponentType }>> = {
  'rjsf-ajv8': () => import('./rjsf-ajv8'),
  'schema-form': () => import('./schema-form'),
  monaco: () => import('./monaco'),
  xterm: () => import('./xterm'),
  perses: () => import('./perses'),
  singletons: () => import('./singletons'),
};

export function labRoutes(root: AnyRoute): AnyRoute[] {
  return Object.entries(pages).map(([name, load]) => {
    const C = lazy(load);
    return createRoute({
      getParentRoute: () => root,
      path: `/lab/${name}`,
      component: () => (
        <Suspense fallback={<Spinner label="loading" />}>
          <C />
        </Suspense>
      ),
    });
  });
}
