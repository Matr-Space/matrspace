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

import { createI18n, defaultLocale, I18nProvider, isLocale, type Locale } from '@matrspace/sdk';
import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';

import { shellMessages } from './messages';

const storageKey = 'matr.console.locale';

/** 按浏览器偏好选语言：中文环境用 zh-CN，其余用 en；用户选过的优先。 */
export function detectLocale(preferred: readonly string[], stored: string | null): Locale {
  if (stored !== null && isLocale(stored)) {
    return stored;
  }
  for (const tag of preferred) {
    const lower = tag.toLowerCase();
    if (lower.startsWith('zh')) {
      return 'zh-CN';
    }
    if (lower.startsWith('en')) {
      return 'en';
    }
  }
  return defaultLocale;
}

function readStoredLocale(): string | null {
  try {
    return window.localStorage.getItem(storageKey);
  } catch {
    // 隐私模式等情况下 localStorage 不可用，按浏览器偏好处理。
    return null;
  }
}

function writeStoredLocale(locale: Locale): void {
  try {
    window.localStorage.setItem(storageKey, locale);
  } catch {
    // 写不进去只影响下次打开时的默认语言。
  }
}

interface LocaleContextValue {
  locale: Locale;
  setLocale: (locale: Locale) => void;
}

const LocaleContext = createContext<LocaleContextValue | null>(null);

export interface LocaleProviderProps {
  /** 指定初始语言（测试用）；不指定时按浏览器偏好与上次的选择。 */
  initialLocale?: Locale;
  children?: ReactNode;
}

/** 管理当前语言，并经 SDK 的 I18nProvider 提供给内置页面与插件。 */
export function LocaleProvider({ initialLocale, children }: LocaleProviderProps) {
  const [locale, setLocaleState] = useState<Locale>(
    () => initialLocale ?? detectLocale(navigator.languages, readStoredLocale()),
  );

  useEffect(() => {
    document.documentElement.lang = locale;
  }, [locale]);

  const value = useMemo<LocaleContextValue>(
    () => ({
      locale,
      setLocale: (next) => {
        writeStoredLocale(next);
        setLocaleState(next);
      },
    }),
    [locale],
  );
  const i18n = useMemo(() => createI18n({ locale, messages: shellMessages }), [locale]);

  return (
    <LocaleContext value={value}>
      <I18nProvider i18n={i18n}>{children}</I18nProvider>
    </LocaleContext>
  );
}

/** 读取与切换当前语言。必须在 LocaleProvider 之内调用。 */
export function useLocale(): LocaleContextValue {
  const value = useContext(LocaleContext);
  if (value === null) {
    throw new Error('useLocale must be used within a LocaleProvider');
  }
  return value;
}
