// 反例插件的页面：导入一份全局 CSS 与一份带后代选择器的 CSS Modules（RFC 0003 §9.7 第一条路不允许）。
import { Button, Card, Page, Text } from '@matrspace/ui';

import './global.css';
import styles from './styles.module.css';

export default function GlobalCssPage() {
  return (
    <Page title="Global CSS">
      <div className={styles.wrap} data-testid="px-globalcss">
        <Card title="Card">
          <Text>Plugin with global styles</Text>
          <Button>Action</Button>
        </Card>
      </div>
    </Page>
  );
}
