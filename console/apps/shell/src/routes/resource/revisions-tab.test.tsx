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
import { imageDiff } from './rollback-dialog';

const env = 'shop-storefront-dev';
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
