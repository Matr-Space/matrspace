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
import { Dialog as Base } from 'radix-ui';

import { cx } from '../internal/cx';

export type DialogSize = 'sm' | 'md' | 'lg';

export interface DialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: ReactNode;
  description?: ReactNode;
  /** 默认 md；编辑 YAML 等大块内容用 lg。 */
  size?: DialogSize;
  /** 底部的操作按钮。 */
  footer?: ReactNode;
  children?: ReactNode;
}

const sizeClass: Record<DialogSize, string> = {
  sm: 'max-w-md',
  md: 'max-w-xl',
  lg: 'max-w-4xl',
};

/**
 * 模态对话框：焦点限制在对话框内，Esc 与点击遮罩关闭。底座的 API 不对外暴露。
 * 确认对话框也用它，危险操作的按钮用 Button 的 danger 变体。
 */
export function Dialog({ open, onOpenChange, title, description, size = 'md', footer, children }: DialogProps) {
  return (
    <Base.Root open={open} onOpenChange={onOpenChange}>
      <Base.Portal>
        <Base.Overlay className="fixed inset-0 z-40 bg-black/40" />
        <Base.Content
          // 没有说明时显式置空，避免底座提示缺少 Description。
          {...(description === undefined ? { 'aria-describedby': undefined } : {})}
          className={cx(
            'fixed top-1/2 left-1/2 z-50 flex max-h-[90vh] w-[calc(100vw-2rem)] -translate-x-1/2 -translate-y-1/2 flex-col',
            'gap-4 overflow-hidden rounded-lg border border-border bg-surface p-5 text-fg shadow-sm',
            'focus-visible:outline-none',
            sizeClass[size],
          )}
        >
          <div className="flex flex-col gap-1">
            <Base.Title className="text-lg font-semibold">{title}</Base.Title>
            {description !== undefined && (
              <Base.Description className="text-md text-fg-muted">{description}</Base.Description>
            )}
          </div>
          <div className="min-h-0 flex-1 overflow-auto">{children}</div>
          {footer !== undefined && <div className="flex flex-wrap justify-end gap-2">{footer}</div>}
        </Base.Content>
      </Base.Portal>
    </Base.Root>
  );
}
