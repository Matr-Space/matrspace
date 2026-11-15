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

/** 间距档位，与设计令牌 --matr-space-* 一致。 */
export type StackGap = 0 | 1 | 2 | 3 | 4 | 6 | 8;
export type StackDirection = 'row' | 'column';
export type StackAlign = 'start' | 'center' | 'end' | 'stretch' | 'baseline';
export type StackJustify = 'start' | 'center' | 'end' | 'between';
export type StackElement = 'div' | 'section' | 'nav' | 'header' | 'footer' | 'main' | 'aside';

/**
 * 布局原语 Stack：沿一个方向排列子元素并留出统一间距。
 * 插件不写 Tailwind 工具类，布局靠这类原语表达（总体设计 4.8；RFC 0003 §9.7）。
 */
export interface StackProps {
  direction?: StackDirection;
  gap?: StackGap;
  align?: StackAlign;
  justify?: StackJustify;
  wrap?: boolean;
  /** 渲染成哪个元素，默认 div。 */
  as?: StackElement;
  children?: ReactNode;
  'aria-label'?: string;
}

// 类名必须完整地写在源码里，宿主的 Tailwind 才能扫描到（theme.css 的 @source）。
const gapClass: Record<StackGap, string> = {
  0: 'gap-0',
  1: 'gap-1',
  2: 'gap-2',
  3: 'gap-3',
  4: 'gap-4',
  6: 'gap-6',
  8: 'gap-8',
};

const alignClass: Record<StackAlign, string> = {
  start: 'items-start',
  center: 'items-center',
  end: 'items-end',
  stretch: 'items-stretch',
  baseline: 'items-baseline',
};

const justifyClass: Record<StackJustify, string> = {
  start: 'justify-start',
  center: 'justify-center',
  end: 'justify-end',
  between: 'justify-between',
};

export function Stack({
  direction = 'column',
  gap = 2,
  align = 'stretch',
  justify = 'start',
  wrap = false,
  as: Element = 'div',
  children,
  'aria-label': ariaLabel,
}: StackProps) {
  return (
    <Element
      aria-label={ariaLabel}
      data-direction={direction}
      className={cx(
        'flex',
        direction === 'row' ? 'flex-row' : 'flex-col',
        gapClass[gap],
        alignClass[align],
        justifyClass[justify],
        wrap && 'flex-wrap',
      )}
    >
      {children}
    </Element>
  );
}
