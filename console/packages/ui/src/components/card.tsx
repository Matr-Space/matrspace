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

import { useId, type ReactNode } from 'react';

export interface CardProps {
  /** 卡片标题，渲染为 h2。 */
  title?: ReactNode;
  /** 标题右侧的操作。 */
  actions?: ReactNode;
  children?: ReactNode;
}

/** 卡片：带边框的内容块，概览与详情页的分区都用它。 */
export function Card({ title, actions, children }: CardProps) {
  const titleId = useId();
  return (
    <section
      aria-labelledby={title === undefined ? undefined : titleId}
      className="flex min-w-0 flex-col gap-3 rounded-lg border border-border bg-surface p-4 shadow-sm"
    >
      {(title !== undefined || actions !== undefined) && (
        <header className="flex flex-wrap items-center justify-between gap-2">
          {title !== undefined && (
            <h2 id={titleId} className="text-lg font-semibold text-fg">
              {title}
            </h2>
          )}
          {actions !== undefined && <div className="flex items-center gap-2">{actions}</div>}
        </header>
      )}
      <div className="min-w-0">{children}</div>
    </section>
  );
}
