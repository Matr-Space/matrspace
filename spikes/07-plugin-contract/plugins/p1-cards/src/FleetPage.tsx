// 参照插件 3：概览卡片网格（第一条样式路）。
import { Badge, Card, Grid, Page, Stack, Text } from '@matrspace/ui';

import { Meter } from './Meter';
import { probe } from './probe';
import styles from './styles.module.css';

probe('p1-cards');

const regions = [
  { name: 'cn-north', nodes: 20, cpu: 41, mem: 58, status: 'ok' },
  { name: 'cn-east', nodes: 14, cpu: 72, mem: 66, status: 'warn' },
  { name: 'cn-south', nodes: 9, cpu: 91, mem: 88, status: 'bad' },
  { name: 'edge-1', nodes: 4, cpu: 12, mem: 20, status: 'ok' },
  { name: 'edge-2', nodes: 3, cpu: 33, mem: 45, status: 'ok' },
  { name: 'lab', nodes: 2, cpu: 5, mem: 9, status: 'ok' },
] as const;

export default function FleetPage() {
  return (
    <Page title="机群" description="参照插件 3：概览卡片网格（第一条样式路，CSS Modules）">
      <Grid columns={3} gap={4} aria-label="regions">
        {regions.map((r) => (
          <Card
            key={r.name}
            title={r.name}
            actions={<Badge tone={r.status === 'ok' ? 'success' : r.status === 'warn' ? 'warning' : 'danger'}>{r.status}</Badge>}
          >
            <div className={styles.card}>
              <span className={styles.big}>{r.nodes} 节点</span>
              <Stack gap={1}>
                <Text size="sm" tone="muted">
                  CPU {r.cpu}%
                </Text>
                <Meter value={r.cpu} />
              </Stack>
              <Stack gap={1}>
                <Text size="sm" tone="muted">
                  内存 {r.mem}%
                </Text>
                <Meter value={r.mem} />
              </Stack>
            </div>
          </Card>
        ))}
      </Grid>
    </Page>
  );
}
