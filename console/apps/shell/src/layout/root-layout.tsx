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

import { supportedLocales, useContributions, useI18n, useScope } from '@matrspace/sdk';
import { Button, Stack } from '@matrspace/ui';
import { Link, Outlet, type LinkProps } from '@tanstack/react-router';

import { navForScope } from '../builtin';
import { useLocale } from '../i18n/locale';

/**
 * 外壳的整体布局：顶栏（产品名、当前作用域的导航、语言切换）加内容区。
 * TODO(总体设计 4.8)：作用域切换器（平台、集群、企业空间、项目）、命令面板（⌘K）、AI 助手侧栏。
 */
export function RootLayout() {
  const { t } = useI18n();
  const { scope } = useScope();
  const { locale, setLocale } = useLocale();
  const nav = navForScope(useContributions('nav'), scope.kind);

  return (
    <div className="flex min-h-screen flex-col bg-bg text-fg">
      <header className="border-b border-border bg-surface px-6 py-3">
        <Stack direction="row" align="center" justify="between" gap={4}>
          <Stack direction="row" align="center" gap={6}>
            <span className="text-lg font-semibold">{t('shell.product')}</span>
            <Stack as="nav" direction="row" gap={1} aria-label={t('shell.nav.label')}>
              {nav.map((item) => (
                <Button key={item.id} asChild variant="ghost" size="sm">
                  {/* 登记项的 path 是运行时的字符串，不在路由表的类型里。 */}
                  <Link to={item.path as LinkProps['to']} activeOptions={{ exact: item.path === '/' }}>
                    {t(item.title)}
                  </Link>
                </Button>
              ))}
            </Stack>
          </Stack>
          <Stack direction="row" align="center" gap={1} aria-label={t('shell.locale.label')}>
            {supportedLocales.map((option) => (
              <Button
                key={option}
                size="sm"
                variant={option === locale ? 'secondary' : 'ghost'}
                aria-pressed={option === locale}
                onClick={() => {
                  setLocale(option);
                }}
              >
                {t(`shell.locale.${option}`)}
              </Button>
            ))}
          </Stack>
        </Stack>
      </header>
      <main className="flex-1">
        <Outlet />
      </main>
    </div>
  );
}
