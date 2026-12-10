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
  type ExtensionRegistry,
  type HttpClient,
  type Locale,
  type ScopeContextValue,
} from '@matrspace/sdk';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { RouterProvider, type RouterHistory } from '@tanstack/react-router';
import { useState } from 'react';

import { createMockGateway } from './api/mock-gateway';
import { createShellRegistry } from './builtin';
import { LocaleProvider } from './i18n/locale';
import { createShellRouter } from './router';
import { redirectToLogin } from './session/login';
import { SessionGate } from './session/session';

export interface AppProps {
  /** 以下参数只供测试替换；默认值即外壳的正式配置。 */
  http?: HttpClient;
  registry?: ExtensionRegistry;
  history?: RouterHistory;
  initialLocale?: Locale;
  /** 登出成功后的跳转；默认整页跳到 /login。 */
  onLoggedOut?: () => void;
}

/** 收到 401：整页跳到网关的登录页，带回当前页面（契约：/login?then=/console/...）。 */
function onUnauthorized() {
  redirectToLogin();
}

/**
 * 默认的网关客户端：同源（总体设计 4.8），带会话 cookie 与 CSRF 头，任何请求 401 都跳登录页。
 * 构建时设 PUBLIC_MATR_MOCK_API=true 才改用内存里的模拟网关（只用于没有网关时看页面，例如 Playwright 的
 * 冒烟用例与本机预览）；模拟网关同样经 createHttpClient，页面走的代码路径与真实网关一致。
 */
function defaultHttpClient(): HttpClient {
  if (import.meta.env.PUBLIC_MATR_MOCK_API === 'true') {
    return createHttpClient({
      fetch: createMockGateway({ latency: 150 }).fetch,
      csrfToken: () => 'mock-csrf-token',
      onUnauthorized,
    });
  }
  return createHttpClient({ onUnauthorized });
}

/** 网关的 502、503、504 与网络错误可以重试；其余错误（含 401、403、404、409、501）重试也不会变。 */
const RETRYABLE_STATUS = new Set([502, 503, 504]);
const MAX_RETRIES = 3;

function shouldRetry(failureCount: number, error: unknown): boolean {
  if (failureCount >= MAX_RETRIES) {
    return false;
  }
  return !(error instanceof ApiError) || RETRYABLE_STATUS.has(error.status);
}

/**
 * 外壳的根组件：依次提供请求缓存、API 客户端、作用域、扩展点登记表、i18n 与登录态，最后挂上路由。
 * 作用域在布局里按路由重新提供（layout/root-layout.tsx），这里的平台作用域只是外层的缺省值。
 */
export function App({ http, registry, history, initialLocale, onLoggedOut }: AppProps) {
  const [queryClient] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: shouldRetry } } }));
  const [httpClient] = useState(() => http ?? defaultHttpClient());
  const [apiClient] = useState(() => createApiClient(httpClient));
  const [extensionRegistry] = useState(() => registry ?? createShellRegistry());
  const [router] = useState(() => createShellRouter({ history }));
  const [scope] = useState<ScopeContextValue>(() => ({ scope: platformScope }));

  return (
    <QueryClientProvider client={queryClient}>
      <ApiClientProvider client={apiClient}>
        <ScopeProvider value={scope}>
          <ExtensionRegistryProvider registry={extensionRegistry}>
            <LocaleProvider initialLocale={initialLocale}>
              <SessionGate http={httpClient} onLoggedOut={onLoggedOut}>
                <RouterProvider router={router} />
              </SessionGate>
            </LocaleProvider>
          </ExtensionRegistryProvider>
        </ScopeProvider>
      </ApiClientProvider>
    </QueryClientProvider>
  );
}
