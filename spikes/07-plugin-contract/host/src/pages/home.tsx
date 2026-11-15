import { Card, Grid, Page, Text } from '@matrspace/ui';
import { Link } from '@tanstack/react-router';

export function HomePage() {
  return (
    <Page title="首页" description="验证 7 的宿主">
      <Grid columns={3}>
        <Card title="Gadget">
          <Link to="/gadgets">
            <Text tone="muted">资源列表</Text>
          </Link>
        </Card>
        <Card title="概览">
          <Link to="/overview">
            <Text tone="muted">概览卡片</Text>
          </Link>
        </Card>
        <Card title="实验页">
          <Text tone="muted">/lab/*</Text>
        </Card>
      </Grid>
    </Page>
  );
}
