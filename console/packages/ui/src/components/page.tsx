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

import { useId, type ReactNode } from 'react';

/**
 * 页面布局：标题区（标题、说明、操作）加内容区。
 * 内置页面与插件的路由页面（RFC 0003 §9.4 的 route）都用它，保证外观一致。
 */
export interface PageProps {
  /** 页面标题，渲染为 h1。 */
  title: ReactNode;
  /** 标题上方的面包屑（上级页面的链接）。 */
  breadcrumb?: ReactNode;
  /** 标题下的一句说明。 */
  description?: ReactNode;
  /** 标题区右侧的操作，通常是几个 Button。 */
  actions?: ReactNode;
  children?: ReactNode;
}

export function Page({ title, breadcrumb, description, actions, children }: PageProps) {
  const titleId = useId();
  return (
    <section aria-labelledby={titleId} className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div className="flex min-w-0 flex-col gap-1">
          {breadcrumb !== undefined && <div className="text-sm text-fg-muted">{breadcrumb}</div>}
          <h1 id={titleId} className="text-xl font-semibold text-fg">
            {title}
          </h1>
          {description !== undefined && <p className="text-md text-fg-muted">{description}</p>}
        </div>
        {actions !== undefined && <div className="flex items-center gap-2">{actions}</div>}
      </header>
      <div className="min-w-0">{children}</div>
    </section>
  );
}
