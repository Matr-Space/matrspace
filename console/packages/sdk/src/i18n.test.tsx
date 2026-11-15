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

import { renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it } from 'vitest';

import { createI18n, defaultLocale, I18nProvider, isLocale, supportedLocales, useI18n } from './i18n';

const messages = {
  'zh-CN': { 'shell.greeting': '你好，{name}', 'shell.only-zh': '仅中文' },
  en: { 'shell.greeting': 'Hello, {name}', 'shell.only-en': 'English only' },
} as const;

describe('i18n', () => {
  it('中英两种语言必备，默认中文', () => {
    expect(supportedLocales).toEqual(['zh-CN', 'en']);
    expect(defaultLocale).toBe('zh-CN');
    expect(isLocale('en')).toBe(true);
    expect(isLocale('fr')).toBe(false);
  });

  it('按当前语言取文并插值', () => {
    expect(createI18n({ locale: 'zh-CN', messages }).t('shell.greeting', { name: '平台' })).toBe('你好，平台');
    expect(createI18n({ locale: 'en', messages }).t('shell.greeting', { name: 'ops' })).toBe('Hello, ops');
  });

  it('当前语言缺键时回退到回退语言，都没有时返回键本身', () => {
    const zh = createI18n({ locale: 'zh-CN', messages });
    expect(zh.t('shell.only-en')).toBe('English only');
    expect(zh.t('shell.missing')).toBe('shell.missing');
    expect(createI18n({ locale: 'en', messages, fallbackLocale: 'zh-CN' }).t('shell.only-zh')).toBe('仅中文');
  });

  it('未提供的插值参数保持原样', () => {
    expect(createI18n({ locale: 'en', messages }).t('shell.greeting')).toBe('Hello, {name}');
  });

  it('useI18n 返回宿主提供的实例，提供者之外调用时抛错', () => {
    const i18n = createI18n({ locale: 'en', messages });
    function Wrapper({ children }: { children: ReactNode }) {
      return <I18nProvider i18n={i18n}>{children}</I18nProvider>;
    }
    expect(renderHook(() => useI18n(), { wrapper: Wrapper }).result.current).toBe(i18n);
    expect(() => renderHook(() => useI18n())).toThrow(/I18nProvider/);
  });
});
