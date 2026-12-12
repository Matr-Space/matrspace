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

describe('全部资源：目录（W13）', () => {
  it('按 API 组分组，核心组在前；有精修页的链到精修页，其余链到通用列表；平台资源组与不能 list 的资源不列', async () => {
    const { gateway } = renderAt('/clusters/host/api-resources');
    await heading('全部资源');
    const core = await screen.findByRole('table', { name: '核心组（v1）' });
    expect(within(core).getByRole('link', { name: 'pods' }).getAttribute('href')).toBe('/console/clusters/host/pods');
    expect(within(core).getByRole('link', { name: 'serviceaccounts' }).getAttribute('href')).toBe(
      '/console/clusters/host/api-resources/core/v1/serviceaccounts',
    );
    const apps = screen.getByRole('table', { name: 'apps/v1' });
    expect(within(apps).getByRole('link', { name: 'replicasets' }).getAttribute('href')).toBe(
      '/console/clusters/host/api-resources/apps/v1/replicasets',
    );
    expect(within(apps).getByRole('link', { name: 'deployments' }).closest('tr')?.textContent).toContain('专门页面');
    expect(screen.getByRole('table', { name: 'example.com/v1' })).toBeTruthy();
    const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent);
    expect(headings[0]).toBe('核心组（v1）');
    expect(headings).not.toContain('cluster.matrspace.com/v1alpha1');
    expect(screen.queryByRole('link', { name: 'selfsubjectaccessreviews' })).toBeNull();
    // 发现请求带聚合发现 v2 的 Accept（模拟网关按它回 APIGroupDiscoveryList）。
    expect(gateway.requests.filter((r) => r.url === '/clusters/host/api' || r.url === '/clusters/host/apis')).toHaveLength(2);
  });

  it('搜索简称 wd 只剩 Widget', async () => {
    renderAt('/clusters/host/api-resources?q=wd');
    await heading('全部资源');
    await screen.findByRole('table', { name: 'example.com/v1' });
    expect(screen.getAllByRole('table')).toHaveLength(1);
    expect(screen.getByText('共 1 类资源')).toBeTruthy();
  });

  it('侧栏的“全部资源”在通用页面上是当前项，Pod 不是', async () => {
    renderAt('/clusters/host/api-resources/core/v1/pods');
    await heading('Pod');
    const nav = screen.getByRole('navigation', { name: '主导航' });
    expect(within(nav).getByRole('link', { name: '全部资源' }).getAttribute('aria-current')).toBe('page');
    expect(within(nav).getByRole('link', { name: 'Pod' }).getAttribute('aria-current')).toBeNull();
  });
});

describe('全部资源：Table 列表与详情（W13）', () => {
  it('ReplicaSet 列表：服务端的打印列，只显示 priority 为 0 的；全部命名空间时加命名空间列', async () => {
    const { gateway } = renderAt('/clusters/host/api-resources/apps/v1/replicasets');
    await heading('ReplicaSet');
    const table = await screen.findByRole('table', { name: 'ReplicaSet' });
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Name', '命名空间', 'Desired', 'Current', 'Ready', 'Age']);
    const row = within(table).getByRole('link', { name: 'web-5f7d9c8b6' }).closest('tr');
    expect(row?.textContent).toContain(env);
    expect(row?.textContent).toContain('2');
    const request = gateway.requests.find((r) => r.url.startsWith('/clusters/host/apis/apps/v1/replicasets'));
    expect(request?.url).toBe('/clusters/host/apis/apps/v1/replicasets?limit=100');
  });

  it('CRD：date 类型的列显示相对时间；按命名空间筛选', async () => {
    renderAt(`/clusters/host/api-resources/example.com/v1/widgets?namespace=${env}`);
    await heading('Widget');
    const table = await screen.findByRole('table', { name: 'Widget' });
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Name', 'Color', 'Age']);
    const row = within(table).getByRole('link', { name: 'blue' }).closest('tr');
    expect(row?.textContent).toContain('blue');
    expect(row?.querySelector('time')).not.toBeNull();
    expect(within(table).queryByRole('link', { name: 'green' })).toBeNull();
  });

  it('“加载更多”按 continue 取下一页', async () => {
    const gateway = createMockGateway();
    for (let i = 0; i < 105; i += 1) {
      gateway.store.add('host', {
        apiVersion: 'example.com/v1',
        kind: 'Widget',
        metadata: { name: `w-${String(i).padStart(3, '0')}`, namespace: env, creationTimestamp: '2026-12-01T00:00:00Z' },
        spec: { color: 'red' },
      } as KubeObject);
    }
    renderAt(`/clusters/host/api-resources/example.com/v1/widgets?namespace=${env}`, gateway);
    const table = await screen.findByRole('table', { name: 'Widget' });
    expect(within(table).getAllByRole('row')).toHaveLength(101);
    expect(screen.getByText('已加载 100 项，还有更多')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '加载更多' }));
    await waitFor(() => {
      expect(within(screen.getByRole('table', { name: 'Widget' })).getAllByRole('row')).toHaveLength(107);
    });
    expect(screen.queryByRole('button', { name: '加载更多' })).toBeNull();
    expect(gateway.requests.some((r) => r.url.includes('/widgets?limit=100&continue=100'))).toBe(true);
  });

  it('详情：YAML 查看与编辑（PUT），删除后回到列表', async () => {
    const { gateway } = renderAt(`/clusters/host/api-resources/example.com/v1/widgets/blue?namespace=${env}`);
    await heading('blue');
    expect(await screen.findByText(/kind: Widget/)).toBeTruthy();
    fireEvent.click(await screen.findByRole('button', { name: '编辑' }));
    const editor = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'YAML' });
    fireEvent.change(editor, { target: { value: editor.value.replace('color: blue', 'color: navy') } });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(() => {
      expect((gateway.store.get('host', 'example.com', 'widgets', env, 'blue') as { spec?: { color?: string } }).spec?.color).toBe('navy');
    });
    fireEvent.click(await screen.findByRole('button', { name: '删除' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '删除' }));
    expect(await heading('Widget')).toBeTruthy();
    expect(gateway.store.get('host', 'example.com', 'widgets', env, 'blue')).toBeUndefined();
    expect(writes(gateway).map((r) => `${r.method} ${r.url}`)).toEqual([
      `PUT /clusters/host/apis/example.com/v1/namespaces/${env}/widgets/blue`,
      `DELETE /clusters/host/apis/example.com/v1/namespaces/${env}/widgets/blue`,
    ]);
  });

  it('hub 的系统命名空间里：没有编辑与删除', async () => {
    renderAt('/clusters/host/api-resources/example.com/v1/widgets/green?namespace=default');
    await heading('green');
    expect(await screen.findByText(/kind: Widget/)).toBeTruthy();
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByRole('button', { name: '编辑' })).toBeNull();
    expect(screen.queryByRole('button', { name: '删除' })).toBeNull();
  });

  it('Secret 在通用详情里同样默认遮住值', async () => {
    renderAt(`/clusters/host/api-resources/core/v1/secrets/db-credentials?namespace=${env}`);
    await heading('db-credentials');
    expect(await screen.findByRole('button', { name: '显示数据' })).toBeTruthy();
    expect(screen.queryByText(/czNjcjN0LeWvhueggQ==/)).toBeNull();
  });

  it('kubectl apply 建的 Secret：last-applied 注解里的明文与 base64 同样遮住，显示之后才看得到', async () => {
    const gateway = createMockGateway();
    const manifest = {
      apiVersion: 'v1',
      kind: 'Secret',
      metadata: { name: 'applied', namespace: env },
      type: 'Opaque',
      data: { token: 'dG9rZW4tdmFsdWU=' },
      stringData: { password: 'plain-s3cr3t' },
    };
    gateway.store.add('host', {
      ...manifest,
      metadata: { ...manifest.metadata, annotations: { 'kubectl.kubernetes.io/last-applied-configuration': JSON.stringify(manifest) } },
      data: { token: 'dG9rZW4tdmFsdWU=', password: 'cGxhaW4tczNjcjN0' },
    } as KubeObject);
    renderAt(`/clusters/host/api-resources/core/v1/secrets/applied?namespace=${env}`, gateway);
    await heading('applied');
    const yaml = await screen.findByLabelText('YAML');
    expect(yaml.textContent).toContain('kubectl.kubernetes.io/last-applied-configuration');
    for (const secret of ['plain-s3cr3t', 'dG9rZW4tdmFsdWU=', 'cGxhaW4tczNjcjN0']) {
      expect(yaml.textContent).not.toContain(secret);
    }
    fireEvent.click(screen.getByRole('button', { name: '显示数据' }));
    await waitFor(() => {
      expect(screen.getByLabelText('YAML').textContent).toContain('plain-s3cr3t');
    });
  });

  it('发现里没有的资源给出说明', async () => {
    renderAt('/clusters/host/api-resources/example.com/v1/gadgets');
    expect(await screen.findByText('这个集群上没有资源 gadgets（example.com/v1）。')).toBeTruthy();
  });

  it('在通用列表上切换集群：保留组、版本与资源', async () => {
    renderAt(`/clusters/host/api-resources/apps/v1/replicasets?namespace=${env}`);
    await heading('ReplicaSet');
    await screen.findByRole('option', { name: 'member-1' });
    fireEvent.change(screen.getByLabelText('当前集群'), { target: { value: 'member-1' } });
    // 命名空间属于原集群，不带过去：列出 member-1 的全部 ReplicaSet。
    await waitFor(() => {
      expect(within(screen.getByRole('table', { name: 'ReplicaSet' })).queryByRole('link', { name: 'api-7c9b8d6f5' })).not.toBeNull();
    });
    expect(within(screen.getByRole('table', { name: 'ReplicaSet' })).queryByRole('link', { name: 'web-5f7d9c8b6' })).toBeNull();
  });
});

describe('从 YAML 创建：映射表里没有的 kind 按发现结果映射（W13）', () => {
  it('CRD 的对象 POST 到发现给出的集合路径', async () => {
    const { gateway } = renderAt(`/clusters/host/configmaps?namespace=${env}`);
    await heading('ConfigMap');
    fireEvent.click(await screen.findByRole('button', { name: '从 YAML 创建' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('YAML'), {
      target: { value: 'apiVersion: example.com/v1\nkind: Widget\nmetadata:\n  name: purple\nspec:\n  color: purple' },
    });
    fireEvent.click(within(dialog).getByRole('button', { name: '创建' }));
    expect(await within(dialog).findByRole('button', { name: '完成' })).toBeTruthy();
    expect(writes(gateway).map((r) => r.url)).toEqual([`/clusters/host/apis/example.com/v1/namespaces/${env}/widgets`]);
    expect(gateway.store.get('host', 'example.com', 'widgets', env, 'purple')).toBeDefined();
  });

  it('通用列表的“从 YAML 创建”以这类资源的骨架开始', async () => {
    const { gateway } = renderAt(`/clusters/host/api-resources/example.com/v1/widgets?namespace=${env}`);
    await heading('Widget');
    fireEvent.click(await screen.findByRole('button', { name: '从 YAML 创建' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).queryByLabelText('模板')).toBeNull();
    expect(within(dialog).getByLabelText<HTMLTextAreaElement>('YAML').value).toBe('apiVersion: example.com/v1\nkind: Widget\nmetadata:\n  name: my-widget\n');
    fireEvent.click(within(dialog).getByRole('button', { name: '创建' }));
    expect(await within(dialog).findByRole('button', { name: '完成' })).toBeTruthy();
    expect(gateway.store.get('host', 'example.com', 'widgets', env, 'my-widget')).toBeDefined();
  });
});
