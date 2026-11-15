// 表格：底层用 TanStack Table v9（总体设计 4.8），封装在包内，插件只看到这里的列定义。

import { createColumnHelper, tableFeatures, useTable } from '@tanstack/react-table';
import { useMemo, type ReactNode } from 'react';

import { cx } from '../internal/cx';

export interface TableColumn<T> {
  id: string;
  header: ReactNode;
  cell: (row: T) => ReactNode;
  align?: 'start' | 'end';
}

export interface TableProps<T> {
  columns: readonly TableColumn<T>[];
  rows: readonly T[];
  getRowKey: (row: T) => string;
  /** 没有数据时显示的内容。 */
  empty?: ReactNode;
  'aria-label'?: string;
}

const features = tableFeatures({});

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type AnyRow = any;

export function Table<T extends object>({ columns, rows, getRowKey, empty, 'aria-label': ariaLabel }: TableProps<T>) {
  const defs = useMemo(() => {
    const helper = createColumnHelper<typeof features, AnyRow>();
    return helper.columns(
      columns.map((col) =>
        helper.display({
          id: col.id,
          header: () => col.header,
          cell: (ctx) => col.cell(ctx.row.original as T),
        }),
      ),
    );
  }, [columns]);
  // 对齐方式不放进列定义的 meta：Perses 的类型声明全局扩充了 @tanstack/react-table 的 ColumnMeta（align 的类型不同），
  // 宿主与 Perses 一起做类型检查时会冲突。
  const alignById = useMemo(() => new Map(columns.map((c) => [c.id, c.align])), [columns]);
  const data = useMemo<AnyRow[]>(() => [...rows], [rows]);
  const table = useTable({ features, columns: defs, data, getRowId: (row: AnyRow) => getRowKey(row as T) });

  return (
    <div className="overflow-x-auto">
      <table aria-label={ariaLabel} className="w-full border-collapse text-left text-md">
        <thead className="border-b border-border text-sm text-fg-muted">
          {table.getHeaderGroups().map((group) => (
            <tr key={group.id}>
              {group.headers.map((header) => (
                <th
                  key={header.id}
                  scope="col"
                  className={cx(
                    'px-4 py-2 font-medium whitespace-nowrap',
                    alignById.get(header.column.id) === 'end' && 'text-right',
                  )}
                >
                  {header.isPlaceholder ? null : <table.FlexRender header={header} />}
                </th>
              ))}
            </tr>
          ))}
        </thead>
        <tbody>
          {table.getRowModel().rows.length === 0 ? (
            <tr>
              <td colSpan={columns.length} className="px-4 py-6 text-center text-fg-muted">
                {empty}
              </td>
            </tr>
          ) : (
            table.getRowModel().rows.map((row) => (
              <tr key={row.id} className="border-b border-border last:border-b-0 hover:bg-bg">
                {row.getAllCells().map((cell) => (
                  <td
                    key={cell.id}
                    className={cx(
                      'px-4 py-2 align-middle',
                      alignById.get(cell.column.id) === 'end' && 'text-right',
                    )}
                  >
                    <table.FlexRender cell={cell} />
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
