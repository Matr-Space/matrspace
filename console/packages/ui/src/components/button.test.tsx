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

import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import { Button } from './button';

describe('Button', () => {
  it('默认渲染为 type="button" 的 secondary 按钮', () => {
    render(<Button>保存</Button>);
    const button = screen.getByRole('button', { name: '保存' });
    expect(button.getAttribute('type')).toBe('button');
    expect(button.dataset.variant).toBe('secondary');
    expect(button.dataset.size).toBe('md');
  });

  it('按变体与尺寸设置数据属性，并响应点击', () => {
    const onClick = vi.fn();
    render(
      <Button variant="primary" size="sm" onClick={onClick}>
        创建
      </Button>,
    );
    const button = screen.getByRole('button', { name: '创建' });
    expect(button.dataset.variant).toBe('primary');
    expect(button.dataset.size).toBe('sm');
    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('禁用时不触发点击', () => {
    const onClick = vi.fn();
    render(
      <Button disabled onClick={onClick}>
        删除
      </Button>,
    );
    fireEvent.click(screen.getByRole('button', { name: '删除' }));
    expect(onClick).not.toHaveBeenCalled();
  });

  it('asChild 时把样式合并到子元素上，不额外渲染 button', () => {
    render(
      <Button asChild variant="ghost">
        <a href="/clusters">集群</a>
      </Button>,
    );
    const link = screen.getByRole('link', { name: '集群' });
    expect(link.tagName).toBe('A');
    expect(link.getAttribute('href')).toBe('/clusters');
    expect(link.dataset.variant).toBe('ghost');
    expect(link.className).toContain('inline-flex');
    expect(screen.queryByRole('button')).toBeNull();
  });
});
