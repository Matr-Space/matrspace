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
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { createMemoryHistory } from '@tanstack/react-router';
import { describe, expect, it, vi } from 'vitest';

import { viewerAuthorizer } from './api/mock-access';
import { createMockGateway, type MockGateway } from './api/mock-gateway';
import { App } from './app';

/**
 * 渲染外壳；路径相对于控制台的前缀 /console。测试一律经模拟网关（内存里的 fetch），不发网络请求，
 * 但走真实的 HTTP 客户端（CSRF 头、Status 解析、401 回调）。
 */
function renderAt(path: string, gateway: MockGateway = createMockGateway()) {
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

/** 取第一个元素；没有时让用例失败。 */
function first<T>(items: readonly T[]): T {
  const [item] = items;
  if (item === undefined) {
    throw new Error('expected at least one element');
  }
  return item;
}

const heading = (name: string) => screen.findByRole('heading', { level: 1, name }, { timeout: 3000 });

/** 收到的写请求（不含访问检查 SelfSubjectAccessReview）。 */
function writes(gateway: MockGateway) {
  return gateway.requests.filter((r) => r.method !== 'GET' && !r.url.endsWith('/selfsubjectaccessreviews'));
}

describe('登录态', () => {
  it('未登录时交给 401 回调（整页跳登录页），并显示正在跳转', async () => {
    const { onUnauthorized } = renderAt('/', createMockGateway({ unauthenticated: true }));
    expect(await screen.findByText('登录已失效，正在跳转到登录页…')).toBeTruthy();
    expect(onUnauthorized).toHaveBeenCalled();
  });

  it('顶栏显示用户名与全局角色；登出带 CSRF 头 POST /logout', async () => {
    const { gateway, onLoggedOut } = renderAt('/');
    await heading('概览');
    expect(screen.getByLabelText('全局角色').textContent).toBe('平台管理员');
    const trigger = screen.getByRole('button', { name: '用户菜单：管理员' });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false, pointerType: 'mouse' });
    fireEvent.click(await screen.findByRole('menuitem', { name: '登出' }));
    await waitFor(() => {
      expect(onLoggedOut).toHaveBeenCalledTimes(1);
    });
    expect(gateway.requests.some((r) => r.method === 'POST' && r.url === '/logout')).toBe(true);
  });
});

describe('布局与导航', () => {
  it('左侧导航有平台与集群 host 两段，工作负载分组', async () => {
    renderAt('/');
    await heading('概览');
    const nav = screen.getByRole('navigation', { name: '主导航' });
    for (const text of ['概览', '集群', '企业空间', '用户', '集群 host', '节点', '工作负载', 'Deployment', 'CronJob', 'Pod', '服务', 'ConfigMap', 'Secret', 'PVC', '事件']) {
      expect(nav.textContent).toContain(text);
    }
  });

  it('导航链接都在 /console 之下，不落进网关的 /clusters', async () => {
    renderAt('/');
    await heading('概览');
    const links = screen.getAllByRole('link').map((a) => a.getAttribute('href'));
    expect(links).toContain('/console/clusters');
    expect(links).toContain('/console/clusters/host/pods');
    for (const href of links) {
      expect(href?.startsWith('/console')).toBe(true);
    }
  });

  it('未知路径与未知资源显示宿主的“页面不存在”', async () => {
    renderAt('/no-such-page');
    expect(await heading('页面不存在')).toBeTruthy();
  });

  it('未知资源显示“页面不存在”', async () => {
    renderAt('/clusters/host/widgets');
    expect(await heading('页面不存在')).toBeTruthy();
  });

  it('切换到英文', async () => {
    renderAt('/');
    await heading('概览');
    fireEvent.click(screen.getByRole('button', { name: 'English' }));
    expect(await heading('Overview')).toBeTruthy();
    expect(document.documentElement.lang).toBe('en');
  });
});

describe('概览与集群', () => {
  it('概览显示 hub 集群状态与计数', async () => {
    const { gateway } = renderAt('/');
    await heading('概览');
    expect(await screen.findByText('v1.36.6')).toBeTruthy();
    expect(screen.getByText('1/1 就绪')).toBeTruthy();
    const namespaces = String(gateway.store.list('host', '', 'namespaces').length);
    const card = (await screen.findByRole('heading', { level: 2, name: '命名空间' })).closest('section');
    expect(card).not.toBeNull();
    await waitFor(() => {
      expect(card?.textContent).toContain(namespaces);
    });
  });

  it('计数遇到 403 显示“无权限”', async () => {
    const gateway = createMockGateway();
    const original = gateway.fetch;
    gateway.fetch = (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
      if (url.startsWith('/clusters/host/api/v1/pods')) {
        return Promise.resolve(
          new Response(JSON.stringify({ kind: 'Status', apiVersion: 'v1', reason: 'Forbidden', message: 'no', code: 403 }), {
            status: 403,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return original(input, init);
    };
    renderAt('/', gateway);
    const card = (await screen.findByRole('heading', { level: 2, name: 'Pod' })).closest('section');
    await waitFor(() => {
      expect(card?.textContent).toContain('无权限');
    });
  });

  it('集群列表显示 host 与类型', async () => {
    renderAt('/clusters');
    await heading('集群');
    const table = await screen.findByRole('table', { name: '集群' });
    const rows = within(table).getAllByRole('row').map((row) => row.textContent);
    expect(rows[0]).toContain('集群类型');
    expect(rows[1]).toContain('host');
    expect(rows[1]).toContain('hub');
    expect(rows[1]).toContain('1/1');
  });

  it('集群详情显示条件', async () => {
    renderAt('/clusters/host');
    await heading('host');
    expect(await screen.findByText('c-3f2a9d1e')).toBeTruthy();
    expect(screen.getByText('Probed')).toBeTruthy();
  });
});

describe('企业空间与项目', () => {
  it('创建企业空间后进入它的页面', async () => {
    const { gateway } = renderAt('/workspaces');
    await heading('企业空间');
    expect(await screen.findByText('商城')).toBeTruthy();
    fireEvent.click(first(screen.getAllByRole('button', { name: '创建企业空间' })));
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText(/名称/), { target: { value: 'Bad_Name' } });
    expect(within(dialog).getByText(/只能包含小写字母/)).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText(/名称/), { target: { value: 'finance' } });
    fireEvent.change(within(dialog).getByLabelText('显示名'), { target: { value: '财务' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '创建' }));
    expect(await heading('财务')).toBeTruthy();
    const created = gateway.store.get('hub', 'tenant.matrspace.com', 'workspaces', undefined, 'finance');
    expect(created?.metadata.name).toBe('finance');
    const post = gateway.requests.find((r) => r.method === 'POST');
    expect(post?.url).toBe('/apis/tenant.matrspace.com/v1alpha1/workspaces');
  });

  it('创建项目：环境默认在 host，命名空间留空', async () => {
    const { gateway } = renderAt('/workspaces/shop');
    await heading('商城');
    expect(await screen.findByText('storefront')).toBeTruthy();
    fireEvent.click(first(screen.getAllByRole('button', { name: '创建项目' })));
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText(/^名称/), { target: { value: 'checkout' } });
    expect(within(dialog).getByLabelText<HTMLInputElement>('命名空间').placeholder).toBe('shop-checkout-dev');
    fireEvent.click(within(dialog).getByRole('button', { name: '创建' }));
    expect(await heading('checkout')).toBeTruthy();
    const post = gateway.requests.find((r) => r.method === 'POST');
    expect(post?.url).toBe('/apis/tenant.matrspace.com/v1alpha1/namespaces/matr-ws-shop/projects');
    expect(post?.body).toMatchObject({ spec: { environments: [{ name: 'dev', cluster: 'host' }] } });
    // 模拟的控制器建好了环境命名空间。
    expect(await screen.findByText('shop-checkout-dev')).toBeTruthy();
  });

  it('项目详情的环境能跳到该命名空间的工作负载', async () => {
    renderAt('/workspaces/shop/projects/storefront');
    await heading('店面');
    const link = await screen.findByRole('link', { name: '工作负载' });
    expect(link.getAttribute('href')).toBe('/console/clusters/host/deployments?namespace=shop-storefront-dev');
  });
});

describe('用户', () => {
  it('列出用户并汇总全局角色', async () => {
    renderAt('/users');
    await heading('用户');
    const table = await screen.findByRole('table', { name: '用户' });
    await waitFor(() => {
      const alice = within(table).getByText('alice').closest('tr');
      expect(alice?.textContent).toContain('平台只读');
    });
    expect(within(table).getByText('bob').closest('tr')?.textContent).toContain('已停用');
  });
});

describe('资源浏览', () => {
  it('Pod 列表按命名空间筛选，显示状态、重启次数与节点', async () => {
    renderAt('/clusters/host/pods?namespace=shop-storefront-dev');
    await heading('Pod');
    const table = await screen.findByRole('table', { name: 'Pod' });
    const worker = within(table).getByText('worker-8c4b6d9f7-p5r2w').closest('tr');
    expect(worker?.textContent).toContain('CrashLoopBackOff');
    expect(worker?.textContent).toContain('14');
    expect(worker?.textContent).toContain('matr-node-1');
    expect(within(table).queryByText(/coredns/)).toBeNull();
    // 筛选到某个命名空间时不显示命名空间列。
    expect(within(table).queryByRole('columnheader', { name: '命名空间' })).toBeNull();
  });

  it('按名字搜索', async () => {
    renderAt('/clusters/host/deployments?q=web');
    const table = await screen.findByRole('table', { name: 'Deployment' });
    const names = within(table).getAllByRole('link').map((a) => a.textContent);
    expect(names).toContain('web');
    expect(names).not.toContain('coredns');
  });

  it('全集群读 Secret 得到 403：提示 hub 的系统命名空间只读', async () => {
    renderAt('/clusters/host/secrets');
    await heading('Secret');
    const alert = await screen.findByRole('note');
    expect(alert.textContent).toContain('没有权限');
    expect(alert.textContent).toContain('hub 的系统命名空间只读');
  });

  it('系统命名空间里的 Deployment：访问检查不允许，不显示扩缩、删除与编辑', async () => {
    const { gateway } = renderAt('/clusters/host/namespaces/kube-system/deployments/coredns');
    await heading('coredns');
    // 等三个访问检查都回来。
    await waitFor(() => {
      expect(gateway.requests.filter((r) => r.url.endsWith('/selfsubjectaccessreviews'))).toHaveLength(3);
    });
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: '删除' })).toBeNull();
    });
    expect(screen.queryByRole('button', { name: '扩缩' })).toBeNull();
    fireEvent.mouseDown(await screen.findByRole('tab', { name: 'YAML' }), { button: 0 });
    expect((await screen.findByRole('tabpanel')).textContent).toContain('kind: Deployment');
    expect(screen.queryByRole('button', { name: '编辑' })).toBeNull();
  });

  it('访问检查允许、服务端仍拒绝（impersonator 上限更窄）：按钮可见，403 在确认对话框里说明', async () => {
    renderAt('/clusters/host/namespaces/kube-system/deployments/coredns', createMockGateway({ review: () => true }));
    await heading('coredns');
    fireEvent.click(await screen.findByRole('button', { name: '删除' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '删除' }));
    await waitFor(() => {
      expect(within(dialog).getByRole('note').textContent).toContain('hub 的系统命名空间只读');
    });
  });

  it('扩缩 Deployment：PATCH /scale，merge patch', async () => {
    const { gateway } = renderAt('/clusters/host/namespaces/shop-storefront-dev/deployments/web');
    await heading('web');
    fireEvent.click(await screen.findByRole('button', { name: '扩缩' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('副本数'), { target: { value: '3' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '确定' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    const patch = gateway.requests.find((r) => r.method === 'PATCH');
    expect(patch?.url).toBe('/clusters/host/apis/apps/v1/namespaces/shop-storefront-dev/deployments/web/scale');
    expect(patch?.body).toEqual({ spec: { replicas: 3 } });
    const stored = gateway.store.get('host', 'apps', 'deployments', 'shop-storefront-dev', 'web') as { spec?: { replicas?: number } };
    expect(stored.spec?.replicas).toBe(3);
  });

  it('Secret 的值默认隐藏，点“显示”才解码', async () => {
    renderAt('/clusters/host/namespaces/shop-storefront-dev/secrets/db-credentials');
    await heading('db-credentials');
    expect(screen.queryByText('s3cr3t-密码')).toBeNull();
    fireEvent.click(await screen.findByRole('button', { name: '显示 password' }));
    expect(await screen.findByText('s3cr3t-密码')).toBeTruthy();
  });

  it('YAML 编辑：保存时冲突提示重新加载', async () => {
    const { gateway } = renderAt('/clusters/host/namespaces/shop-storefront-dev/configmaps/web-config');
    await heading('web-config');
    fireEvent.mouseDown(await screen.findByRole('tab', { name: 'YAML' }), { button: 0 });
    fireEvent.click(await screen.findByRole('button', { name: '编辑' }));
    const editor = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'YAML' });
    expect(editor.value).toContain('kind: ConfigMap');
    expect(editor.value).not.toContain('managedFields');
    // 别人先改了一次：resourceVersion 变了。
    const current = gateway.store.get('host', '', 'configmaps', 'shop-storefront-dev', 'web-config');
    if (current === undefined) {
      throw new Error('seed is missing web-config');
    }
    gateway.store.set('host', '', 'configmaps', current);
    fireEvent.change(editor, {
      target: { value: editor.value.replace('LOG_LEVEL: info', 'LOG_LEVEL: debug') },
    });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('对象已被修改')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '重新加载' }));
    await waitFor(() => {
      expect(screen.queryByText('对象已被修改')).toBeNull();
    });
    fireEvent.change(screen.getByRole('textbox', { name: 'YAML' }), {
      target: {
        value: screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'YAML' }).value.replace(
          'LOG_LEVEL: info',
          'LOG_LEVEL: debug',
        ),
      },
    });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(() => {
      const saved = gateway.store.get('host', '', 'configmaps', 'shop-storefront-dev', 'web-config') as { data?: Record<string, string> };
      expect(saved.data?.LOG_LEVEL).toBe('debug');
    });
  });

  it('Pod 日志：选容器读取最近的行', async () => {
    const { gateway } = renderAt('/clusters/host/namespaces/shop-storefront-dev/pods/redis-0');
    await heading('redis-0');
    fireEvent.mouseDown(await screen.findByRole('tab', { name: '日志' }), { button: 0 });
    fireEvent.change(await screen.findByLabelText('最近行数'), { target: { value: '5' } });
    fireEvent.change(screen.getByLabelText('容器'), { target: { value: 'exporter' } });
    await waitFor(() => {
      expect(screen.getByText('共 5 行')).toBeTruthy();
    });
    expect(screen.getByLabelText('日志内容').textContent).toContain('[exporter] redis-0');
    const log = gateway.requests.filter((r) => r.url.includes('/log')).at(-1);
    expect(log?.url).toBe('/clusters/host/api/v1/namespaces/shop-storefront-dev/pods/redis-0/log?container=exporter&tailLines=5');
  });

  it('从 YAML 创建：多文档逐个 POST 到对应的集合路径', async () => {
    const { gateway } = renderAt('/clusters/host/configmaps?namespace=shop-storefront-dev');
    await heading('ConfigMap');
    fireEvent.click(await screen.findByRole('button', { name: '从 YAML 创建' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('YAML'), {
      target: {
        value: [
          'apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\ndata:\n  k: v',
          'apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\nspec:\n  replicas: 1',
        ].join('\n---\n'),
      },
    });
    fireEvent.click(within(dialog).getByRole('button', { name: '创建' }));
    expect(await within(dialog).findByRole('button', { name: '完成' })).toBeTruthy();
    expect(writes(gateway).map((r) => r.url)).toEqual([
      '/clusters/host/api/v1/namespaces/shop-storefront-dev/configmaps',
      '/clusters/host/apis/apps/v1/namespaces/shop-storefront-dev/deployments',
    ]);
  });

  it('从 YAML 创建：未知 kind 不发请求，给出明确错误', async () => {
    const { gateway } = renderAt('/clusters/host/configmaps?namespace=shop-storefront-dev');
    await heading('ConfigMap');
    fireEvent.click(await screen.findByRole('button', { name: '从 YAML 创建' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('YAML'), {
      target: { value: 'apiVersion: example.com/v1\nkind: Gadget\nmetadata:\n  name: w' },
    });
    fireEvent.click(within(dialog).getByRole('button', { name: '创建' }));
    expect((await within(dialog).findByRole('alert')).textContent).toContain('不支持的类型 Gadget');
    expect(writes(gateway)).toEqual([]);
  });
});

describe('按权限显示操作与切换集群（W12）', () => {
  it('hub 上节点只读：不显示创建，说明只读；成员集群上平台管理员可以创建', async () => {
    renderAt('/clusters/host/nodes');
    await heading('节点');
    expect(await screen.findByText('你在这个集群里对这类资源只有只读权限。')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '从 YAML 创建' })).toBeNull();
    cleanup();
    renderAt('/clusters/member-1/nodes');
    await heading('节点');
    expect(await screen.findByRole('button', { name: '从 YAML 创建' })).toBeTruthy();
    expect(screen.queryByText('你在这个集群里对这类资源只有只读权限。')).toBeNull();
  });

  it('hub 的系统命名空间：提示没有创建权限，不显示创建', async () => {
    renderAt('/clusters/host/deployments?namespace=kube-system');
    await heading('Deployment');
    expect((await screen.findByText(/你在命名空间 kube-system 里没有创建Deployment的权限/)).textContent).toContain('项目环境');
    expect(screen.queryByRole('button', { name: '从 YAML 创建' })).toBeNull();
  });

  it('没选命名空间时不预检，创建按钮照常显示', async () => {
    const { gateway } = renderAt('/clusters/host/deployments');
    await heading('Deployment');
    expect(await screen.findByRole('button', { name: '从 YAML 创建' })).toBeTruthy();
    expect(gateway.requests.some((r) => r.url.endsWith('/selfsubjectaccessreviews'))).toBe(false);
  });

  it('只读用户在项目环境里也看不到扩缩、删除与编辑', async () => {
    const { gateway } = renderAt(
      '/clusters/host/namespaces/shop-storefront-dev/deployments/web',
      createMockGateway({ authorize: viewerAuthorizer }),
    );
    await heading('web');
    await waitFor(() => {
      expect(gateway.requests.filter((r) => r.url.endsWith('/selfsubjectaccessreviews')).length).toBeGreaterThanOrEqual(3);
    });
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: '扩缩' })).toBeNull();
    });
    expect(screen.queryByRole('button', { name: '删除' })).toBeNull();
  });

  it('在资源详情页切换集群：跳到新集群的同类资源列表，扩缩可用', async () => {
    const { gateway } = renderAt('/clusters/host/namespaces/shop-storefront-dev/deployments/web');
    await heading('web');
    await screen.findByRole('option', { name: 'member-1' });
    fireEvent.change(screen.getByLabelText('当前集群'), { target: { value: 'member-1' } });
    expect(await heading('Deployment')).toBeTruthy();
    const table = await screen.findByRole('table', { name: 'Deployment' });
    fireEvent.click(within(table).getByRole('link', { name: 'api' }));
    expect(await heading('api')).toBeTruthy();
    fireEvent.click(await screen.findByRole('button', { name: '扩缩' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('副本数'), { target: { value: '2' } });
    fireEvent.click(within(dialog).getByRole('button', { name: '确定' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(writes(gateway).at(-1)?.url).toBe('/clusters/member-1/apis/apps/v1/namespaces/payments/deployments/api/scale');
  });
});
