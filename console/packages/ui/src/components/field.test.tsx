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

import { Checkbox, Select, TextField } from './field';

describe('表单控件', () => {
  it('TextField 按标签可找到，输入时给出新值，错误时标记 aria-invalid', () => {
    const onChange = vi.fn();
    render(<TextField label="名称" value="" onChange={onChange} error="必填" />);
    const input = screen.getByLabelText('名称');
    fireEvent.change(input, { target: { value: 'shop' } });
    expect(onChange).toHaveBeenCalledWith('shop');
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByText('必填')).toBeTruthy();
  });

  it('Select 与 Checkbox', () => {
    const onSelect = vi.fn();
    const onCheck = vi.fn();
    render(
      <>
        <Select
          label="命名空间"
          value=""
          onChange={onSelect}
          options={[
            { value: '', label: '全部' },
            { value: 'a', label: 'a' },
          ]}
        />
        <Checkbox label="跟随" checked={false} onChange={onCheck} />
      </>,
    );
    fireEvent.change(screen.getByLabelText('命名空间'), { target: { value: 'a' } });
    expect(onSelect).toHaveBeenCalledWith('a');
    fireEvent.click(screen.getByLabelText('跟随'));
    expect(onCheck).toHaveBeenCalledWith(true);
  });
});
