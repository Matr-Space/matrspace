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

import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import { Button } from './button';
import { Page } from './page';
import { Stack } from './stack';

describe('Page', () => {
  it('标题渲染为 h1，并作为页面区域的可访问名称', () => {
    render(
      <Page title="集群" description="平台纳管的全部集群">
        <p>内容</p>
      </Page>,
    );
    expect(screen.getByRole('heading', { level: 1, name: '集群' })).toBeTruthy();
    expect(screen.getByRole('region', { name: '集群' })).toBeTruthy();
    expect(screen.getByText('平台纳管的全部集群')).toBeTruthy();
    expect(screen.getByText('内容')).toBeTruthy();
  });

  it('没有说明与操作时不渲染对应的节点', () => {
    const { container } = render(<Page title="首页" />);
    expect(container.querySelector('p')).toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('在标题区渲染操作', () => {
    render(<Page title="集群" actions={<Button variant="primary">接入集群</Button>} />);
    expect(screen.getByRole('button', { name: '接入集群' })).toBeTruthy();
  });
});

describe('Stack', () => {
  it('按方向、间距与对齐生成布局类名', () => {
    render(
      <Stack as="nav" direction="row" gap={4} align="center" justify="between" wrap aria-label="导航">
        <span>a</span>
        <span>b</span>
      </Stack>,
    );
    const nav = screen.getByRole('navigation', { name: '导航' });
    expect(nav.dataset.direction).toBe('row');
    expect(nav.className.split(' ')).toEqual(
      expect.arrayContaining(['flex', 'flex-row', 'gap-4', 'items-center', 'justify-between', 'flex-wrap']),
    );
  });

  it('默认纵向排列、间距 2', () => {
    const { container } = render(<Stack>内容</Stack>);
    const element = container.firstElementChild;
    expect(element?.tagName).toBe('DIV');
    expect(element?.className.split(' ')).toEqual(expect.arrayContaining(['flex', 'flex-col', 'gap-2']));
  });
});
