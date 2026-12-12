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

import type { KubeObject } from '@matrspace/sdk';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import { heading, renderAt, writes } from '../../../test/render';
import { createMockGateway } from '../../api/mock-gateway';

const env = 'shop-storefront-dev';
type Workload = KubeObject & { spec: { paused?: boolean; template: { spec: { containers: { image: string }[] } } } };
const images = (o: KubeObject | undefined) => (o as Workload | undefined)?.spec.template.spec.containers.map((c) => c.image);

/** 打开某个页签（Radix 的页签按 mousedown 切换）。 */
async function openTab(name: string) {
  fireEvent.mouseDown(await screen.findByRole('tab', { name }), { button: 0 });
}

describe('容器组页签（W11）', () => {
  it('Deployment 按选择器列出 Pod；“日志”跳到 Pod 的日志页签并选中第一个容器', async () => {
    const { gateway } = renderAt(`/clusters/host/namespaces/${env}/deployments/web`);
    await heading('web');
    await openTab('容器组');
    const table = await screen.findByRole('table', { name: '容器组' });
    const rows = within(table).getAllByRole('row').slice(1);
    expect(rows.map((r) => within(r).getAllByRole('link')[0]?.textContent)).toEqual(['web-5f7d9c8b6-2xkzq', 'web-5f7d9c8b6-h8m4t']);
    expect(screen.getByText('app=web')).toBeTruthy();
    expect(gateway.requests.some((r) => r.url === `/clusters/host/api/v1/namespaces/${env}/pods?labelSelector=app%3Dweb`)).toBe(true);
    fireEvent.click(within(table).getByRole('link', { name: '查看 web-5f7d9c8b6-h8m4t 的日志' }));
    expect(await heading('web-5f7d9c8b6-h8m4t')).toBeTruthy();
    expect((await screen.findByRole('tab', { name: '日志' })).getAttribute('aria-selected')).toBe('true');
    await waitFor(() => {
      expect(screen.getByLabelText('日志内容').textContent).toContain('[web] web-5f7d9c8b6-h8m4t');
    });
    expect(gateway.requests.some((r) => r.url.includes('/pods/web-5f7d9c8b6-h8m4t/log?container=web'))).toBe(true);
  });

  it('深链接 ?tab=logs&container=exporter 直接打开该容器的日志', async () => {
    renderAt(`/clusters/host/namespaces/${env}/pods/redis-0?tab=logs&container=exporter`);
    await heading('redis-0');
    await waitFor(() => {
      expect(screen.getByLabelText('日志内容').textContent).toContain('[exporter] redis-0');
    });
    expect(screen.getByLabelText<HTMLSelectElement>('容器').value).toBe('exporter');
  });

  it('不认识或这类资源没有的页签退回概要', async () => {
    renderAt(`/clusters/host/namespaces/${env}/configmaps/web-config?tab=revisions`);
    await heading('web-config');
    expect((await screen.findByRole('tab', { name: '概要' })).getAttribute('aria-selected')).toBe('true');
  });

  it('Job 与 StatefulSet 也有容器组', async () => {
    renderAt(`/clusters/host/namespaces/${env}/jobs/db-migrate?tab=pods`);
    await heading('db-migrate');
    const table = await screen.findByRole('table', { name: '容器组' });
    expect(within(table).getByRole('link', { name: 'db-migrate-x7k2p' })).toBeTruthy();
    expect(within(table).getByText('Completed')).toBeTruthy();
  });
});

describe('版本记录与回滚（W11）', () => {
  it('Deployment 的三个版本，标出当前版本；回滚到版本 1 用 kubectl 的 JSON 补丁', async () => {
    const { gateway } = renderAt(`/clusters/host/namespaces/${env}/deployments/web?tab=revisions`);
    await heading('web');
    const table = await screen.findByRole('table', { name: '版本记录' });
    const rows = within(table).getAllByRole('row').slice(1);
    expect(rows.map((r) => r.textContent)).toEqual([
      expect.stringMatching(/^3当前web-5f7d9c8b6nginx:1\.29/),
      expect.stringMatching(/^2web-7d5c8f6b9nginx:1\.28kubectl set image/),
      expect.stringMatching(/^1web-6b8f4c9d7nginx:1\.27kubectl create deployment/),
    ]);
    // 当前版本不能“回滚到此版本”。
    expect(within(table).getByRole<HTMLButtonElement>('button', { name: '回滚到版本 3' }).disabled).toBe(true);
    fireEvent.click(within(table).getByRole('button', { name: '回滚到版本 1' }));
    const dialog = await screen.findByRole('dialog', { name: '回滚 web' });
    expect(await within(dialog).findByText('从版本 3 回滚到版本 1。')).toBeTruthy();
    const diff = within(dialog).getByRole('table', { name: '镜像的变化' });
    expect(within(diff).getAllByRole('row')[1]?.textContent).toBe('webnginx:1.29nginx:1.27');
    fireEvent.click(within(dialog).getByRole('button', { name: '回滚' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    const patch = writes(gateway).at(-1);
    expect(patch?.method).toBe('PATCH');
    expect(patch?.url).toBe(`/clusters/host/apis/apps/v1/namespaces/${env}/deployments/web`);
    expect((patch?.body as { op: string; path: string }[]).map((op) => `${op.op} ${op.path}`)).toEqual([
      'replace /metadata/resourceVersion',
      'replace /spec/template',
      'add /metadata/annotations',
    ]);
    expect(images(gateway.store.get('host', 'apps', 'deployments', env, 'web'))).toEqual(['nginx:1.27']);
    // 页面随之刷新：版本 1 的 ReplicaSet 成了版本 4，是当前版本。
    await waitFor(() => {
      const first = within(screen.getByRole('table', { name: '版本记录' })).getAllByRole('row')[1];
      expect(first?.textContent).toMatch(/^4当前web-6b8f4c9d7nginx:1\.27/);
    });
  });

  it('页面上的“回滚”回到上一个版本', async () => {
    const { gateway } = renderAt(`/clusters/host/namespaces/${env}/deployments/web`);
    await heading('web');
    fireEvent.click(await screen.findByRole('button', { name: '回滚' }));
    const dialog = await screen.findByRole('dialog', { name: '回滚 web' });
    expect(await within(dialog).findByText('从版本 3 回滚到版本 2。')).toBeTruthy();
    fireEvent.click(within(dialog).getByRole('button', { name: '回滚' }));
    await waitFor(() => {
      expect(images(gateway.store.get('host', 'apps', 'deployments', env, 'web'))).toEqual(['nginx:1.28']);
    });
  });

  it('StatefulSet 按 ControllerRevision 回滚：策略合并补丁', async () => {
    const { gateway } = renderAt(`/clusters/host/namespaces/${env}/statefulsets/redis?tab=revisions`);
    await heading('redis');
    const table = await screen.findByRole('table', { name: '版本记录' });
    expect(within(table).getAllByRole('row')[1]?.textContent).toMatch(/^2当前redis-5d4f8b7c6redis:8\.2/);
    fireEvent.click(await screen.findByRole('button', { name: '回滚' }));
    const dialog = await screen.findByRole('dialog', { name: '回滚 redis' });
    expect(await within(dialog).findByText('从版本 2 回滚到版本 1。')).toBeTruthy();
    fireEvent.click(within(dialog).getByRole('button', { name: '回滚' }));
    await waitFor(() => {
      expect(images(gateway.store.get('host', 'apps', 'statefulsets', env, 'redis'))).toEqual([
        'redis:8.0',
        'oliver006/redis_exporter:v1.80.0',
      ]);
    });
    const patch = writes(gateway).at(-1);
    expect(patch?.body).toMatchObject({ metadata: { resourceVersion: expect.any(String) as string }, spec: { template: { $patch: 'replace' } } });
  });

  it('没有上一个版本时只给说明，不发补丁', async () => {
    const { gateway } = renderAt(`/clusters/host/namespaces/${env}/deployments/worker`);
    await heading('worker');
    fireEvent.click(await screen.findByRole('button', { name: '回滚' }));
    const dialog = await screen.findByRole('dialog', { name: '回滚 worker' });
    expect(await within(dialog).findByText('没有上一个版本可以回滚。')).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: '回滚' })).toBeNull();
    fireEvent.click(within(dialog).getByRole('button', { name: '关闭' }));
    expect(writes(gateway)).toEqual([]);
  });

  it('暂停中的 Deployment 不回滚', async () => {
    const gateway = createMockGateway();
    const web = gateway.store.get('host', 'apps', 'deployments', env, 'web') as Workload;
    web.spec.paused = true;
    gateway.store.set('host', 'apps', 'deployments', web);
    renderAt(`/clusters/host/namespaces/${env}/deployments/web`, gateway);
    await heading('web');
    fireEvent.click(await screen.findByRole('button', { name: '回滚' }));
    const dialog = await screen.findByRole('dialog', { name: '回滚 web' });
    expect((await within(dialog).findByText(/已暂停/)).textContent).toContain('kubectl rollout resume');
  });

  it('工作负载没有可用的选择器：回滚对话框与两个页签都只给说明，不列出全部对象', async () => {
    const gateway = createMockGateway();
    const web = gateway.store.get('host', 'apps', 'deployments', env, 'web') as Workload & { spec: { selector?: unknown } };
    web.spec.selector = { matchLabels: {} };
    gateway.store.set('host', 'apps', 'deployments', web);
    renderAt(`/clusters/host/namespaces/${env}/deployments/web?tab=pods`, gateway);
    await heading('web');
    expect(await screen.findByText(/没有可用的标签选择器/)).toBeTruthy();
    fireEvent.click(await screen.findByRole('button', { name: '回滚' }));
    const dialog = await screen.findByRole('dialog', { name: '回滚 web' });
    expect(await within(dialog).findByText(/没有可用的标签选择器/)).toBeTruthy();
    expect(gateway.requests.some((r) => r.url.includes('/replicasets') || r.url.includes('/pods?'))).toBe(false);
  });

  it('hub 系统命名空间里的 DaemonSet：能看版本记录，没有回滚', async () => {
    const { gateway } = renderAt('/clusters/host/namespaces/kube-system/daemonsets/cilium?tab=revisions');
    await heading('cilium');
    const table = await screen.findByRole('table', { name: '版本记录' });
    expect(within(table).getAllByRole('row')[1]?.textContent).toMatch(/^1当前cilium-6d8f5b7c9quay\.io\/cilium\/cilium:v1\.20\.0/);
    await waitFor(() => {
      expect(gateway.requests.some((r) => (r.body as { spec?: { resourceAttributes?: { resource?: string; verb?: string } } } | undefined)?.spec?.resourceAttributes?.verb === 'patch')).toBe(true);
    });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByRole('button', { name: '回滚' })).toBeNull();
    expect(within(table).queryByRole('button', { name: /回滚到版本/ })).toBeNull();
  });
});

describe('StatefulSet 与 Secret 的模板（W11）', () => {
  it('StatefulSet 的模板连同无头 Service 一起创建', async () => {
    const { gateway } = renderAt(`/clusters/host/statefulsets?namespace=${env}`);
    await heading('StatefulSet');
    fireEvent.click(await screen.findByRole('button', { name: '从 YAML 创建' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByLabelText<HTMLSelectElement>('模板').value).toBe('StatefulSet');
    // 种子里已有名为 web 的 Service：换个名字。
    const editor = within(dialog).getByLabelText<HTMLTextAreaElement>('YAML');
    fireEvent.change(editor, { target: { value: editor.value.replaceAll('web', 'cache') } });
    fireEvent.click(within(dialog).getByRole('button', { name: '创建' }));
    expect(await within(dialog).findByRole('button', { name: '完成' })).toBeTruthy();
    expect(writes(gateway).map((r) => r.url)).toEqual([
      `/clusters/host/api/v1/namespaces/${env}/services`,
      `/clusters/host/apis/apps/v1/namespaces/${env}/statefulsets`,
    ]);
    // 模拟的控制器按序号建出 cache-0，并记下第一个版本。
    expect(gateway.store.get('host', '', 'pods', env, 'cache-0')).toBeDefined();
    expect(gateway.store.list('host', 'apps', 'controllerrevisions', env).filter((cr) => cr.metadata.name.startsWith('cache-'))).toHaveLength(1);
  });

  it('Secret 的模板用 stringData，服务端编码进 data', async () => {
    const { gateway } = renderAt(`/clusters/host/secrets?namespace=${env}`);
    await heading('Secret');
    fireEvent.click(await screen.findByRole('button', { name: '从 YAML 创建' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByLabelText<HTMLSelectElement>('模板').value).toBe('Secret');
    fireEvent.click(within(dialog).getByRole('button', { name: '创建' }));
    expect(await within(dialog).findByRole('button', { name: '完成' })).toBeTruthy();
    const secret = gateway.store.get('host', '', 'secrets', env, 'web-credentials') as KubeObject & { data?: Record<string, string> };
    expect(secret.data).toEqual({ username: btoa('web'), password: btoa('change-me') });
  });
});
