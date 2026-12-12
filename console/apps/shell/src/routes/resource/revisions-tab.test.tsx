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

import { createApiClient, createHttpClient, type KubeObject } from '@matrspace/sdk';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import { heading, renderAt, writes } from '../../../test/render';
import { createMockGateway, type MockGateway } from '../../api/mock-gateway';
import { REFRESH_INTERVAL } from '../../api/queries';
import { imageDiff } from './rollback-dialog';

const env = 'shop-storefront-dev';

/** 另一个用户经网关改 web 的镜像（kubectl set image 的效果）；模拟的控制器随之建出新版本。 */
async function setImageAsOtherUser(gateway: MockGateway, image: string) {
  const other = createApiClient(createHttpClient({ fetch: gateway.fetch, csrfToken: () => 'other' }));
  await other.resources.patch(
    { cluster: 'host', group: 'apps', version: 'v1', resource: 'deployments', namespace: env, name: 'web' },
    [{ op: 'replace', path: '/spec/template/spec/containers/0/image', value: image }],
    { type: 'json' },
  );
}
const images = (o: KubeObject | undefined) =>
  (o as (KubeObject & { spec: { template: { spec: { containers: { image: string }[] } } } }) | undefined)?.spec.template.spec.containers.map(
    (c) => c.image,
  );

describe('回滚的乐观并发（W11）', () => {
  it('打开对话框之后对象被别人改过：409，提示重新加载；重新加载后再确认才回滚', async () => {
    const { gateway } = renderAt(`/clusters/host/namespaces/${env}/deployments/web?tab=revisions`);
    await heading('web');
    const table = await screen.findByRole('table', { name: '版本记录' });
    fireEvent.click(within(table).getByRole('button', { name: '回滚到版本 2' }));
    const dialog = await screen.findByRole('dialog', { name: '回滚 web' });
    expect(await within(dialog).findByText('从版本 3 回滚到版本 2。')).toBeTruthy();

    // 别人在此期间改了 Deployment（resourceVersion 变了）。
    const live = gateway.store.get('host', 'apps', 'deployments', env, 'web');
    if (live === undefined) {
      throw new Error('seed is missing web');
    }
    gateway.store.set('host', 'apps', 'deployments', { ...live, metadata: { ...live.metadata, labels: { ...live.metadata.labels, touched: 'yes' } } });

    fireEvent.click(within(dialog).getByRole('button', { name: '回滚' }));
    expect(await within(dialog).findByText('对象已被修改')).toBeTruthy();
    expect(within(dialog).getByText(/回滚没有执行/)).toBeTruthy();
    // 被拒绝的补丁没有改动对象；冲突时确认按钮不可用，免得用旧数据再发一次。
    expect(images(gateway.store.get('host', 'apps', 'deployments', env, 'web'))).toEqual(['nginx:1.29']);
    expect(within(dialog).getByRole<HTMLButtonElement>('button', { name: '回滚' }).disabled).toBe(true);
    expect(writes(gateway).filter((r) => r.method === 'PATCH')).toHaveLength(1);

    fireEvent.click(within(dialog).getByRole('button', { name: '重新加载' }));
    await waitFor(() => {
      expect(within(dialog).queryByText('对象已被修改')).toBeNull();
    });
    fireEvent.click(within(dialog).getByRole('button', { name: '回滚' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(images(gateway.store.get('host', 'apps', 'deployments', env, 'web'))).toEqual(['nginx:1.28']);
    // 第二次补丁带的是重新加载后的 resourceVersion。
    const [first, second] = writes(gateway).filter((r) => r.method === 'PATCH');
    const rv = (p: typeof first) => (p?.body as { path: string; value: unknown }[])[0]?.value;
    expect(rv(second)).not.toBe(rv(first));
  });

  it('对话框开着时的自动刷新不改计划：别人改出版本 4 之后确认仍是 409，不会悄悄回滚到别的版本', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const { gateway } = renderAt(`/clusters/host/namespaces/${env}/deployments/web?tab=revisions`);
      await heading('web');
      await screen.findByRole('table', { name: '版本记录' });
      fireEvent.click(screen.getByRole('button', { name: '回滚' }));
      const dialog = await screen.findByRole('dialog', { name: '回滚 web' });
      expect(await within(dialog).findByText('从版本 3 回滚到版本 2。')).toBeTruthy();
      const diff = () => within(within(dialog).getByRole('table', { name: '镜像的变化' })).getAllByRole('cell').map((c) => c.textContent);
      expect(diff()).toEqual(['web', 'nginx:1.29', 'nginx:1.28']);

      // 另一个用户把镜像改成 nginx:1.30（kubectl set image）：经网关 PATCH，模拟的控制器建出版本 4。
      await setImageAsOtherUser(gateway, 'nginx:1.30');
      const patches = () => writes(gateway).filter((r) => r.method === 'PATCH');
      expect(patches()).toHaveLength(1);

      // 过了一个刷新间隔：背后的版本记录已经有版本 4，对话框里的计划不变。
      await vi.advanceTimersByTimeAsync(REFRESH_INTERVAL + 1000);
      expect(await screen.findByText('nginx:1.30')).toBeTruthy();
      expect(within(dialog).getByText('从版本 3 回滚到版本 2。')).toBeTruthy();
      expect(diff()).toEqual(['web', 'nginx:1.29', 'nginx:1.28']);

      // 确认：补丁带打开时的 resourceVersion，被拒绝；别人的改动还在。
      fireEvent.click(within(dialog).getByRole('button', { name: '回滚' }));
      expect(await within(dialog).findByText('对象已被修改')).toBeTruthy();
      expect(patches()).toHaveLength(2);
      expect(images(gateway.store.get('host', 'apps', 'deployments', env, 'web'))).toEqual(['nginx:1.30']);

      // 重新加载之后才按新的状态计划：上一个版本是 3。
      fireEvent.click(within(dialog).getByRole('button', { name: '重新加载' }));
      expect(await within(dialog).findByText('从版本 4 回滚到版本 3。')).toBeTruthy();
      expect(diff()).toEqual(['web', 'nginx:1.30', 'nginx:1.29']);
      fireEvent.click(within(dialog).getByRole('button', { name: '回滚' }));
      await waitFor(() => {
        expect(screen.queryByRole('dialog')).toBeNull();
      });
      expect(images(gateway.store.get('host', 'apps', 'deployments', env, 'web'))).toEqual(['nginx:1.29']);
    } finally {
      vi.useRealTimers();
    }
  });

  it('打开时按打开之后读到的历史计划：缓存里的历史比工作负载旧时不用它', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      // 可以扣住 ReplicaSet 列表的网关：看对话框在新历史到达之前显示什么。
      const base = createMockGateway();
      let hold = false;
      let release: (() => void) | undefined;
      const gateway: MockGateway = {
        ...base,
        fetch: async (input, init) => {
          const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
          if (hold && url.includes('/replicasets?')) {
            await new Promise<void>((resolve) => {
              release = resolve;
            });
          }
          return base.fetch(input, init);
        },
      };
      renderAt(`/clusters/host/namespaces/${env}/deployments/web?tab=revisions`, gateway);
      await heading('web');
      await screen.findByRole('table', { name: '版本记录' });
      // 切到概要：版本记录页签卸载，缓存里留着版本 1–3 的历史，没有观察者、不再刷新。
      fireEvent.mouseDown(screen.getByRole('tab', { name: '概要' }), { button: 0 });
      await waitFor(() => {
        expect(screen.queryByRole('table', { name: '版本记录' })).toBeNull();
      });
      // 别人改出版本 4；详情页按间隔重读了工作负载（概要里的版本号注解已是 4）。
      await setImageAsOtherUser(gateway, 'nginx:1.30');
      await vi.advanceTimersByTimeAsync(REFRESH_INTERVAL + 1000);
      expect(await screen.findByText('deployment.kubernetes.io/revision=4')).toBeTruthy();

      hold = true;
      fireEvent.click(screen.getByRole('button', { name: '回滚' }));
      const dialog = await screen.findByRole('dialog', { name: '回滚 web' });
      // 新历史到达之前只显示“加载中”：按缓存的旧历史会给出“回滚到版本 2”（当前版本 4 不在其中），确认即回滚错版本。
      expect(await within(dialog).findByRole('status')).toBeTruthy();
      await waitFor(() => {
        expect(release).toBeDefined();
      });
      expect(within(dialog).queryByText(/回滚到版本/)).toBeNull();
      expect(within(dialog).queryByRole('button', { name: '回滚' })).toBeNull();
      hold = false;
      release?.();
      expect(await within(dialog).findByText('从版本 4 回滚到版本 3。')).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it('没有回滚权限时版本记录里没有回滚按钮', async () => {
    renderAt('/clusters/host/namespaces/kube-system/deployments/coredns?tab=revisions');
    await heading('coredns');
    const table = await screen.findByRole('table', { name: '版本记录' });
    expect(within(table).getAllByRole('row')).toHaveLength(2);
    expect(within(table).queryByRole('columnheader', { name: '操作' })).toBeNull();
  });
});

describe('镜像的对比', () => {
  it('按容器名对齐，两边缺的写“—”', () => {
    expect(
      imageDiff(
        [
          { name: 'app', image: 'a:2' },
          { name: 'sidecar', image: 's:1' },
        ],
        [
          { name: 'app', image: 'a:1' },
          { name: 'init', image: 'i:1' },
        ],
      ),
    ).toEqual([
      { container: 'app', current: 'a:2', target: 'a:1' },
      { container: 'sidecar', current: 's:1', target: '—' },
      { container: 'init', current: '—', target: 'i:1' },
    ]);
  });
});
