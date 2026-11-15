// resourceTab 扩展点：宿主的资源详情页上的一个页签（RFC 0003 §9.4）。
import type { ResourceTabProps } from '@matrspace/sdk';
import { Card, Text } from '@matrspace/ui';

import { probe } from './probe';
import styles from './styles.module.css';

probe('p1-list');

export default function GadgetTab({ object }: ResourceTabProps) {
  return (
    <Card title="Related widgets">
      <div className={styles.card}>
        <div className={styles.metric}>
          <Text size="sm" tone="muted">
            {object.metadata.name}
          </Text>
          <span className={styles.metricValue}>2</span>
        </div>
      </div>
    </Card>
  );
}
