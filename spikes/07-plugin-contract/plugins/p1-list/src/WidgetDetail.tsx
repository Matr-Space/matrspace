import { Link, useParams, usePluginRouteBase } from '@matrspace/sdk';
import { Badge, Card, DescriptionList, Notice, Page, Stack, Table, Tabs, YamlEditor } from '@matrspace/ui';

import { widgets } from './data';
import styles from './styles.module.css';

export default function WidgetDetail() {
  const { name } = useParams();
  const base = usePluginRouteBase();
  const w = widgets.find((x) => x.name === name);
  if (w === undefined) {
    return (
      <Page title="Not found">
        <Notice tone="warning">Widget {name} does not exist.</Notice>
      </Page>
    );
  }
  const yaml = `apiVersion: demo.example.io/v1\nkind: Widget\nmetadata:\n  name: ${w.name}\n  namespace: ${w.namespace}\nspec:\n  replicas: ${w.replicas}\n  image: ${w.image}\n`;
  return (
    <Page
      title={<span data-testid="p1-detail-title">{w.name}</span>}
      description={
        <Link to={base}>
          <span>← Widgets</span>
        </Link>
      }
      actions={<Badge tone={w.status === 'Ready' ? 'success' : w.status === 'Failed' ? 'danger' : 'warning'}>{w.status}</Badge>}
    >
      <Tabs
        aria-label="widget"
        items={[
          {
            value: 'overview',
            label: 'Overview',
            content: (
              <Stack gap={4}>
                <div className={styles.card}>
                  <div className={styles.metric}>
                    <span className={styles.metricValue}>{w.replicas}</span>
                  </div>
                </div>
                <Card title="Details">
                  <DescriptionList
                    items={[
                      { term: 'Namespace', description: w.namespace },
                      { term: 'Image', description: <span className={styles.image}>{w.image}</span> },
                      { term: 'Created', description: w.created },
                      { term: 'Replicas', description: w.replicas },
                    ]}
                  />
                </Card>
              </Stack>
            ),
          },
          {
            value: 'events',
            label: 'Events',
            content: (
              <Card flush>
                <Table
                  rows={[{ id: '1', reason: 'Scaled', message: `Scaled to ${w.replicas}` }]}
                  getRowKey={(e) => e.id}
                  columns={[
                    { id: 'reason', header: 'Reason', cell: (e) => e.reason },
                    { id: 'message', header: 'Message', cell: (e) => e.message },
                  ]}
                />
              </Card>
            ),
          },
          { value: 'yaml', label: 'YAML', content: <YamlEditor value={yaml} height={240} aria-label="yaml" /> },
        ]}
      />
    </Page>
  );
}
