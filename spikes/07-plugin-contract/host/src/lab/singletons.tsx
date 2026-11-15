// 单例核对：宿主与已加载插件拿到的 React、SDK、ui 是否同一实例；以及 Module Federation 共享作用域里登记的版本。
import { Page } from '@matrspace/ui';

import { LabResult } from './result';

export default function SingletonsLab() {
  const host = window.__SPIKE_HOST__;
  const plugins = window.__SPIKE_PLUGINS__ ?? {};
  const report = Object.fromEntries(
    Object.entries(plugins).map(([name, p]) => [
      name,
      { sameReact: (p.react as { useState?: unknown }).useState === (host?.react as { useState?: unknown } | undefined)?.useState, sameSdk: p.sdkInstanceId === host?.sdkInstanceId, sameUi: p.uiInstanceId === host?.uiInstanceId },
    ]),
  );
  return (
    <Page title="单例核对">
      <LabResult value={report} />
    </Page>
  );
}
