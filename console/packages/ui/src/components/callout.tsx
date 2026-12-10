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

export type CalloutTone = 'info' | 'warning' | 'danger';

export interface CalloutProps {
  /** 默认 info。danger 渲染为 role="alert"，其余为 role="note"。 */
  tone?: CalloutTone;
  title?: ReactNode;
  /** 右侧的操作，例如“重试”。 */
  actions?: ReactNode;
  children?: ReactNode;
}

const toneClass: Record<CalloutTone, string> = {
  info: 'border-border bg-surface text-fg',
  warning: 'border-warning/40 bg-warning/10 text-fg',
  danger: 'border-danger/40 bg-danger/10 text-fg',
};

const titleClass: Record<CalloutTone, string> = {
  info: 'text-fg',
  warning: 'text-warning',
  danger: 'text-danger',
};

/** 提示框：说明、警告与错误。 */
export function Callout({ tone = 'info', title, actions, children }: CalloutProps) {
  return (
    <div
      role={tone === 'danger' ? 'alert' : 'note'}
      data-tone={tone}
      className={cx('flex flex-wrap items-start justify-between gap-3 rounded-md border px-3 py-2 text-md', toneClass[tone])}
    >
      <div className="flex min-w-0 flex-col gap-1">
        {title !== undefined && <p className={cx('font-semibold', titleClass[tone])}>{title}</p>}
        {children !== undefined && <div className="min-w-0 break-words text-fg-muted">{children}</div>}
      </div>
      {actions !== undefined && <div className="flex items-center gap-2">{actions}</div>}
    </div>
  );
}
