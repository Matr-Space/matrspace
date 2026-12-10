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

export interface DetailItem {
  label: ReactNode;
  value: ReactNode;
}

/** 详情页的“标签：值”两栏列表。值为空时显示“—”。 */
export function DetailList({ items }: { items: readonly DetailItem[] }) {
  return (
    <dl className="grid grid-cols-[minmax(8rem,max-content)_1fr] gap-x-6 gap-y-2 text-md">
      {items.map((item, index) => (
        // 标签可能重复，用下标作键；列表不重排。
        <div key={index} className="contents">
          <dt className="text-fg-muted">{item.label}</dt>
          <dd className="min-w-0 break-words">
            {item.value === undefined || item.value === null || item.value === '' ? (
              <span className="text-fg-muted">—</span>
            ) : (
              item.value
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}

/** 标签与注解：key=value 的小块。 */
export function KeyValueChips({ values }: { values: Readonly<Record<string, string>> | undefined }) {
  const entries = Object.entries(values ?? {});
  if (entries.length === 0) {
    return <span className="text-fg-muted">—</span>;
  }
  return (
    <div className="flex flex-wrap gap-1">
      {entries.map(([key, value]) => (
        <span
          key={key}
          className="max-w-full rounded-sm border border-border bg-bg px-1.5 py-0.5 font-mono text-sm break-all"
        >
          {value === '' ? key : `${key}=${value}`}
        </span>
      ))}
    </div>
  );
}
