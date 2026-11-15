// 单例核对用的探针：插件模块加载时把自己拿到的 React、SDK、ui 实例登记到 window 上，由端到端用例与宿主的比较。
import { sdkInstanceId } from '@matrspace/sdk';
import { uiInstanceId } from '@matrspace/ui';
import * as React from 'react';

declare global {
  interface Window {
    __SPIKE_PLUGINS__?: Record<string, { react: unknown; sdkInstanceId: string; uiInstanceId: string }>;
  }
}

export function probe(name: string): void {
  window.__SPIKE_PLUGINS__ ??= {};
  window.__SPIKE_PLUGINS__[name] = { react: React, sdkInstanceId, uiInstanceId };
}
