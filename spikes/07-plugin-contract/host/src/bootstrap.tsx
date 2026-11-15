import './styles.css';

import {
  createExtensionRegistry,
  createI18n,
  ExtensionRegistryProvider,
  I18nProvider,
  platformScope,
  ScopeProvider,
  sdkInstanceId,
  type Contribution,
} from '@matrspace/sdk';
import { uiInstanceId } from '@matrspace/ui';
import { RouterProvider } from '@tanstack/react-router';
import * as React from 'react';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';

import { builtinNav, shellMessages } from './builtin';
import { loadEnabledPlugins, mergeMessages } from './plugins/loader';
import { createHostRouter, HostRouterAdapter } from './router';

async function main() {
  const { plugins, failures } = await loadEnabledPlugins();
  const registry = createExtensionRegistry();
  for (const item of builtinNav) registry.register(item);
  const messages: Record<string, Record<string, string>> = structuredClone(shellMessages);
  const rejectedMessageKeys: string[] = [];
  for (const p of plugins) {
    for (const c of p.contributions) registry.register(c as Contribution);
    rejectedMessageKeys.push(...mergeMessages(messages, p));
  }
  const i18n = createI18n({ locale: 'zh-CN', messages });
  const router = createHostRouter({ plugins });

  // 端到端用例用它做站内跳转（不重新加载页面，已加载的插件样式保留在文档里）。
  (window as unknown as { __SPIKE_ROUTER__: unknown }).__SPIKE_ROUTER__ = router;

  window.__SPIKE_HOST__ = {
    react: React,
    sdkInstanceId,
    uiInstanceId,
    plugins: plugins.map((p) => p.name),
    failures,
    rejectedMessageKeys,
    tailwind: process.env.SPIKE_HOST_TW ?? '',
    ready: false,
  };

  const container = document.getElementById('root');
  if (container === null) throw new Error('#root missing');
  createRoot(container).render(
    <StrictMode>
      <ScopeProvider value={{ scope: platformScope }}>
        <ExtensionRegistryProvider registry={registry}>
          <I18nProvider i18n={i18n}>
            <HostRouterAdapter>
              <RouterProvider router={router} />
            </HostRouterAdapter>
          </I18nProvider>
        </ExtensionRegistryProvider>
      </ScopeProvider>
    </StrictMode>,
  );
  window.__SPIKE_HOST__.ready = true;
}

void main();
