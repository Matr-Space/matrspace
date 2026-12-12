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

import { createHttpClient } from '@matrspace/sdk';
import { render, screen } from '@testing-library/react';
import { createMemoryHistory } from '@tanstack/react-router';
import { vi } from 'vitest';

import { createMockGateway, type MockGateway } from '../src/api/mock-gateway';
import { App } from '../src/app';

/**
 * 渲染外壳；路径相对于控制台的前缀 /console。测试一律经模拟网关（内存里的 fetch），不发网络请求，
 * 但走真实的 HTTP 客户端（CSRF 头、Status 解析、401 回调）。
 */
export function renderAt(path: string, gateway: MockGateway = createMockGateway()) {
  const onUnauthorized = vi.fn();
  const onLoggedOut = vi.fn();
  const http = createHttpClient({ fetch: gateway.fetch, csrfToken: () => 'test-csrf', onUnauthorized });
  const utils = render(
    <App
      http={http}
      history={createMemoryHistory({ initialEntries: [`/console${path}`] })}
      initialLocale="zh-CN"
      onLoggedOut={onLoggedOut}
    />,
  );
  return { ...utils, gateway, onUnauthorized, onLoggedOut };
}

/** 一级标题（页面标题）。 */
export const heading = (name: string) => screen.findByRole('heading', { level: 1, name }, { timeout: 3000 });

/** 是不是访问检查（SelfSubjectAccessReview）。 */
export const isAccessReview = (r: { url: string }) => r.url.endsWith('/selfsubjectaccessreviews');

/** 收到的写请求（不含访问检查）。 */
export function writes(gateway: MockGateway) {
  return gateway.requests.filter((r) => r.method !== 'GET' && !isAccessReview(r));
}

/** 收到的访问检查。 */
export function accessReviews(gateway: MockGateway) {
  return gateway.requests.filter(isAccessReview);
}
