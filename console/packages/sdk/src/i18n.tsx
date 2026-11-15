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

import { createContext, useContext, type ReactNode } from 'react';

/*
 * i18n 占位：只做按键取文与 {name} 形式的插值，够外壳的中英双语骨架使用。
 *
 * TODO(RFC 0003 §9.2、§10.5)：i18n 库不进共享清单，SDK 只导出钩子；插件的消息文件
 * i18n/<语言>.json 经网关按 digest 提供、加载插件时合并，键必须以 "<扩展名>." 开头，
 * 宿主拒绝合并不带前缀的键。复数、日期与数字格式随正式实现补上。
 */

/** 控制台支持的语言；中英两种必备（总体设计 4.8；RFC 0003 §10.5）。 */
export const supportedLocales = ['zh-CN', 'en'] as const;

export type Locale = (typeof supportedLocales)[number];

export const defaultLocale: Locale = 'zh-CN';

/** 一种语言的消息表：i18n 键 → 文本。 */
export type Messages = Readonly<Record<string, string>>;

/** 各语言的消息表。 */
export type MessageCatalog = Readonly<Partial<Record<Locale, Messages>>>;

export type TranslateParams = Readonly<Record<string, string | number>>;

export interface I18n {
  readonly locale: Locale;
  /**
   * 取文：先查当前语言，再查回退语言，都没有时返回键本身，便于发现漏译。
   * 写成函数属性而不是方法，便于 const { t } = useI18n() 解构使用。
   */
  readonly t: (key: string, params?: TranslateParams) => string;
}

export interface CreateI18nOptions {
  locale: Locale;
  messages: MessageCatalog;
  /** 回退语言，默认 en。 */
  fallbackLocale?: Locale;
}

/** 判断一个字符串是否是受支持的语言。 */
export function isLocale(value: string): value is Locale {
  return (supportedLocales as readonly string[]).includes(value);
}

function interpolate(template: string, params: TranslateParams | undefined): string {
  if (params === undefined) {
    return template;
  }
  return template.replace(/\{(\w+)\}/g, (match, name: string) => {
    const value = params[name];
    return value === undefined ? match : String(value);
  });
}

export function createI18n({ locale, messages, fallbackLocale = 'en' }: CreateI18nOptions): I18n {
  return {
    locale,
    t: (key, params) => {
      const template = messages[locale]?.[key] ?? messages[fallbackLocale]?.[key] ?? key;
      return interpolate(template, params);
    },
  };
}

const I18nContext = createContext<I18n | null>(null);

export interface I18nProviderProps {
  i18n: I18n;
  children?: ReactNode;
}

/** 由宿主提供 i18n 实例；切换语言时换一个实例。 */
export function I18nProvider({ i18n, children }: I18nProviderProps) {
  return <I18nContext value={i18n}>{children}</I18nContext>;
}

/** 读取 i18n 实例。必须在 I18nProvider 之内调用。 */
export function useI18n(): I18n {
  const i18n = useContext(I18nContext);
  if (i18n === null) {
    throw new Error('useI18n must be used within an I18nProvider');
  }
  return i18n;
}
