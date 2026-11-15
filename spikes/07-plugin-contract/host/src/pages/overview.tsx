// 概览页：内置卡片加插件的 overviewCard 登记项（按需加载）。
import { useContributions, useScope, type OverviewCardContribution, type OverviewCardProps } from '@matrspace/sdk';
import { Card, Grid, Page, Spinner, Text } from '@matrspace/ui';
import { lazy, Suspense, type ComponentType } from 'react';

import { PluginErrorBoundary } from '../router';

const lazyCache = new WeakMap<OverviewCardContribution, ComponentType<OverviewCardProps>>();
function lazyCard(c: OverviewCardContribution) {
  let C = lazyCache.get(c);
  if (C === undefined) {
    C = lazy(c.component);
    lazyCache.set(c, C);
  }
  return C;
}

export function OverviewPage() {
  const cards = useContributions('overviewCard');
  const { scope } = useScope();
  return (
    <Page title="概览">
      <Grid columns={3}>
        <Card title="平台">
          <Text tone="muted">内置卡片</Text>
        </Card>
        {cards.map((c) => {
          const C = lazyCard(c);
          return (
            <PluginErrorBoundary key={c.id} name={c.id}>
              <Suspense fallback={<Spinner label="loading" />}>
                <C scope={scope} />
              </Suspense>
            </PluginErrorBoundary>
          );
        })}
      </Grid>
    </Page>
  );
}
