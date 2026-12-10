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

import { Table, type TableColumn } from './table';

interface Row {
  name: string;
  count: number;
}

const columns: TableColumn<Row>[] = [
  { id: 'name', header: '名称', cell: (row) => row.name },
  { id: 'count', header: '数量', cell: (row) => row.count, align: 'end' },
];

describe('Table', () => {
  it('按列渲染表头与单元格', () => {
    render(
      <Table
        aria-label="示例"
        columns={columns}
        rows={[
          { name: 'a', count: 1 },
          { name: 'b', count: 2 },
        ]}
        rowKey={(row) => row.name}
      />,
    );
    const rows = screen.getAllByRole('row').map((row) => row.textContent);
    expect(rows).toEqual(['名称数量', 'a1', 'b2']);
    expect(screen.getByRole('table', { name: '示例' })).toBeTruthy();
  });

  it('没有数据时显示空状态', () => {
    render(<Table columns={columns} rows={[]} rowKey={(row) => row.name} empty="暂无数据" />);
    expect(screen.getByText('暂无数据')).toBeTruthy();
  });
});
