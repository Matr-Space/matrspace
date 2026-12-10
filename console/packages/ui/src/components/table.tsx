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

import type { ReactNode } from 'react';

import { cx } from '../internal/cx';

/** 表格的一列。 */
export interface TableColumn<T> {
  /** 列的标识，在同一张表内唯一。 */
  id: string;
  header: ReactNode;
  cell: (row: T) => ReactNode;
  /** 数字列右对齐。默认 start。 */
  align?: 'start' | 'end';
  /** 等宽字体（IP、端口、镜像等）。 */
  mono?: boolean;
  /** 允许换行（消息、描述等长文字）。默认不换行，表格过宽时横向滚动。 */
  wrap?: boolean;
}

export interface TableProps<T> {
  columns: readonly TableColumn<T>[];
  rows: readonly T[];
  rowKey: (row: T) => string;
  /** 没有数据行时在表体里显示的内容。 */
  empty?: ReactNode;
  'aria-label'?: string;
}

/**
 * 数据表格：列由调用方定义，单元格内容自行渲染。
 * TODO(总体设计 4.8)：服务端分页、排序与列宽调整随通用资源浏览器的 /query 路径补上。
 */
export function Table<T>({ columns, rows, rowKey, empty, 'aria-label': ariaLabel }: TableProps<T>) {
  return (
    // relative：表头里视觉隐藏（sr-only，绝对定位）的文字以它为包含块，不会撑宽整个页面。
    <div className="relative overflow-x-auto rounded-lg border border-border bg-surface shadow-sm">
      <table aria-label={ariaLabel} className="w-full border-collapse text-left text-md">
        <thead className="border-b border-border text-sm text-fg-muted">
          <tr>
            {columns.map((column) => (
              <th
                key={column.id}
                scope="col"
                className={cx('px-4 py-2 font-medium whitespace-nowrap', column.align === 'end' && 'text-right')}
              >
                {column.header}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 && empty !== undefined ? (
            <tr>
              <td colSpan={columns.length} className="px-4 py-8 text-center text-fg-muted">
                {empty}
              </td>
            </tr>
          ) : (
            rows.map((row) => (
              <tr key={rowKey(row)} className="border-b border-border last:border-b-0 hover:bg-bg">
                {columns.map((column) => (
                  <td
                    key={column.id}
                    className={cx(
                      'px-4 py-2 align-top',
                      column.wrap === true ? 'min-w-48 break-words' : 'whitespace-nowrap',
                      column.align === 'end' && 'text-right',
                      column.mono === true && 'font-mono text-sm',
                    )}
                  >
                    {column.cell(row)}
                  </td>
                ))}
              </tr>
            ))
          )}
        </tbody>
      </table>
    </div>
  );
}
