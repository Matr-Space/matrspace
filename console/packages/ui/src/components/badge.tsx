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

/** 状态色：中性、成功、警告、危险、提示。 */
export type Tone = 'neutral' | 'success' | 'warning' | 'danger' | 'info';

export interface BadgeProps {
  /** 默认 neutral。 */
  tone?: Tone;
  /** 悬停提示，例如条件的 message。 */
  title?: string;
  children?: ReactNode;
}

// 类名必须完整地写在源码里，宿主的 Tailwind 才能扫描到（theme.css 的 @source）。
const toneClass: Record<Tone, string> = {
  neutral: 'border-border bg-bg text-fg-muted',
  success: 'border-success/30 bg-success/10 text-success',
  warning: 'border-warning/30 bg-warning/10 text-warning',
  danger: 'border-danger/30 bg-danger/10 text-danger',
  info: 'border-primary/30 bg-primary/10 text-primary',
};

/** 小标签：状态、角色等短文字。 */
export function Badge({ tone = 'neutral', title, children }: BadgeProps) {
  return (
    <span
      data-tone={tone}
      title={title}
      className={cx(
        'inline-flex items-center rounded-sm border px-1.5 py-0.5 text-sm leading-none font-medium whitespace-nowrap',
        toneClass[tone],
      )}
    >
      {children}
    </span>
  );
}
