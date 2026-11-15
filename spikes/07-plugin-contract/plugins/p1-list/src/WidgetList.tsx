import { Link, useNavigate, usePluginRouteBase, useSearch } from '@matrspace/sdk';
import { Badge, Button, Card, Field, Page, Stack, Table, Text, TextInput, type Tone } from '@matrspace/ui';

import { widgets, type Widget } from './data';
import styles from './styles.module.css';

const tone: Record<Widget['status'], Tone> = { Ready: 'success', Progressing: 'warning', Failed: 'danger' };

export function WidgetList() {
  const base = usePluginRouteBase();
  const search = useSearch();
  const navigate = useNavigate();
  const q = search.q ?? '';
  const rows = widgets.filter((w) => w.name.includes(q));
  const ready = widgets.filter((w) => w.status === 'Ready').length;

  return (
    <Page
      title="Widgets"
      description="参照插件 1：列表加详情页（第一条样式路，CSS Modules）"
      actions={<Button variant="primary">New widget</Button>}
    >
      <Stack gap={4}>
        <div className={styles.card} data-testid="p1-list-summary">
          <div className={styles.metric}>
            <Text size="sm" tone="muted">
              Total
            </Text>
            <span className={styles.metricValue}>{widgets.length}</span>
          </div>
          <div className={styles.metric}>
            <Text size="sm" tone="muted">
              Ready
            </Text>
            <span className={styles.metricValue}>{ready}</span>
          </div>
          <div className={styles.metric}>
            <Text size="sm" tone="muted">
              Replicas
            </Text>
            <span className={styles.metricValue}>{widgets.reduce((n, w) => n + w.replicas, 0)}</span>
          </div>
        </div>
        <Card title="All widgets" flush>
          <div style={{ padding: 'var(--matr-space-4)' }}>
            <Field label="Filter by name">
              <TextInput
                name="q"
                value={q}
                placeholder="name"
                onChange={(value) => {
                  navigate(base, { search: value === '' ? {} : { q: value }, replace: true });
                }}
              />
            </Field>
          </div>
          <Table
            aria-label="widgets"
            rows={rows}
            getRowKey={(w) => w.name}
            empty="No widgets"
            columns={[
              {
                id: 'name',
                header: 'Name',
                cell: (w) => (
                  <Link to={`${base}/${w.name}`}>
                    <Text weight="medium">{w.name}</Text>
                  </Link>
                ),
              },
              { id: 'ns', header: 'Namespace', cell: (w) => w.namespace },
              {
                id: 'status',
                header: 'Status',
                cell: (w) => (
                  <span>
                    <span className={styles.dot} data-status={w.status} />
                    <Badge tone={tone[w.status]}>{w.status}</Badge>
                  </span>
                ),
              },
              { id: 'replicas', header: 'Replicas', align: 'end', cell: (w) => w.replicas },
              { id: 'image', header: 'Image', cell: (w) => <span className={styles.image}>{w.image}</span> },
            ]}
          />
        </Card>
      </Stack>
    </Page>
  );
}
