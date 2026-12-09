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

import type { ButtonHTMLAttributes, Ref } from 'react';
import { Slot } from 'radix-ui';

import { cx } from '../internal/cx';

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger';
export type ButtonSize = 'sm' | 'md';

/**
 * Button 的属性。
 *
 * 不接受 className 与 style：插件不能改宿主组件的内部样式（RFC 0003 §9.7 第一条路，已验证 7）。
 * TODO(RFC 0003 §9.7)：是否开放受限的定制入口，随设计系统的实现按 RFC 定稿文本写定。
 */
export interface ButtonProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'className' | 'style'> {
  /** 视觉变体，默认 secondary。 */
  variant?: ButtonVariant;
  /** 尺寸，默认 md。 */
  size?: ButtonSize;
  /**
   * 为真时不渲染 button，而把样式与行为合并到唯一的子元素上（例如渲染成链接）。
   * 合并由底座完成，底座的类型与 API 不对外暴露。
   */
  asChild?: boolean;
  ref?: Ref<HTMLButtonElement>;
}

const base =
  'inline-flex items-center justify-center gap-2 rounded-md border font-medium whitespace-nowrap ' +
  'transition-colors select-none cursor-pointer ' +
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus-ring ' +
  'disabled:cursor-not-allowed disabled:opacity-50';

const variants: Record<ButtonVariant, string> = {
  primary: 'border-transparent bg-primary text-primary-fg hover:bg-primary-hover',
  secondary: 'border-border bg-surface text-fg hover:bg-bg',
  ghost: 'border-transparent bg-transparent text-fg hover:bg-bg',
  danger: 'border-transparent bg-danger text-danger-fg hover:opacity-90',
};

const sizes: Record<ButtonSize, string> = {
  sm: 'h-7 px-2 text-sm',
  md: 'h-8 px-3 text-md',
};

/** 按钮。默认 type="button"，避免在表单里误触提交。 */
export function Button({ variant = 'secondary', size = 'md', asChild = false, type, ...rest }: ButtonProps) {
  const className = cx(base, variants[variant], sizes[size]);
  if (asChild) {
    return <Slot.Root data-variant={variant} data-size={size} className={className} {...rest} />;
  }
  return <button data-variant={variant} data-size={size} className={className} type={type ?? 'button'} {...rest} />;
}
