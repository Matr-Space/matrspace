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

/**
 * 设计令牌的名字表：语义名 → CSS 变量名。
 *
 * 变量的取值在 styles/tokens.css 里；这里只登记名字，供插件在 CSS-in-TS 或内联样式里引用，
 * 也供单测核对两边一致。令牌名与语义属于版本化的插件 API（RFC 0003 §9.1、§9.7）。
 */
export const designTokens = {
  colorBg: '--matr-color-bg',
  colorSurface: '--matr-color-surface',
  colorFg: '--matr-color-fg',
  colorFgMuted: '--matr-color-fg-muted',
  colorBorder: '--matr-color-border',
  colorPrimary: '--matr-color-primary',
  colorPrimaryHover: '--matr-color-primary-hover',
  colorPrimaryFg: '--matr-color-primary-fg',
  colorDanger: '--matr-color-danger',
  colorDangerFg: '--matr-color-danger-fg',
  colorSuccess: '--matr-color-success',
  colorWarning: '--matr-color-warning',
  colorFocusRing: '--matr-color-focus-ring',

  radiusSm: '--matr-radius-sm',
  radiusMd: '--matr-radius-md',
  radiusLg: '--matr-radius-lg',

  space1: '--matr-space-1',
  space2: '--matr-space-2',
  space3: '--matr-space-3',
  space4: '--matr-space-4',
  space6: '--matr-space-6',
  space8: '--matr-space-8',

  fontSans: '--matr-font-sans',
  fontMono: '--matr-font-mono',
  fontSizeSm: '--matr-font-size-sm',
  fontSizeMd: '--matr-font-size-md',
  fontSizeLg: '--matr-font-size-lg',
  fontSizeXl: '--matr-font-size-xl',

  shadowSm: '--matr-shadow-sm',
} as const;

/** 设计令牌的语义名。 */
export type DesignToken = keyof typeof designTokens;

/** 返回引用某个令牌的 CSS 表达式，例如 tokenVar('colorPrimary') 得到 var(--matr-color-primary)。 */
export function tokenVar(token: DesignToken): string {
  return `var(${designTokens[token]})`;
}
