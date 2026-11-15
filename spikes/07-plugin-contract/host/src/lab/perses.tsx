// Perses 看板组件作为宿主内部依赖（RFC 0003 §10.4）。数据源由平台注入，查询经同源的模拟 Prometheus 接口。
import { Page, Spinner, Stack } from '@matrspace/ui';
import { lazy, Suspense } from 'react';

const PersesDashboardView = lazy(() => import('spike-perses-embed').then((m) => ({ default: m.PersesDashboardView })));

export default function PersesLab() {
  return (
    <Page title="Perses 看板">
      <Stack gap={4}>
        <Suspense fallback={<Spinner label="loading perses" />}>
          <div data-testid="perses-root">
            <PersesDashboardView prometheusUrl="/spike/prom" />
          </div>
        </Suspense>
      </Stack>
    </Page>
  );
}
