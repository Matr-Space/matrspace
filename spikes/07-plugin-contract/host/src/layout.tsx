// 宿主布局：顶栏 + 侧栏导航（内置项与插件的 nav 登记项，标题取自 i18n）+ 内容区。
import { useContributions, useI18n, type NavContribution } from '@matrspace/sdk';
import { Link } from '@tanstack/react-router';
import type { ReactNode } from 'react';

function navItems(items: readonly NavContribution[]): NavContribution[] {
  return items
    .filter((i) => i.scope === 'platform')
    .sort((a, b) => (a.order ?? 0) - (b.order ?? 0) || a.id.localeCompare(b.id));
}

export function Layout({ children }: { children?: ReactNode }) {
  const { t } = useI18n();
  const nav = navItems(useContributions('nav'));
  return (
    <div className="flex min-h-screen flex-col bg-bg text-fg">
      <header className="flex h-12 items-center gap-3 border-b border-border bg-surface px-4">
        <span className="text-lg font-semibold">MatrSpace</span>
        <span className="text-sm text-fg-muted">spike 07</span>
      </header>
      <div className="flex min-h-0 flex-1">
        <nav aria-label="主导航" className="hidden w-52 shrink-0 flex-col gap-0.5 border-r border-border bg-surface p-2 md:flex">
          {nav.map((item) => (
            <Link
              key={item.id}
              to={item.path as never}
              activeOptions={{ exact: item.path === '/' }}
              className="rounded-md px-3 py-1.5 text-md text-fg-muted hover:bg-bg hover:text-fg data-[status=active]:bg-bg data-[status=active]:font-medium data-[status=active]:text-fg"
            >
              {t(item.title)}
            </Link>
          ))}
        </nav>
        <main className="min-w-0 flex-1">{children}</main>
      </div>
    </div>
  );
}
