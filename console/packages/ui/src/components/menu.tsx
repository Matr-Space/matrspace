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

import type { ReactElement, ReactNode } from 'react';
import { DropdownMenu as Base } from 'radix-ui';

import { cx } from '../internal/cx';

export interface MenuProps {
  /** 触发菜单的元素，通常是一个 Button；菜单的行为合并到它上面。 */
  trigger: ReactElement;
  /** 菜单相对触发元素的对齐方式，默认 end。 */
  align?: 'start' | 'center' | 'end';
  children?: ReactNode;
}

/** 下拉菜单（例如顶栏的用户菜单）。键盘可操作；底座的 API 不对外暴露。 */
export function Menu({ trigger, align = 'end', children }: MenuProps) {
  return (
    <Base.Root>
      <Base.Trigger asChild>{trigger}</Base.Trigger>
      <Base.Portal>
        <Base.Content
          align={align}
          sideOffset={4}
          className="z-50 min-w-44 rounded-md border border-border bg-surface p-1 text-md text-fg shadow-sm"
        >
          {children}
        </Base.Content>
      </Base.Portal>
    </Base.Root>
  );
}

export interface MenuItemProps {
  onSelect?: () => void;
  /** danger 用于登出、删除等。 */
  tone?: 'default' | 'danger';
  disabled?: boolean;
  children?: ReactNode;
}

export function MenuItem({ onSelect, tone = 'default', disabled, children }: MenuItemProps) {
  return (
    <Base.Item
      disabled={disabled}
      onSelect={onSelect}
      className={cx(
        'flex cursor-pointer items-center gap-2 rounded-sm px-2 py-1.5 outline-none select-none',
        'data-[disabled]:cursor-not-allowed data-[disabled]:opacity-50 data-[highlighted]:bg-bg',
        tone === 'danger' && 'text-danger',
      )}
    >
      {children}
    </Base.Item>
  );
}

export function MenuLabel({ children }: { children?: ReactNode }) {
  return <Base.Label className="px-2 py-1.5 text-sm text-fg-muted">{children}</Base.Label>;
}

export function MenuSeparator() {
  return <Base.Separator className="my-1 h-px bg-border" />;
}
