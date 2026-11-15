// 宿主页面 2：资源详情。内置页签加插件的 resourceTab 登记项（按需加载，RFC 0003 §9.4）。
import { useContributions, useI18n, useScope, type KubeObject, type ResourceTabContribution, type ResourceTabProps } from '@matrspace/sdk';
import { Badge, Button, Card, DescriptionList, Notice, Page, Spinner, Stack, Tabs, YamlEditor } from '@matrspace/ui';
import { useParams } from '@tanstack/react-router';
import { lazy, Suspense, type ComponentType } from 'react';

import { gadgets } from '../data';
import { PluginErrorBoundary } from '../router';
import { NotFoundPage } from './not-found';

const lazyCache = new WeakMap<ResourceTabContribution, ComponentType<ResourceTabProps>>();
function lazyTab(c: ResourceTabContribution) {
  let C = lazyCache.get(c);
  if (C === undefined) {
    C = lazy(c.component);
    lazyCache.set(c, C);
  }
  return C;
}

export function GadgetDetailPage() {
  const { name } = useParams({ strict: false }) as { name: string };
  const { scope } = useScope();
  const { t } = useI18n();
  const tabs = useContributions('resourceTab').filter((c) => c.target.group === 'demo.example.io' && c.target.kind === 'Gadget');
  const g = gadgets.find((x) => x.name === name);
  if (g === undefined) return <NotFoundPage />;
  const object: KubeObject = {
    apiVersion: 'demo.example.io/v1',
    kind: 'Gadget',
    metadata: { name: g.name, namespace: g.namespace },
  };
  const yaml = `apiVersion: demo.example.io/v1\nkind: Gadget\nmetadata:\n  name: ${g.name}\n  namespace: ${g.namespace}\nspec:\n  size: ${g.size}\n  replicas: 2\n`;
  return (
    <Page
      title={g.name}
      description={`demo.example.io/v1 · ${g.namespace}`}
      actions={
        <>
          <Badge tone={g.phase === 'Running' ? 'success' : g.phase === 'Failed' ? 'danger' : 'warning'}>{g.phase}</Badge>
          <Button>编辑</Button>
          <Button variant="danger">删除</Button>
        </>
      }
    >
      <Tabs
        aria-label="gadget"
        items={[
          {
            value: 'overview',
            label: '概要',
            content: (
              <Stack gap={4}>
                <Card title="基本信息">
                  <DescriptionList
                    items={[
                      { term: '名称', description: g.name },
                      { term: '命名空间', description: g.namespace },
                      { term: '规格', description: g.size },
                      { term: '归属', description: g.owner },
                      { term: '创建时间', description: g.created },
                      { term: '状态', description: g.phase },
                    ]}
                  />
                </Card>
                <Notice tone="info" title="说明">
                  详情页的页签可由插件的 resourceTab 扩展。
                </Notice>
              </Stack>
            ),
          },
          { value: 'yaml', label: 'YAML', content: <YamlEditor value={yaml} height={280} aria-label="yaml" /> },
          ...tabs.map((c) => {
            const C = lazyTab(c);
            return {
              value: c.id,
              label: t(c.title),
              content: (
                <PluginErrorBoundary name={c.id}>
                  <Suspense fallback={<Spinner label="loading" />}>
                    <C object={object} cluster="hub" scope={scope} />
                  </Suspense>
                </PluginErrorBoundary>
              ),
            };
          }),
        ]}
      />
    </Page>
  );
}
