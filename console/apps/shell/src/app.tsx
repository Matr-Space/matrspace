/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

import {
  ApiClientProvider,
  ApiError,
  createApiClient,
  createHttpClient,
  ExtensionRegistryProvider,
  platformScope,
  ScopeProvider,
  type ApiClient,
  type ExtensionRegistry,
  type Locale,
  type ScopeContextValue,
} from '@matrspace/sdk';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { RouterProvider, type RouterHistory } from '@tanstack/react-router';
import { useState } from 'react';

import { createMockApiClient } from './api/mock-client';
import { createShellRegistry } from './builtin';
import { LocaleProvider } from './i18n/locale';
import { createShellRouter } from './router';

export interface AppProps {
  /** 以下参数只供测试替换；默认值即外壳的正式配置。 */
  client?: ApiClient;
  registry?: ExtensionRegistry;
  history?: RouterHistory;
  initialLocale?: Locale;
}

/**
 * 默认的 API 客户端：经同源的网关（总体设计 4.8）。构建时设 PUBLIC_MATR_MOCK_API=true 才改用不发请求的
 * 模拟客户端（只用于没有网关时看页面，例如 Playwright 的冒烟用例）。
 */
function defaultApiClient(): ApiClient {
  if (import.meta.env.PUBLIC_MATR_MOCK_API === 'true') {
    return createMockApiClient();
  }
  return createApiClient(
    createHttpClient({
      // TODO(RFC 0001 §6.2、§6.10)：登录在认证源上完成，带回原页面的地址；这里先整页跳到 /login。
      onUnauthorized: () => {
        window.location.assign('/login');
      },
    }),
  );
}

/** 网关的 502、503、504 与网络错误可以重试；其余错误（含 401、403、404、501）重试也不会变。 */
const RETRYABLE_STATUS = new Set([502, 503, 504]);
const MAX_RETRIES = 3;

function shouldRetry(failureCount: number, error: unknown): boolean {
  if (failureCount >= MAX_RETRIES) {
    return false;
  }
  return !(error instanceof ApiError) || RETRYABLE_STATUS.has(error.status);
}

/**
 * 外壳的根组件：依次提供请求缓存、API 客户端、作用域、扩展点登记表与 i18n，最后挂上路由。
 * TODO(RFC 0001 §6)：认证与会话（浏览器只持有会话 cookie，总体设计 4.8）。
 * TODO(总体设计 4.8)：作用域上下文随路由切换；当前固定为平台作用域。
 */
export function App({ client, registry, history, initialLocale }: AppProps) {
  const [queryClient] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: shouldRetry } } }));
  const [apiClient] = useState(() => client ?? defaultApiClient());
  const [extensionRegistry] = useState(() => registry ?? createShellRegistry());
  const [router] = useState(() => createShellRouter({ history }));
  const [scope] = useState<ScopeContextValue>(() => ({ scope: platformScope }));

  return (
    <QueryClientProvider client={queryClient}>
      <ApiClientProvider client={apiClient}>
        <ScopeProvider value={scope}>
          <ExtensionRegistryProvider registry={extensionRegistry}>
            <LocaleProvider initialLocale={initialLocale}>
              <RouterProvider router={router} />
            </LocaleProvider>
          </ExtensionRegistryProvider>
        </ScopeProvider>
      </ApiClientProvider>
    </QueryClientProvider>
  );
}
