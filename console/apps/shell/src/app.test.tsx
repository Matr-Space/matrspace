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

import { ApiError, type ApiClient } from '@matrspace/sdk';
import { fireEvent, render, screen } from '@testing-library/react';
import { createMemoryHistory } from '@tanstack/react-router';
import { describe, expect, it } from 'vitest';

import { createMockApiClient } from './api/mock-client';
import { App } from './app';

/** 渲染外壳；路径相对于控制台的前缀 /console。测试一律用模拟客户端，不发网络请求。 */
function renderAt(path: string, client: ApiClient = createMockApiClient()) {
  return render(
    <App history={createMemoryHistory({ initialEntries: [`/console${path}`] })} initialLocale="zh-CN" client={client} />,
  );
}

describe('外壳', () => {
  it('首页渲染标题与内置导航', async () => {
    renderAt('/');
    expect(await screen.findByRole('heading', { level: 1, name: '欢迎使用 MatrSpace' })).toBeTruthy();
    const nav = screen.getByRole('navigation', { name: '主导航' });
    expect(nav.textContent).toContain('首页');
    expect(nav.textContent).toContain('集群');
  });

  it('导航链接都在 /console 之下，不落进网关的 /clusters', async () => {
    renderAt('/');
    await screen.findByRole('heading', { level: 1, name: '欢迎使用 MatrSpace' });
    const links = screen.getAllByRole('link').map((a) => a.getAttribute('href'));
    expect(links).toContain('/console/clusters');
    for (const href of links) {
      expect(href?.startsWith('/console')).toBe(true);
    }
  });

  it('集群列表显示 API 客户端返回的集群', async () => {
    renderAt('/clusters');
    expect(await screen.findByRole('heading', { level: 1, name: '集群' })).toBeTruthy();
    expect(await screen.findByText('member-a')).toBeTruthy();
    const [header, hub, member] = screen.getAllByRole('row').map((row) => row.textContent);
    expect(header).toContain('agent 连接');
    expect(hub).toContain('已连接');
    expect(member).toContain('未知');
  });

  it('集群列表为空时显示空状态', async () => {
    renderAt('/clusters', createMockApiClient({ clusters: [] }));
    expect(await screen.findByText('暂无集群')).toBeTruthy();
  });

  it('API 出错时显示错误，不重试 501', async () => {
    const notImplemented = () => Promise.reject(new ApiError(501, 'NotImplemented', 'not implemented'));
    const failing: ApiClient = { apis: { list: notImplemented }, pods: { list: notImplemented } };
    renderAt('/clusters', failing);
    expect((await screen.findByRole('alert')).textContent).toContain('not implemented');
  });

  it('未知路径显示宿主的“页面不存在”', async () => {
    renderAt('/no-such-page');
    expect(await screen.findByRole('heading', { level: 1, name: '页面不存在' })).toBeTruthy();
  });

  it('切换到英文', async () => {
    renderAt('/');
    await screen.findByRole('heading', { level: 1, name: '欢迎使用 MatrSpace' });
    fireEvent.click(screen.getByRole('button', { name: 'English' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'Welcome to MatrSpace' })).toBeTruthy();
    expect(document.documentElement.lang).toBe('en');
  });
});
