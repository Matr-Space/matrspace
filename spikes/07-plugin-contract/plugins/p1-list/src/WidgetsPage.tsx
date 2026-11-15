// route 扩展点：/widgets/* 之下的子路由由 SDK 的 PluginRoutes 匹配（RFC 0003 §9.6）。
// 详情页按需加载（React.lazy），用来核对懒加载分块从 /plugins/<名>/<digest>/ 取到（§9.5）。
import { PluginRoutes } from '@matrspace/sdk';
import { Spinner } from '@matrspace/ui';
import { lazy, Suspense } from 'react';

import { probe } from './probe';
import { WidgetList } from './WidgetList';

probe('p1-list');

const WidgetDetail = lazy(() => import('./WidgetDetail'));

export default function WidgetsPage() {
  return (
    <PluginRoutes
      routes={[
        { path: '/', element: <WidgetList /> },
        {
          path: '/:name',
          element: (
            <Suspense fallback={<Spinner label="loading" />}>
              <WidgetDetail />
            </Suspense>
          ),
        },
      ]}
    />
  );
}
