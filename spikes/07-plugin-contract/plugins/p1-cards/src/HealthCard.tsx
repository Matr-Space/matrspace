// overviewCard 扩展点：宿主概览页上的一张卡片。
import type { OverviewCardProps } from '@matrspace/sdk';
import { Card, Text } from '@matrspace/ui';

import { Meter } from './Meter';
import { probe } from './probe';
import styles from './styles.module.css';

probe('p1-cards');

export default function HealthCard(_props: OverviewCardProps) {
  return (
    <Card title="机群健康">
      <div className={styles.card} data-testid="p1-cards-health">
        <span className={styles.big}>92%</span>
        <Meter value={92} />
        <Text size="sm" tone="muted">
          46 / 50 节点就绪
        </Text>
      </div>
    </Card>
  );
}
