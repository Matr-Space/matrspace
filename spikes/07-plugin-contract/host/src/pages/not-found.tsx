import { Notice, Page } from '@matrspace/ui';

export function NotFoundPage() {
  return (
    <Page title="页面不存在">
      <div data-testid="host-not-found">
        <Notice tone="warning">这个地址没有对应的页面。</Notice>
      </div>
    </Page>
  );
}
