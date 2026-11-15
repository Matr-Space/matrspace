// 单例核对用的探针：插件模块加载时把自己拿到的 React、SDK、ui 实例登记到 window 上，由端到端用例与宿主的比较。
// 只按名字导入 useState（不用 import * as React），与普通插件的写法相同，不让探针本身把 react 的全部导出留在产物里。
import { sdkInstanceId } from '@matrspace/sdk';
import { uiInstanceId } from '@matrspace/ui';
import { useState } from 'react';

declare global {
  interface Window {
    __SPIKE_PLUGINS__?: Record<string, { react: { useState: unknown }; sdkInstanceId: string; uiInstanceId: string }>;
  }
}

export function probe(name: string): void {
  window.__SPIKE_PLUGINS__ ??= {};
  window.__SPIKE_PLUGINS__[name] = { react: { useState }, sdkInstanceId, uiInstanceId };
}
